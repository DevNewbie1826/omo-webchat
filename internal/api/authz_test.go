package api

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/auth"
	"github.com/DevNewbie1826/omo-webchat/internal/config"
	"github.com/DevNewbie1826/omo-webchat/internal/cursorstore"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
)

// matrixUsers is the column order of every permission matrix row.
var matrixUsers = [...]string{"admin", "owner", "editor", "follower", "outsider"}

const (
	reached   = http.StatusOK // the stub handler behind the policy ran
	noop      = http.StatusNoContent
	forbidden = http.StatusForbidden
	missing   = http.StatusNotFound
)

type authzFixture struct {
	server     *Server
	cursors    *cursorstore.Store
	identities *identity.Store
	tokens     map[string]string
}

// newAuthzFixture: ws-matrix grants owner/editor/follower; admin has no
// grants; chat-other lives in ws-other and must never resolve via ws-matrix.
func newAuthzFixture(t *testing.T) authzFixture {
	t.Helper()
	dir := t.TempDir()
	cursors, err := cursorstore.Open(filepath.Join(dir, "state-v2.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, ws := range []cursorstore.Workspace{
		{ID: "ws-matrix", Name: "Matrix", Path: dir},
		{ID: "ws-other", Name: "Other", Path: dir},
	} {
		if err := cursors.SaveWorkspace(ws); err != nil {
			t.Fatal(err)
		}
	}
	for _, chat := range []cursorstore.Chat{
		{ID: "chat-owned", WorkspaceID: "ws-matrix", Name: "Owned", CreatedBy: "owner", CWD: dir},
		{ID: "chat-editor", WorkspaceID: "ws-matrix", Name: "Editor", CreatedBy: "editor", CWD: dir},
		{ID: "chat-other", WorkspaceID: "ws-other", Name: "Other", CreatedBy: "owner", CWD: dir},
	} {
		if err := cursors.SaveChat(chat); err != nil {
			t.Fatal(err)
		}
	}
	identities, err := identity.Open(filepath.Join(dir, "identity-v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, user := range []identity.User{{ID: "admin", Admin: true}, {ID: "owner"}, {ID: "editor"}, {ID: "follower"}, {ID: "outsider"}} {
		if err := identities.PutUser(user); err != nil {
			t.Fatal(err)
		}
	}
	for userID, role := range map[string]identity.Role{"owner": identity.RoleOwner, "editor": identity.RoleEditor, "follower": identity.RoleFollower} {
		if err := identities.PutGrant(identity.Grant{ProjectID: "ws-matrix", Principal: "user:" + userID, Role: role}); err != nil {
			t.Fatal(err)
		}
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	sessions := auth.NewSessionStore(t.Context(), "matrix-password", logger)
	authorizer := identity.NewAuthorizer(identities, func(projectID string) bool {
		_, err := cursors.GetWorkspace(projectID)
		return err == nil
	})
	server := New(t.Context(), &config.Config{Root: dir}, cursors, sessions, nil, http.NotFoundHandler(), logger, WithIdentity(identities, authorizer))
	tokens := make(map[string]string, len(matrixUsers))
	for _, userID := range matrixUsers {
		token, err := sessions.Create(t.Context(), userID)
		if err != nil {
			t.Fatal(err)
		}
		tokens[userID] = token
	}
	return authzFixture{server: server, cursors: cursors, identities: identities, tokens: tokens}
}

// guardedRoute is the declared route's handler behind its real policy guard,
// for tests that call one handler without the session middleware. A request
// without a principal runs as the password-mode local admin.
func guardedRoute(t *testing.T, s *Server, key string) http.HandlerFunc {
	t.Helper()
	for _, rt := range s.routes() {
		if rt.method+" "+rt.pattern != key {
			continue
		}
		guarded := s.guard(rt)
		return func(w http.ResponseWriter, r *http.Request) {
			if _, ok := auth.PrincipalFrom(r.Context()); !ok {
				r = r.WithContext(auth.WithPrincipal(r.Context(), auth.Principal{UserID: "local", Admin: true}))
			}
			guarded.ServeHTTP(w, r)
		}
	}
	t.Fatalf("no declared route %s", key)
	return nil
}

func serveAs(handler http.Handler, token string, req *http.Request) *httptest.ResponseRecorder {
	req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: token})
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func assertDenialBody(t *testing.T, label string, rec *httptest.ResponseRecorder) {
	t.Helper()
	var want map[string]string
	switch rec.Code {
	case http.StatusNotFound:
		want = map[string]string{"error": "not found"}
	case http.StatusForbidden:
		want = map[string]string{"error": "insufficient role", "code": "forbidden"}
	default:
		return
	}
	var got map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("%s: denial body = %s (err %v), want %v", label, rec.Body.String(), err, want)
	}
}

func TestRouteTableEveryRouteHasPolicy(t *testing.T) {
	seen := make(map[string]bool)
	for _, rt := range (&Server{}).routes() {
		key := rt.method + " " + rt.pattern
		if seen[key] {
			t.Errorf("route %s is declared twice", key)
		}
		seen[key] = true
		if rt.handler == nil {
			t.Errorf("route %s has no handler", key)
		}
		switch rt.policy.kind {
		case policyUnset:
			t.Errorf("route %s has no policy", key)
		case policyProject, policyChat:
			if rt.policy.minRole == identity.RoleNone {
				t.Errorf("route %s has a role policy without a minimum role", key)
			}
		case policyPublic, policyAuthenticated, policyAdmin, policyProjectFilesRead, policyPicker, policyFollowerTouchNoop, policyEditorOwnChatOrOwner:
		}
	}
	if len(seen) == 0 {
		t.Fatal("route table is empty")
	}
}

func TestPermissionMatrixDenialsOnRealHandlers(t *testing.T) {
	f := newAuthzFixture(t)
	handler := f.server.Handler()

	t.Run("outsider history is a 404 indistinguishable from a missing chat", func(t *testing.T) {
		outsider := serveAs(handler, f.tokens["outsider"], httptest.NewRequest(http.MethodGet, "/api/workspaces/ws-matrix/chats/chat-owned/history?session=s&before=b", nil))
		absent := serveAs(handler, f.tokens["owner"], httptest.NewRequest(http.MethodGet, "/api/workspaces/ws-matrix/chats/chat-absent/history?session=s&before=b", nil))
		if outsider.Code != http.StatusNotFound || absent.Code != http.StatusNotFound || outsider.Body.String() != absent.Body.String() {
			t.Fatalf("outsider = %d %s, absent chat = %d %s; want identical 404s", outsider.Code, outsider.Body.String(), absent.Code, absent.Body.String())
		}
		assertDenialBody(t, "outsider history", outsider)
	})

	t.Run("follower delete is a 403 forbidden and the chat survives", func(t *testing.T) {
		rec := serveAs(handler, f.tokens["follower"], httptest.NewRequest(http.MethodDelete, "/api/workspaces/ws-matrix/chats/chat-owned", nil))
		if rec.Code != http.StatusForbidden {
			t.Fatalf("follower delete = %d %s, want 403", rec.Code, rec.Body.String())
		}
		assertDenialBody(t, "follower delete", rec)
		if _, err := f.cursors.GetChat("chat-owned"); err != nil {
			t.Fatalf("chat after refused delete: %v", err)
		}
	})

	t.Run("follower touch is a no-op 204", func(t *testing.T) {
		before, err := f.cursors.GetChat("chat-owned")
		if err != nil {
			t.Fatal(err)
		}
		rec := serveAs(handler, f.tokens["follower"], httptest.NewRequest(http.MethodPost, "/api/workspaces/ws-matrix/chats/chat-owned/touch", nil))
		after, err := f.cursors.GetChat("chat-owned")
		if err != nil {
			t.Fatal(err)
		}
		if rec.Code != http.StatusNoContent || after.LastUsedAt != before.LastUsedAt {
			t.Fatalf("follower touch = %d, lastUsedAt %d -> %d; want 204 and unchanged", rec.Code, before.LastUsedAt, after.LastUsedAt)
		}
	})

	t.Run("chat from another project and malformed IDs are 404 even for admin", func(t *testing.T) {
		for _, target := range []string{
			"/api/workspaces/ws-matrix/chats/chat-other/history?session=s&before=b",
			"/api/workspaces/ws-matrix%2F..%2Fws-other/chats/chat-other/goal",
			"/api/workspaces/ws-matrix/chats/chat-owned%00/goal",
			"/api/workspaces/" + strings.Repeat("w", 4096) + "/chats/chat-owned/goal",
			"/api/workspaces/ws-absent/sessions",
		} {
			rec := serveAs(handler, f.tokens["admin"], httptest.NewRequest(http.MethodGet, target, nil))
			if rec.Code != http.StatusNotFound {
				t.Errorf("admin GET %.80s = %d %s, want 404", target, rec.Code, rec.Body.String())
			}
			assertDenialBody(t, "admin GET "+target[:min(len(target), 80)], rec)
		}
	})

	t.Run("grant downgrade and user disable apply to the next request of a live session", func(t *testing.T) {
		rename := func() *httptest.ResponseRecorder {
			return serveAs(handler, f.tokens["editor"], httptest.NewRequest(http.MethodPatch, "/api/workspaces/ws-matrix/chats/chat-owned", bytes.NewBufferString(`{"name":"renamed"}`)))
		}
		if rec := rename(); rec.Code != http.StatusOK {
			t.Fatalf("editor rename = %d %s, want 200", rec.Code, rec.Body.String())
		}
		if err := f.identities.PutGrant(identity.Grant{ProjectID: "ws-matrix", Principal: "user:editor", Role: identity.RoleFollower}); err != nil {
			t.Fatal(err)
		}
		if rec := rename(); rec.Code != http.StatusForbidden {
			t.Fatalf("rename after downgrade to follower = %d %s, want 403", rec.Code, rec.Body.String())
		}
		if err := f.identities.PutUser(identity.User{ID: "editor", Disabled: true}); err != nil {
			t.Fatal(err)
		}
		if rec := rename(); rec.Code != http.StatusUnauthorized {
			t.Fatalf("rename after disable = %d %s, want 401", rec.Code, rec.Body.String())
		}
	})
}

func TestCreateWorkspaceWithoutPrincipalIsUnauthorized(t *testing.T) {
	f := newAuthzFixture(t)
	root, err := filepath.EvalSymlinks(f.server.cfg.Root)
	if err != nil {
		t.Fatal(err)
	}
	f.server.cfg.Root = root
	body, err := json.Marshal(createWorkspaceRequest{Name: "Anonymous", Path: root})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/workspaces", bytes.NewReader(body))
	if projects := f.server.visibleProjects(request); len(projects) != 0 {
		t.Fatalf("projects visible without a principal = %v, want none", projects)
	}
	response := httptest.NewRecorder()

	f.server.Handler().ServeHTTP(response, request)

	if response.Code != http.StatusUnauthorized {
		t.Fatalf("create workspace without principal = %d %s, want 401", response.Code, response.Body.String())
	}
	if got := f.cursors.ListWorkspaces(); len(got) != 2 {
		t.Fatalf("workspaces after unauthenticated create = %d, want original 2", len(got))
	}
}
