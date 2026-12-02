package wsbridge

import (
	"context"
	"encoding/json"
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

func TestSessionsSubscribeStopsEventsAfterRoleRevocation(t *testing.T) {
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
	if err := cursor.SaveChat(cursorstore.Chat{ID: "chat", WorkspaceID: "project", CWD: t.TempDir(), Name: "Chat"}); err != nil {
		t.Fatal(err)
	}
	source := newTestActivitySource()
	initial := activitySummary("chat")
	initial.Title = "initial"
	source.initial = []session.Summary{initial}
	manager := session.NewManager(session.Config{})
	t.Cleanup(func() { _ = manager.CloseAll(context.Background()) })
	handler := New(Config{
		Manager: manager, Store: cursor, ActivitySource: source, Authorize: identity.NewAuthorizer(identities, func(string) bool { return true }).ProjectRole,
		Principal: func(r *http.Request) (auth.Principal, bool) {
			cookie, err := r.Cookie("test-user")
			if err != nil {
				return auth.Principal{}, false
			}
			return auth.Principal{UserID: cookie.Value}, true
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
	frames.nextMatching(t, "sessions.activity", 5*time.Second, func(frame map[string]any) bool {
		return frame["sessionId"] == "chat" && frame["title"] == "initial"
	})

	if err := identities.PutUser(identity.User{ID: "viewer", DisplayName: "Viewer", Disabled: true}); err != nil {
		t.Fatal(err)
	}
	revoked := activitySummary("chat")
	revoked.Title = "revoked"
	source.publish(revoked)
	if err := identities.PutUser(identity.User{ID: "viewer", DisplayName: "Viewer"}); err != nil {
		t.Fatal(err)
	}
	fence := activitySummary("chat")
	fence.Title = "visible fence"
	source.publish(fence)
	frames.nextMatching(t, "sessions.activity", 5*time.Second, func(frame map[string]any) bool {
		return frame["sessionId"] == "chat" && frame["title"] == "visible fence"
	})

	frames.mu.Lock()
	defer frames.mu.Unlock()
	for _, raw := range frames.frames {
		var frame map[string]any
		if err := json.Unmarshal(raw, &frame); err != nil {
			t.Fatal(err)
		}
		if frame["type"] == "sessions.activity" && frame["title"] == "revoked" {
			t.Fatal("activity emitted while project access was revoked")
		}
	}
	handler.cfg.Authorize = func(string, string) identity.Role { return identity.RoleOwner }
	if (&connection{bridge: handler, principal: auth.Principal{UserID: "viewer"}}).activityVisible(activitySummary("unmapped")) {
		t.Fatal("unmapped activity was visible without a project grant")
	}
}
