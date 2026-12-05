package wsbridge

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/auth"
	"github.com/DevNewbie1826/omo-webchat/internal/cursorstore"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/sendqueue"
	"github.com/DevNewbie1826/omo-webchat/internal/session"
)

// Config supplies the independently-owned v2 session stack.
type Config struct {
	Context       context.Context
	Manager       *session.Manager
	Store         *cursorstore.Store
	SendQueue     *sendqueue.Store
	MultiUser     bool
	AgentDirFor   func(cursorstore.Chat) (string, error)
	ServerVersion string
	// ServerVersionFunc supplies the live engine version for each hello frame.
	// When nil, ServerVersion is sent as a constant.
	ServerVersionFunc func() string
	Logger            *slog.Logger
	WriteTimeout      time.Duration
	// HistoryTimeout is independent of the 15-second interactive command budget.
	HistoryTimeout time.Duration
	// Now supplies the clock used by the subscriber recovery health budget.
	Now func() time.Time
	// ProviderAnswer receives a prompt answer with the authenticated socket
	// principal; the owner validates and delivers it to the pending prompt.
	ProviderAnswer func(context.Context, ProviderPromptAnswer) error
	// PrepareChat validates workspace/chat metadata immediately before attach.
	PrepareChat func(context.Context, string, string) error
	// PrepareChatVersion captures a deletion generation atomically with prepare;
	// ChatVersion must be a lock-free read because validation runs inside the
	// manager's per-chat flight.
	PrepareChatVersion func(context.Context, string, string) (uint64, error)
	// PrepareProjectOpen applies project filesystem and engine-access readiness
	// for the user opening a chat, independently of the chat's engine owner.
	PrepareProjectOpen func(context.Context, ProjectOpenRequest) error
	ChatVersion        func(string) uint64
	// ActivitySource defaults to Manager when it implements ActivitySource.
	// The explicit field keeps the manager-cache seam independently testable.
	ActivitySource ActivitySource
	// Principal reads the principal the API session middleware attached to the
	// upgrade request; a request without one or without this resolver is refused
	// before upgrading.
	Principal func(*http.Request) (auth.Principal, bool)
	// Authorize returns the user's current role on a project. It is consulted
	// for every chat.create and every frame on a bound chat and never cached,
	// so grant changes and disabled users apply to the next frame. Nil denies
	// every project operation.
	Authorize func(userID, wsID string) identity.Role
	// Identity, when set, makes grant and user changes reach live sockets
	// immediately: lost project access detaches the bound chat with
	// access_revoked, a changed role sends access.changed, and an inactive user
	// is closed with 4401.
	Identity IdentityChanges
	// UserActive reports whether a user still exists and is enabled. It is
	// consulted after each identity change; nil treats every user as inactive.
	UserActive func(userID string) bool
	// PromptAuthor supplies a consistent sender profile and effective member
	// count from the current identity snapshot.
	PromptAuthor func(userID, projectID string) (identity.User, int, bool)
	// PublicURL is the browser-facing URL behind a TLS proxy; its host is an
	// accepted WebSocket origin besides the request host.
	PublicURL string
	todoWatch *todoWatchOptions
}

type ProjectOpenRequest struct {
	ProjectID string
	ChatID    string
	UserID    string
}
