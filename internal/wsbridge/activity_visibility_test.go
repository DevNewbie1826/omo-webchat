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

func TestSessionsSubscribeFiltersCurrentProjectVisibility(t *testing.T) {
	identities, err := identity.Open(filepath.Join(t.TempDir(), "identity.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, user := range []identity.User{
		{ID: "admin", DisplayName: "Admin"},
		{ID: "owner", DisplayName: "Owner"},
		{ID: "editor", DisplayName: "Editor"},
		{ID: "follower", DisplayName: "Follower"},
		{ID: "outsider", DisplayName: "Outsider"},
	} {
		if err := identities.PutUser(user); err != nil {
			t.Fatal(err)
		}
	}
	grants := []identity.Grant{
		{ProjectID: "visible", Principal: "user:owner", Role: identity.RoleOwner},
		{ProjectID: "visible", Principal: "user:editor", Role: identity.RoleEditor},
		{ProjectID: "visible", Principal: "user:follower", Role: identity.RoleFollower},
	}
	// Every user follows the fence project, so its activity is delivered to
	// every subscriber and marks the end of the ordered activity stream.
	for _, userID := range []string{"owner", "editor", "follower", "outsider"} {
		grants = append(grants, identity.Grant{ProjectID: "fence", Principal: "user:" + userID, Role: identity.RoleFollower})
	}
	for _, grant := range grants {
		if err := identities.PutGrant(grant); err != nil {
			t.Fatal(err)
		}
	}
	cursor, err := cursorstore.Open(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, workspace := range []cursorstore.Workspace{
		{ID: "visible", Name: "Visible Project", Path: t.TempDir()},
		{ID: "hidden", Name: "Confidential Project", Path: t.TempDir()},
		{ID: "fence", Name: "Fence Project", Path: t.TempDir()},
	} {
		if err := cursor.SaveWorkspace(workspace); err != nil {
			t.Fatal(err)
		}
	}
	for _, chat := range []cursorstore.Chat{
		{ID: "chat-visible", WorkspaceID: "visible", CWD: t.TempDir(), Name: "Visible Chat"},
		{ID: "chat-hidden", WorkspaceID: "hidden", CWD: t.TempDir(), Name: "Confidential Chat"},
		{ID: "chat-fence", WorkspaceID: "fence", CWD: t.TempDir(), Name: "Fence Chat"},
	} {
		if err := cursor.SaveChat(chat); err != nil {
			t.Fatal(err)
		}
	}
	authorizer := identity.NewAuthorizer(identities, func(projectID string) bool {
		_, err := cursor.GetWorkspace(projectID)
		return err == nil
	})

	// chat-unmapped has no stored chat, so it belongs to no project: only an
	// admin may see it, through the admin-only unassigned-session capability.
	titles := map[string]string{
		"chat-unmapped": "Unassigned Session Name",
		"chat-visible":  "Visible Project Name",
		"chat-hidden":   "Confidential Project Name",
		"chat-fence":    "Fence Project Name",
	}
	summaryOrder := []string{"chat-unmapped", "chat-visible", "chat-hidden", "chat-fence"}
	for _, test := range []struct {
		userID  string
		visible map[string]bool
	}{
		{userID: "admin", visible: map[string]bool{"chat-unmapped": true, "chat-visible": true, "chat-hidden": true}},
		{userID: "owner", visible: map[string]bool{"chat-visible": true}},
		{userID: "editor", visible: map[string]bool{"chat-visible": true}},
		{userID: "follower", visible: map[string]bool{"chat-visible": true}},
		{userID: "outsider", visible: map[string]bool{}},
	} {
		t.Run(test.userID, func(t *testing.T) {
			source := newTestActivitySource()
			for _, chatID := range summaryOrder {
				summary := activitySummary(chatID)
				summary.Title = titles[chatID]
				source.initial = append(source.initial, summary)
			}
			manager := session.NewManager(session.Config{})
			t.Cleanup(func() { _ = manager.CloseAll(context.Background()) })
			principal := func(r *http.Request) (auth.Principal, bool) {
				cookie, err := r.Cookie("test-user")
				if err != nil {
					return auth.Principal{}, false
				}
				return auth.Principal{UserID: cookie.Value, Admin: cookie.Value == "admin"}, true
			}
			server := httptest.NewServer(New(Config{
				Manager: manager, Store: cursor, ActivitySource: source, Principal: principal,
				Authorize: func(userID, projectID string) identity.Role {
					if userID == "admin" {
						return identity.RoleOwner
					}
					return authorizer.ProjectRole(userID, projectID)
				},
			}))
			t.Cleanup(server.Close)
			frames := &collector{notify: make(chan struct{}, 32)}
			conn, _, err := gws.NewClient(frames, &gws.ClientOption{
				Addr:          "ws" + strings.TrimPrefix(server.URL, "http"),
				RequestHeader: http.Header{"Cookie": []string{"test-user=" + test.userID}},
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

			for _, chatID := range summaryOrder {
				event := activitySummary(chatID)
				event.Title = titles[chatID]
				source.publish(event)
			}

			// The pump writes activity in order, so the second (live) fence frame
			// arrives only after every earlier initial and live item was delivered
			// or dropped.
			for range 2 {
				frames.nextMatching(t, "sessions.activity", 5*time.Second, func(frame map[string]any) bool {
					return frame["sessionId"] == "chat-fence"
				})
			}

			got := make(map[string]int)
			frames.mu.Lock()
			defer frames.mu.Unlock()
			for _, frame := range frames.decoded {
				if frame.typ != "sessions.activity" {
					continue
				}
				var payload map[string]any
				if err := json.Unmarshal(frame.raw, &payload); err != nil {
					t.Fatal(err)
				}
				chatID, _ := payload["sessionId"].(string)
				if !test.visible[chatID] {
					t.Fatalf("unauthorized activity leaked session ID %q (title %v) to %s", chatID, payload["title"], test.userID)
				}
				if payload["title"] != titles[chatID] {
					t.Fatalf("activity title for %q = %v, want %q", chatID, payload["title"], titles[chatID])
				}
				got[chatID]++
			}
			for chatID := range test.visible {
				if got[chatID] != 2 {
					t.Errorf("activity frames for %q = %d, want initial and live event", chatID, got[chatID])
				}
			}
		})
	}
}

func TestActivityVisibilityUsesCurrentRoleAndDeniesMissingAuthorizer(t *testing.T) {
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
	manager := session.NewManager(session.Config{})
	t.Cleanup(func() { _ = manager.CloseAll(context.Background()) })
	handler := New(Config{Manager: manager, Store: cursor, Authorize: identity.NewAuthorizer(identities, func(string) bool { return true }).ProjectRole})
	conn := &connection{bridge: handler, principal: auth.Principal{UserID: "viewer"}}
	summary := activitySummary("chat")
	if !conn.activityVisible(summary) {
		t.Fatal("editor should see project activity")
	}
	if err := identities.PutUser(identity.User{ID: "viewer", DisplayName: "Viewer", Disabled: true}); err != nil {
		t.Fatal(err)
	}
	if conn.activityVisible(summary) {
		t.Fatal("disabled user still sees project activity")
	}
	handler.cfg.Authorize = nil
	if conn.activityVisible(summary) {
		t.Fatal("activity was visible without an authorizer")
	}
}
