package wsbridge

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lxzan/gws"

	"github.com/DevNewbie1826/omo-webchat/internal/auth"
	"github.com/DevNewbie1826/omo-webchat/internal/cursorstore"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/session"
)

func TestSessionsSubscribeRechecksAccessBeforeQueuedActivityWrite(t *testing.T) {
	identities, err := identity.Open(filepath.Join(t.TempDir(), "identity.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := identities.PutUser(identity.User{ID: "viewer", DisplayName: "Viewer"}); err != nil {
		t.Fatal(err)
	}
	if err := identities.PutGrant(identity.Grant{ProjectID: "project", Principal: "user:viewer", Role: identity.RoleEditor}); err != nil {
		t.Fatal(err)
	}
	cursor, err := cursorstore.Open(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := cursor.SaveWorkspace(cursorstore.Workspace{ID: "project", Name: "Project", Path: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	if err := cursor.SaveChat(cursorstore.Chat{ID: "chat", WorkspaceID: "project", CWD: t.TempDir(), Name: "Private Chat"}); err != nil {
		t.Fatal(err)
	}
	authorizer := identity.NewAuthorizer(identities, func(string) bool { return true })
	checks := make(chan identity.Role, 2)
	source := newTestActivitySource()
	manager := session.NewManager(session.Config{})
	t.Cleanup(func() { _ = manager.CloseAll(context.Background()) })
	principal := func(r *http.Request) (auth.Principal, bool) {
		cookie, err := r.Cookie("test-user")
		if err != nil {
			return auth.Principal{}, false
		}
		return auth.Principal{UserID: cookie.Value}, true
	}
	handler := New(Config{
		Manager: manager, Store: cursor, ActivitySource: source, Principal: principal,
		Authorize: func(userID, projectID string) identity.Role {
			role := authorizer.ProjectRole(userID, projectID)
			checks <- role
			return role
		},
	})
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	frames := &collector{notify: make(chan struct{}, 32)}
	conn, _, err := gws.NewClient(frames, &gws.ClientOption{
		Addr:          "ws" + strings.TrimPrefix(server.URL, "http"),
		RequestHeader: http.Header{"Cookie": []string{"test-user=viewer"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	go conn.ReadLoop()
	t.Cleanup(func() { _ = conn.WriteClose(1000, nil) })
	frames.next(t, "hello")
	writeClient(t, conn, map[string]any{"type": "hello", "version": 2})
	writeClient(t, conn, map[string]any{"type": "sessions.subscribe", "mode": "all_live"})
	frames.next(t, "ack")

	var socket *connection
	handler.conns.Range(func(_, value any) bool {
		candidate := value.(*connection)
		if candidate.principal.UserID == "viewer" {
			socket = candidate
			return false
		}
		return true
	})
	if socket == nil {
		t.Fatal("authenticated websocket connection was not registered")
	}
	socket.activityMu.Lock()
	pump := socket.activity.pump
	socket.activityMu.Unlock()

	pump.sendMu.Lock()
	source.publish(activitySummary("chat"))
	select {
	case role := <-checks:
		if role != identity.RoleEditor {
			pump.sendMu.Unlock()
			t.Fatalf("role when activity was queued = %v, want editor", role)
		}
	case <-time.After(5 * time.Second):
		pump.sendMu.Unlock()
		t.Fatal("queued activity did not check the current role")
	}
	if err := identities.PutUser(identity.User{ID: "viewer", DisplayName: "Viewer", Disabled: true}); err != nil {
		pump.sendMu.Unlock()
		t.Fatal(err)
	}
	pump.sendMu.Unlock()

	select {
	case role := <-checks:
		if role != identity.RoleNone {
			t.Fatalf("role at activity delivery = %v, want none", role)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("activity delivery did not recheck the current role")
	}
	pump.sendMu.Lock()
	pump.sendMu.Unlock()

	frames.mu.Lock()
	defer frames.mu.Unlock()
	for _, frame := range frames.decoded {
		if frame.typ == "sessions.activity" {
			t.Fatalf("activity after access removal = %v", frame.raw)
		}
	}
}
