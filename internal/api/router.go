// Package api implements the HTTP API, WebSocket bridge, and static serving.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/DevNewbie1826/omo-webchat/frontend"
	"github.com/DevNewbie1826/omo-webchat/internal/auth"
	"github.com/DevNewbie1826/omo-webchat/internal/config"
	"github.com/DevNewbie1826/omo-webchat/internal/credentials"
	"github.com/DevNewbie1826/omo-webchat/internal/cursorstore"
	"github.com/DevNewbie1826/omo-webchat/internal/engines"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/omorpc"
	"github.com/DevNewbie1826/omo-webchat/internal/privhelper"
	"github.com/DevNewbie1826/omo-webchat/internal/rpcwatch"
	"github.com/DevNewbie1826/omo-webchat/internal/sendqueue"
	"github.com/DevNewbie1826/omo-webchat/internal/session"
)

const maxChatLifecycleGenerationRecords = 1024

type chatLifecycleGenerationRecord struct {
	chatID     string
	generation uint64
}

// Server holds the single v2 stack shared by all HTTP handlers.
type Server struct {
	cfg                *config.Config
	cursors            *cursorstore.Store
	sessions           *auth.SessionStore
	sharedCredentials  *credentials.Store
	providerLogins     *ProviderLoginManager
	legacyImportReport *LegacyImportReport
	oidc               *oidcLogin
	identities         *identity.Store
	authorizer         *identity.Authorizer
	userAccounts       UserAccounts
	supervisor         privhelper.Client
	resources          ResourceController
	resourceRestarter  ResourceRestarter
	sshKeys            SSHKeyController
	tools              ToolController
	toolHTTP           *http.Client
	projectLifecycle   projectLifecycle
	manager            *session.Manager
	enginePool         *engines.Pool
	rpcWatcher         *rpcwatch.Watcher
	engineWatchMu      sync.Mutex
	engineWatchers     map[string]*engineWatcher
	engineSnapshots    map[string][]rpcwatch.Session
	unassignedLogged   map[string]bool
	restartBudget      time.Duration
	runningEngineUsers func() []string
	restartUserEngine  func(context.Context, string) (string, string, error)
	restartJobMu       sync.Mutex
	restartJobs        map[string]*restartJob
	queue              *sendqueue.Store
	bridge             http.Handler
	logger             *slog.Logger
	ctx                context.Context
	now                func() time.Time

	// Installation updates and engine restarts replace the same binary, so
	// both endpoints single-flight on one mutex and never overlap.
	updateMu           sync.Mutex
	updateInstallation func(context.Context) error
	// restartEngine stops every owned supervisor, retires an engine this
	// server does not own by terminating its whole process group,
	// re-establishes the shared client transport so the reconnect hook spawns
	// a successor engine, and reports the negotiated engine version before
	// and after the swap.
	// finished closes when the sequence ends, even after a caller timeout;
	// nil means the call completed synchronously.
	restartEngine func(ctx context.Context) (before, after string, finished <-chan struct{}, err error)

	chatLifecycleMu             sync.Mutex
	adoptionMu                  sync.Mutex
	activityCheck               sessionActivityCheck
	chatLifecycleGeneration     sync.Map
	chatLifecycleGenerationFIFO []chatLifecycleGenerationRecord
	chatDeleting                map[string]bool
}

// Option configures optional API dependencies while preserving New's stack
// constructor for existing callers.
type Option func(*Server)

// WithIdentity injects identity persistence and project authorization.
func WithIdentity(store *identity.Store, authorizer *identity.Authorizer) Option {
	return func(server *Server) {
		server.identities = store
		server.authorizer = authorizer
		if server.now == nil {
			server.now = time.Now
		}
	}
}

// WithSharedCredentials injects the shared provider credential store.
func WithSharedCredentials(store *credentials.Store) Option {
	return func(server *Server) {
		server.sharedCredentials = store
	}
}

// WithProviderLoginManager injects per-user provider login operations.
func WithProviderLoginManager(manager *ProviderLoginManager) Option {
	return func(server *Server) {
		server.providerLogins = manager
	}
}

// WithLegacyImportReport injects the persisted startup import report.
func WithLegacyImportReport(report *LegacyImportReport) Option {
	return func(server *Server) {
		server.legacyImportReport = report
	}
}

// WithUserAccounts injects the multi-user OS account manager; password-only
// mode leaves it nil and user management touches only identity state.
func WithUserAccounts(accounts UserAccounts) Option {
	return func(server *Server) {
		if accounts != nil {
			server.userAccounts = accounts
		}
	}
}

func WithEnginePool(pool *engines.Pool) Option {
	return func(server *Server) {
		server.enginePool = pool
	}
}

// WithSupervisor injects the privileged file-operation client.
func WithSupervisor(supervisor privhelper.Client) Option {
	return func(server *Server) {
		server.supervisor = supervisor
	}
}

func WithResourceController(resources ResourceController, restarter ResourceRestarter) Option {
	return func(server *Server) {
		server.resources = resources
		server.resourceRestarter = restarter
	}
}

func WithSSHKeys(keys SSHKeyController) Option {
	return func(server *Server) {
		server.sshKeys = keys
	}
}

func WithTools(tools ToolController) Option {
	return func(server *Server) {
		server.tools = tools
	}
}

func WithProjectLifecycle(lifecycle projectLifecycle) Option {
	return func(server *Server) {
		if lifecycle != nil {
			server.projectLifecycle = lifecycle
		}
	}
}

// WithClock supplies the API server's time source.
func WithClock(now func() time.Time) Option {
	return func(server *Server) {
		server.now = now
	}
}

// New creates the API server around the required v2 stack.
func New(ctx context.Context, cfg *config.Config, cursors *cursorstore.Store, sessions *auth.SessionStore, manager *session.Manager, bridge http.Handler, logger *slog.Logger, options ...Option) *Server {
	binary := os.Getenv("CHAT_PI_BINARY")
	server := &Server{ctx: ctx, cfg: cfg, cursors: cursors, sessions: sessions, manager: manager, bridge: bridge, logger: logger, activityCheck: observeSessionActivity, chatDeleting: make(map[string]bool), projectLifecycle: noopProjectLifecycle{},
		updateInstallation: func(ctx context.Context) error { return omorpc.UpdateInstallation(ctx, binary) },
	}
	for _, option := range options {
		option(server)
	}
	return server
}

func (s *Server) Handler() http.Handler {
	return s.serve(s.routes())
}

// routes is the declared REST surface; each feature owns its routes_*.go slice.
func (s *Server) routes() []route {
	return slices.Concat(s.authRoutes(), s.workspaceRoutes(), s.memberRoutes(), s.inviteRoutes(), s.teamRoutes(), s.adminRoutes(), s.chatRoutes(), s.fsRoutes(), s.resourceRoutes(), s.providerRoutes(), s.sshKeyRoutes(), s.toolRoutes(), s.clientRoutes(), s.systemRoutes())
}

// serve registers public routes directly and every other route behind the
// session middleware and its policy guard.
func (s *Server) serve(routes []route) http.Handler {
	mux := http.NewServeMux()
	protected := http.NewServeMux()
	for _, rt := range routes {
		pattern := rt.method + " " + rt.pattern
		if rt.policy.kind == policyPublic {
			mux.Handle(pattern, rt.handler)
			continue
		}
		protected.Handle(pattern, s.guard(rt))
	}
	mux.Handle("/api/", s.sessions.Middleware(s.resolvePrincipal, protected))
	mux.Handle("/", s.staticHandler())
	return mux
}

func (s *Server) resolvePrincipal(userID string) (auth.Principal, bool) {
	if s.identities == nil {
		return localPrincipal(userID)
	}
	user, ok := s.identities.User(userID)
	if !ok || user.Disabled {
		return auth.Principal{}, false
	}
	return auth.Principal{UserID: user.ID, Admin: user.Admin}, true
}

func localPrincipal(userID string) (auth.Principal, bool) {
	if userID != "local" {
		return auth.Principal{}, false
	}
	return auth.Principal{UserID: userID, Admin: true}, true
}

func (s *Server) staticHandler() http.Handler {
	sub, err := fs.Sub(frontend.Dist, "dist")
	if err != nil {
		s.logger.Error("embedded frontend missing dist/", "err", err)
		return http.NotFoundHandler()
	}
	fileServer := http.FileServer(http.FS(sub))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cleaned := path.Clean(strings.TrimPrefix(r.URL.Path, "/"))
		if _, err := fs.Stat(sub, cleaned); err == nil {
			if strings.HasPrefix(cleaned, "assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			} else {
				w.Header().Set("Cache-Control", "no-cache")
			}
			fileServer.ServeHTTP(w, r)
			return
		}
		index, err := fs.ReadFile(sub, "index.html")
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(index)
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if v != nil {
		_ = json.NewEncoder(w).Encode(v)
	}
}
func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
func decodeJSON(r *http.Request, v any) error {
	r.Body = http.MaxBytesReader(nil, r.Body, 1<<20)
	return json.NewDecoder(r.Body).Decode(v)
}
func (s *Server) writeStoreError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, cursorstore.ErrNotFound):
		writeError(w, http.StatusNotFound, "not found")
	default:
		s.logger.Error("store operation failed", "err", err)
		writeError(w, http.StatusInternalServerError, "internal server error")
	}
}
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
