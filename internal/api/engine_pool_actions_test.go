package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/config"
	"github.com/DevNewbie1826/omo-webchat/internal/cursorstore"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/rpcwatch"
	"github.com/DevNewbie1826/omo-webchat/internal/session"
	"github.com/DevNewbie1826/omo-webchat/internal/wsbridge"
)

func TestMultiEngineEnrollmentChoosesNearestAccessibleProject(t *testing.T) {
	fixture := newAuthzFixture(t)
	root := t.TempDir()
	outer := filepath.Join(root, "shared")
	inner := filepath.Join(outer, "nested")
	other := filepath.Join(root, "private")
	for _, path := range []string{outer, inner, other} {
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, workspace := range []cursorstore.Workspace{
		{ID: "outer", Name: "Outer", Path: outer},
		{ID: "inner", Name: "Inner", Path: inner},
		{ID: "private", Name: "Private", Path: other},
	} {
		if err := fixture.cursors.SaveWorkspace(workspace); err != nil {
			t.Fatal(err)
		}
	}
	users := []string{"alice", "bob", "carol", "dave"}
	for _, userID := range users {
		if err := fixture.identities.PutUser(identity.User{ID: userID}); err != nil {
			t.Fatal(err)
		}
	}
	for _, grant := range []identity.Grant{
		{ProjectID: "outer", Principal: "user:alice", Role: identity.RoleEditor},
		{ProjectID: "inner", Principal: "user:alice", Role: identity.RoleEditor},
		{ProjectID: "outer", Principal: "user:bob", Role: identity.RoleEditor},
		{ProjectID: "private", Principal: "user:carol", Role: identity.RoleEditor},
		{ProjectID: "inner", Principal: "user:dave", Role: identity.RoleFollower},
	} {
		if err := fixture.identities.PutGrant(grant); err != nil {
			t.Fatal(err)
		}
	}
	fixture.server.cfg = &config.Config{Root: root, MultiUser: true}
	snapshots := map[string][]rpcwatch.Session{
		"alice": {observedEngineSession(inner, "alice-session")},
		"bob":   {observedEngineSession(inner, "bob-session")},
		"carol": {observedEngineSession(outer, "carol-session")},
		"dave":  {observedEngineSession(inner, "dave-session")},
	}

	for userID, snapshot := range snapshots {
		if err := fixture.server.reconcileEnrollmentFor(userID, snapshot); err != nil {
			t.Fatalf("reconcile %s engine: %v", userID, err)
		}
	}

	chats := append(fixture.cursors.ListChats("outer"), fixture.cursors.ListChats("inner")...)
	if len(chats) != 2 {
		t.Fatalf("enrolled chats = %+v, want Alice and Bob only", chats)
	}
	got := make(map[string]cursorstore.Chat, len(chats))
	for _, chat := range chats {
		got[chat.DurableSessionID] = chat
	}
	for id, want := range map[string]struct {
		workspace string
		owner     string
	}{
		"alice-session": {workspace: "inner", owner: "alice"},
		"bob-session":   {workspace: "outer", owner: "bob"},
	} {
		chat := got[id]
		if chat.WorkspaceID != want.workspace || chat.CreatedBy != want.owner || chat.EngineOwner != want.owner {
			t.Errorf("%s enrollment = %+v, want workspace %s owned by %s", id, chat, want.workspace, want.owner)
		}
	}
	if len(fixture.cursors.ListWorkspaces()) != 5 {
		t.Fatalf("workspace count = %d, inaccessible sessions created a project", len(fixture.cursors.ListWorkspaces()))
	}
}

func TestLiveOverviewMergesSnapshotsFromEveryEngine(t *testing.T) {
	fixture := newAuthzFixture(t)
	for index := range 4 {
		durableID := "engine-session-" + string(rune('A'+index))
		if err := fixture.cursors.SaveChat(cursorstore.Chat{
			ID: "chat-" + durableID, WorkspaceID: "ws-matrix", CreatedBy: "user-" + string(rune('A'+index)),
			EngineOwner: "user-" + string(rune('A'+index)), DurableSessionID: durableID, CWD: fixture.cursors.StateDir(),
		}); err != nil {
			t.Fatal(err)
		}
	}
	fixture.server.manager = session.NewManager(session.Config{Store: (*wsbridge.CursorStore)(fixture.cursors)})
	t.Cleanup(func() {
		if err := fixture.server.manager.CloseAll(context.Background()); err != nil {
			t.Error(err)
		}
	})
	fixture.server.engineSnapshots = map[string][]rpcwatch.Session{
		"user-A": {{DurableSessionID: "engine-session-A", Status: "working"}},
		"user-B": {{DurableSessionID: "engine-session-B", Status: "working"}},
		"user-C": {{DurableSessionID: "engine-session-C", Status: "working"}},
		"user-D": {{DurableSessionID: "engine-session-D", Status: "working"}},
	}

	fixture.server.applyEngineSnapshots(t.Context())

	rows := fixture.server.manager.LiveSummaries()
	if len(rows) != 4 {
		t.Fatalf("merged live summaries = %+v, want all four engines", rows)
	}
}

func observedEngineSession(cwd, durableID string) rpcwatch.Session {
	return rpcwatch.Session{
		SessionID: "rpc-" + durableID, DurableSessionID: durableID,
		SessionPath: filepath.Join(cwd, durableID+".jsonl"), Cwd: cwd, Status: "working",
	}
}

func TestRestartJobReportsPerEngineErrorsAndCapsConcurrency(t *testing.T) {
	fixture := newAuthzFixture(t)
	fixture.server.cfg.MultiUser = true
	users := []string{"A", "B", "C", "D", "E", "F", "G", "H", "I"}
	fixture.server.runningEngineUsers = func() []string { return slices.Clone(users) }
	fixture.server.restartBudget = time.Second
	started := make(chan string, len(users))
	finished := make(chan struct{}, len(users))
	release := make(chan struct{})
	var mu sync.Mutex
	active, maximum := 0, 0
	fixture.server.restartUserEngine = func(ctx context.Context, userID string) (string, string, error) {
		mu.Lock()
		active++
		maximum = max(maximum, active)
		mu.Unlock()
		started <- userID
		select {
		case <-release:
		case <-ctx.Done():
			mu.Lock()
			active--
			mu.Unlock()
			finished <- struct{}{}
			return "", "", ctx.Err()
		}
		mu.Lock()
		active--
		mu.Unlock()
		finished <- struct{}{}
		if userID == "B" {
			return "before-B", "", errors.New("daemon B refused restart")
		}
		return "before-" + userID, "after-" + userID, nil
	}
	handler := fixture.server.Handler()
	request := systemRestartRequest(t, fixture.server, t.Context(), "{}", false)
	request.AddCookie(&http.Cookie{Name: "th_session", Value: fixture.tokens["admin"]})
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusAccepted {
		t.Fatalf("restart response = %d %s, want 202", response.Code, response.Body.String())
	}
	var accepted struct {
		JobID string `json:"jobId"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &accepted); err != nil || accepted.JobID == "" {
		t.Fatalf("restart response body = %s (decode error %v)", response.Body.String(), err)
	}
	for range maxConcurrentEngineRestarts {
		select {
		case <-started:
		case <-time.After(5 * time.Second):
			t.Fatal("restart job did not start four engines concurrently")
		}
	}
	close(release)
	for range users {
		select {
		case <-finished:
		case <-time.After(5 * time.Second):
			t.Fatal("restart job did not finish every engine")
		}
	}
	fixture.server.restartJobMu.Lock()
	job := fixture.server.restartJobs[accepted.JobID]
	fixture.server.restartJobMu.Unlock()
	select {
	case <-job.done:
	case <-time.After(5 * time.Second):
		t.Fatal("restart job did not publish its final status")
	}
	mu.Lock()
	gotMaximum := maximum
	mu.Unlock()
	if gotMaximum != maxConcurrentEngineRestarts {
		t.Fatalf("maximum concurrent restarts = %d, want exactly %d", gotMaximum, maxConcurrentEngineRestarts)
	}

	statusRequest := httptest.NewRequest(http.MethodGet, "/api/system/engine/restart/"+accepted.JobID, nil)
	statusRequest.AddCookie(&http.Cookie{Name: "th_session", Value: fixture.tokens["admin"]})
	status := httptest.NewRecorder()
	handler.ServeHTTP(status, statusRequest)
	var result restartJob
	if status.Code != http.StatusOK || json.Unmarshal(status.Body.Bytes(), &result) != nil {
		t.Fatalf("restart job status = %d %s", status.Code, status.Body.String())
	}
	if result.Status != "completed_with_errors" || len(result.Engines) != len(users) {
		t.Fatalf("restart job result = %+v", result)
	}
	succeeded := 0
	failed := 0
	for _, engine := range result.Engines {
		if engine.Status == "succeeded" && engine.Before == "before-"+engine.UserID && engine.After == "after-"+engine.UserID {
			succeeded++
		}
		if engine.UserID == "B" && engine.Status == "failed" && engine.Error == "daemon B refused restart" {
			failed++
		}
	}
	if succeeded != len(users)-1 || failed != 1 {
		t.Fatalf("restart results = %+v, successes=%d failed-B=%d", result.Engines, succeeded, failed)
	}
}

func TestMultiUserUpdateRequiresImageReplacement(t *testing.T) {
	fixture := newAuthzFixture(t)
	fixture.server.cfg.MultiUser = true
	fixture.server.updateInstallation = func(context.Context) error {
		t.Fatal("multi-user update attempted to mutate the running installation")
		return nil
	}
	response := httptest.NewRecorder()
	request := systemUpdateRequest(t, fixture.server, t.Context(), "{}", false)
	request.AddCookie(&http.Cookie{Name: "th_session", Value: fixture.tokens["admin"]})
	fixture.server.Handler().ServeHTTP(response, request)
	var result map[string]string
	if response.Code != http.StatusConflict || json.Unmarshal(response.Body.Bytes(), &result) != nil ||
		result["code"] != "update_via_image" || result["error"] != "update_via_image" {
		t.Fatalf("multi-user update = %d %s, want 409 update_via_image", response.Code, response.Body.String())
	}
}
