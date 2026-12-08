package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/cursorstore"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/rpcwatch"
	"github.com/DevNewbie1826/omo-webchat/internal/session"
	"github.com/DevNewbie1826/omo-webchat/internal/wsbridge"
)

func TestWorkspaceCatalogShowsAllToAdminsAndOnlyGrantedProjectsToEditors(t *testing.T) {
	fixture := newAuthzFixture(t)
	if err := fixture.identities.PutUser(identity.User{ID: "second"}); err != nil {
		t.Fatal(err)
	}
	if err := fixture.identities.PutGrant(identity.Grant{ProjectID: "ws-other", Principal: "user:second", Role: identity.RoleEditor}); err != nil {
		t.Fatal(err)
	}
	token, err := fixture.server.sessions.Create(t.Context(), "second")
	if err != nil {
		t.Fatal(err)
	}
	fixture.tokens["second"] = token
	handler := fixture.server.Handler()

	list := func(userID string) []workspaceResponse {
		t.Helper()
		request := httptest.NewRequest(http.MethodGet, "/api/workspaces", nil)
		request.AddCookie(&http.Cookie{Name: "th_session", Value: fixture.tokens[userID]})
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusOK {
			t.Fatalf("GET /api/workspaces as %s = %d: %s", userID, recorder.Code, recorder.Body.String())
		}
		var rows []workspaceResponse
		if err := json.Unmarshal(recorder.Body.Bytes(), &rows); err != nil {
			t.Fatalf("decode workspace catalog as %s: %v", userID, err)
		}
		return rows
	}

	adminRows := list("admin")
	if len(adminRows) != len(fixture.cursors.ListWorkspaces()) {
		t.Fatalf("admin workspace count = %d, want all %d cursorstore workspaces", len(adminRows), len(fixture.cursors.ListWorkspaces()))
	}
	for _, row := range adminRows {
		if row.Role != "owner" {
			t.Errorf("admin workspace %s role = %q, want owner", row.ID, row.Role)
		}
	}

	editorRows := list("editor")
	if len(editorRows) != 1 || editorRows[0].ID != "ws-matrix" || editorRows[0].Role != "editor" {
		t.Fatalf("editor workspace catalog = %+v, want only ws-matrix with editor role", editorRows)
	}
	secondRows := list("second")
	if len(secondRows) != 1 || secondRows[0].ID != "ws-other" || secondRows[0].Role != "editor" {
		t.Fatalf("second workspace catalog = %+v, want only ws-other with editor role", secondRows)
	}
}

func TestEditorCannotRestartSystemEngine(t *testing.T) {
	fixture := newAuthzFixture(t)
	request := httptest.NewRequest(http.MethodPost, "/api/system/engine/restart", nil)
	request.AddCookie(&http.Cookie{Name: "th_session", Value: fixture.tokens["editor"]})
	recorder := httptest.NewRecorder()

	fixture.server.Handler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusForbidden {
		t.Fatalf("editor POST /api/system/engine/restart = %d: %s, want 403", recorder.Code, recorder.Body.String())
	}
	assertDenialBody(t, "editor system restart", recorder)
}

func TestLiveSessionCatalogFiltersByCurrentProjectVisibility(t *testing.T) {
	fixture := newAuthzFixture(t)
	for _, chat := range []cursorstore.Chat{
		{ID: "live-granted", WorkspaceID: "ws-matrix", DurableSessionID: "durable-granted", CWD: fixture.cursors.StateDir()},
		{ID: "live-ungranted", WorkspaceID: "ws-other", DurableSessionID: "durable-ungranted", CWD: fixture.cursors.StateDir()},
	} {
		if err := fixture.cursors.SaveChat(chat); err != nil {
			t.Fatal(err)
		}
	}
	fixture.server.manager = session.NewManager(session.Config{Store: (*wsbridge.CursorStore)(fixture.cursors)})
	t.Cleanup(func() {
		if err := fixture.server.manager.CloseAll(context.Background()); err != nil {
			t.Error(err)
		}
	})
	fixture.server.manager.ApplyDaemonSessions([]session.DaemonSession{
		{DurableSessionID: "durable-granted", Status: "running"},
		{DurableSessionID: "durable-ungranted", Status: "running"},
	})

	handler := fixture.server.Handler()
	list := func(userID string) liveSessionsResponse {
		t.Helper()
		request := httptest.NewRequest(http.MethodGet, "/api/sessions/live", nil)
		request.AddCookie(&http.Cookie{Name: "th_session", Value: fixture.tokens[userID]})
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusOK {
			t.Fatalf("GET /api/sessions/live as %s = %d: %s", userID, recorder.Code, recorder.Body.String())
		}
		var response liveSessionsResponse
		if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
			t.Fatalf("decode live-session catalog as %s: %v", userID, err)
		}
		return response
	}

	adminRows := list("admin").Sessions
	if len(adminRows) != 2 {
		t.Fatalf("admin live-session count = %d, want both workspaces: %+v", len(adminRows), adminRows)
	}
	editorRows := list("editor").Sessions
	if len(editorRows) != 1 || editorRows[0].ID != "live-granted" {
		t.Fatalf("editor live-session catalog = %+v, want only live-granted", editorRows)
	}

	if err := fixture.identities.PutGrant(identity.Grant{ProjectID: "ws-matrix", Principal: "user:editor", Role: identity.RoleFollower}); err != nil {
		t.Fatal(err)
	}
	editorRows = list("editor").Sessions
	if len(editorRows) != 1 || editorRows[0].ID != "live-granted" {
		t.Fatalf("live-session catalog after grant downgrade = %+v, want visible follower session", editorRows)
	}
	request := httptest.NewRequest(http.MethodGet, "/api/workspaces", nil)
	request.AddCookie(&http.Cookie{Name: "th_session", Value: fixture.tokens["editor"]})
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	var workspaces []workspaceResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &workspaces); err != nil {
		t.Fatal(err)
	}
	if len(workspaces) != 1 || workspaces[0].Role != "follower" {
		t.Fatalf("workspace catalog after grant downgrade = %+v, want follower role", workspaces)
	}
}

// TestEnrolledWorkspaceVisibleOnlyToAdmins drives the real enrollment path
// (reconcileEnrollment via an rpcwatch tick) and asserts that the workspace it
// creates, which carries no grants, is listed for admins only until shared.
func TestEnrolledWorkspaceVisibleOnlyToAdmins(t *testing.T) {
	fixture := newAuthzFixture(t)
	if err := fixture.identities.PutUser(identity.User{ID: "local"}); err != nil {
		t.Fatal(err)
	}
	enrolledDir := filepath.Join(fixture.server.cfg.Root, "enrolled-secret-project")
	if err := os.MkdirAll(enrolledDir, 0o755); err != nil {
		t.Fatal(err)
	}
	before := make(map[string]bool)
	for _, workspace := range fixture.cursors.ListWorkspaces() {
		before[workspace.ID] = true
	}
	caller := &enrollmentCaller{sessions: []rpcwatch.Session{{
		DurableSessionID: "durable-enrolled",
		SessionPath:      filepath.Join(enrolledDir, "durable-enrolled.jsonl"),
		Cwd:              enrolledDir,
		Status:           "working",
	}}}
	fixture.server.rpcWatcher = rpcwatch.New(caller, rpcwatch.WithSnapshot(func(snapshot []rpcwatch.Session) {
		if err := fixture.server.reconcileEnrollment(snapshot); err != nil {
			t.Fatal(err)
		}
	}))
	fixture.server.rpcWatcher.Tick(t.Context())

	var enrolled cursorstore.Workspace
	for _, workspace := range fixture.cursors.ListWorkspaces() {
		if !before[workspace.ID] {
			enrolled = workspace
		}
	}
	if enrolled.ID == "" {
		t.Fatalf("enrollment created no workspace: %+v", fixture.cursors.ListWorkspaces())
	}
	// The enrollment path grants nothing: the workspace stays admin-only.
	for _, userID := range []string{"admin", "local", "owner", "editor", "follower", "outsider"} {
		if grant, ok := fixture.identities.Grant(enrolled.ID, "user:"+userID); ok {
			t.Fatalf("enrollment granted %s %+v, want no grants", userID, grant)
		}
	}

	list := func(userID string) ([]workspaceResponse, string) {
		t.Helper()
		request := httptest.NewRequest(http.MethodGet, "/api/workspaces", nil)
		request.AddCookie(&http.Cookie{Name: "th_session", Value: fixture.tokens[userID]})
		recorder := httptest.NewRecorder()
		fixture.server.Handler().ServeHTTP(recorder, request)
		if recorder.Code != http.StatusOK {
			t.Fatalf("GET /api/workspaces as %s = %d: %s", userID, recorder.Code, recorder.Body.String())
		}
		var rows []workspaceResponse
		if err := json.Unmarshal(recorder.Body.Bytes(), &rows); err != nil {
			t.Fatalf("decode workspace catalog as %s: %v", userID, err)
		}
		return rows, recorder.Body.String()
	}

	adminRows, _ := list("admin")
	var adminEnrolled *workspaceResponse
	for i := range adminRows {
		if adminRows[i].ID == enrolled.ID {
			adminEnrolled = &adminRows[i]
		}
	}
	if adminEnrolled == nil {
		t.Fatalf("admin catalog omits enrolled workspace %s: %+v", enrolled.ID, adminRows)
	}
	if adminEnrolled.Role != "owner" {
		t.Errorf("admin enrolled workspace role = %q, want owner", adminEnrolled.Role)
	}

	for _, userID := range []string{"editor", "follower", "outsider"} {
		rows, body := list(userID)
		for _, row := range rows {
			if row.ID == enrolled.ID {
				t.Errorf("%s catalog lists enrolled workspace %s with role %q", userID, row.ID, row.Role)
			}
		}
		if strings.Contains(body, enrolled.ID) {
			t.Errorf("%s catalog body leaks enrolled workspace id %s: %s", userID, enrolled.ID, body)
		}
		if strings.Contains(body, enrolled.Name) {
			t.Errorf("%s catalog body leaks enrolled workspace name %q: %s", userID, enrolled.Name, body)
		}
	}
}
