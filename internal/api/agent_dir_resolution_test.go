package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/cursorstore"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/session"
)

func provisionAgentHome(t *testing.T, store *identity.Store, userID, home string) string {
	t.Helper()
	idRange, err := identity.NewUIDRange(20000, 59999)
	if err != nil {
		t.Fatal(err)
	}
	account, err := store.ReserveAccount(identity.AccountAllocation{
		UserID: userID, Username: "omo-u-" + userID, Home: home,
	}, idRange)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.MarkAccountProvisioned(account); err != nil {
		t.Fatal(err)
	}
	agentDir := filepath.Join(home, ".omo", "agent")
	if err := os.MkdirAll(agentDir, 0o700); err != nil {
		t.Fatal(err)
	}
	return agentDir
}

func seedOwnedGoal(t *testing.T, agentDir, cwd, parent, objective string) {
	t.Helper()
	path, ok := session.GoalStatePath(agentDir, cwd, parent)
	if !ok {
		t.Fatal("goal path rejected")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	body := `{"version":1,"goal":{"threadId":"` + parent + `","objective":"` + objective + `","status":"active"}}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func agentProjectStore(agentDir, cwd string) string {
	canonical, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256([]byte(canonical))
	return filepath.Join(agentDir, "projects", filepath.Base(canonical)+"-"+hex.EncodeToString(sum[:])[:12], "senpi-task")
}

func seedAgentOwnedActivity(t *testing.T, base, parent, task string) {
	t.Helper()
	writeTaskStoreJSON(t, filepath.Join(base, "tasks", "owned.json"), map[string]any{
		"task_id": task, "status": "running", "parent_session_id": parent,
		"owner": map[string]any{"kind": "dag", "runId": "run-" + task, "nodeId": "node-00"},
	})
	run := dagFixtureRun("run-"+task, 1, 10)
	run["parentSessionId"] = parent
	run["nodes"].([]map[string]any)[0]["taskId"] = task
	writeDagFixture(t, filepath.Join(base, "dag", "runs", "owned.json"), run)
}

func TestAgentDirResolution(t *testing.T) {
	fixture := newAuthzFixture(t)
	fixture.server.cfg.MultiUser = true
	ownerDir := provisionAgentHome(t, fixture.identities, "owner", t.TempDir())
	creatorDir := provisionAgentHome(t, fixture.identities, "editor", t.TempDir())
	followerDir := provisionAgentHome(t, fixture.identities, "follower", t.TempDir())
	chat := cursorstore.Chat{
		ID: "chat-engine-owner", WorkspaceID: "ws-matrix", CWD: fixture.cursors.ListWorkspaces()[0].Path,
		CreatedBy: "editor", EngineOwner: "owner", DurableSessionID: "parent-owner",
		Name: "owner chat", SessionFile: filepath.Join(ownerDir, "sessions", "parent-owner.jsonl"),
	}
	for _, workspace := range fixture.cursors.ListWorkspaces() {
		if workspace.ID == chat.WorkspaceID {
			chat.CWD = workspace.Path
		}
	}
	if err := fixture.cursors.SaveChat(chat); err != nil {
		t.Fatal(err)
	}
	for dir, task := range map[string]string{ownerDir: "owner-task", creatorDir: "creator-task", followerDir: "follower-task"} {
		seedOwnedGoal(t, dir, chat.CWD, chat.DurableSessionID, strings.TrimSuffix(task, "-task")+" objective")
		seedAgentOwnedActivity(t, agentProjectStore(dir, chat.CWD), chat.DurableSessionID, task)
	}
	ownerRecency := time.UnixMilli(1_800_000_000_111)
	writeDiskSession(t, ownerDir, chat.CWD, chat.DurableSessionID, "Owner history", ownerRecency)
	writeDiskSession(t, followerDir, chat.CWD, chat.DurableSessionID, "Follower history", ownerRecency.Add(time.Hour))

	httpServer := httptest.NewServer(fixture.server.Handler())
	t.Cleanup(httpServer.Close)
	get := func(path string) (int, []byte) {
		t.Helper()
		request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, httpServer.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		request.AddCookie(&http.Cookie{Name: "th_session", Value: fixture.tokens["follower"]})
		response, err := httpServer.Client().Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		body, err := io.ReadAll(response.Body)
		if err != nil {
			t.Fatal(err)
		}
		return response.StatusCode, body
	}
	base := "/api/workspaces/" + chat.WorkspaceID + "/chats/" + chat.ID
	for _, endpoint := range []string{"/goal", "/tasks", "/dag-runs", "/dag-runs/run-owner-task", "/activity"} {
		status, body := get(base + endpoint)
		if status != http.StatusOK {
			t.Fatalf("GET %s = %d: %s", endpoint, status, body)
		}
		switch endpoint {
		case "/goal":
			if !bytes.Contains(body, []byte("owner objective")) || bytes.Contains(body, []byte("creator objective")) {
				t.Fatalf("goal came from the wrong engine: %s", body)
			}
		case "/tasks":
			if !bytes.Contains(body, []byte("owner-task")) || bytes.Contains(body, []byte("creator-task")) {
				t.Fatalf("tasks came from the wrong engine: %s", body)
			}
		case "/dag-runs":
			if !bytes.Contains(body, []byte("run-owner-task")) || bytes.Contains(body, []byte("run-creator-task")) {
				t.Fatalf("DAG catalog came from the wrong engine: %s", body)
			}
		case "/dag-runs/run-owner-task":
			if !bytes.Contains(body, []byte("owner-task")) {
				t.Fatalf("DAG detail came from the wrong engine: %s", body)
			}
		case "/activity":
			var response chatActivityResponse
			if err := json.Unmarshal(body, &response); err != nil {
				t.Fatal(err)
			}
			if response.TaskDigest == nil || len(response.TaskDigest.Tasks) != 1 || response.TaskDigest.Tasks[0].TaskID != "owner-task" {
				t.Fatalf("activity history came from the wrong engine: %s", body)
			}
		}
	}
	status, body := get("/api/workspaces/" + chat.WorkspaceID + "/sessions")
	if status != http.StatusOK {
		t.Fatalf("GET workspace sessions = %d: %s", status, body)
	}
	var page sessionHistoryPage
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatal(err)
	}
	var ownerHistory *sessionHistoryItem
	for i := range page.Items {
		if page.Items[i].ID == chat.ID {
			ownerHistory = &page.Items[i]
			break
		}
	}
	if ownerHistory == nil || ownerHistory.RecencyMs != ownerRecency.UnixMilli() {
		t.Fatalf("workspace history did not use the engine owner's session: %+v", page.Items)
	}
}

func TestAgentDirResolutionUnreadableOwnerDirectoryDoesNotFallBack(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows ignores directory permission bits, so the owner directory cannot be made unreadable")
	}
	fixture := newAuthzFixture(t)
	fixture.server.cfg.MultiUser = true
	ownerDir := provisionAgentHome(t, fixture.identities, "owner", t.TempDir())
	followerDir := provisionAgentHome(t, fixture.identities, "follower", t.TempDir())
	var workspace cursorstore.Workspace
	for _, candidate := range fixture.cursors.ListWorkspaces() {
		if candidate.ID == "ws-matrix" {
			workspace = candidate
			break
		}
	}
	chat := cursorstore.Chat{ID: "chat-unreadable-owner", WorkspaceID: "ws-matrix", CWD: workspace.Path, CreatedBy: "owner", DurableSessionID: "parent-owner"}
	if err := fixture.cursors.SaveChat(chat); err != nil {
		t.Fatal(err)
	}
	seedOwnedGoal(t, ownerDir, chat.CWD, chat.DurableSessionID, "owner secret")
	seedOwnedGoal(t, followerDir, chat.CWD, chat.DurableSessionID, "follower fallback secret")
	sessionsDir := filepath.Join(ownerDir, "sessions")
	if err := os.Chmod(sessionsDir, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(sessionsDir, 0o700); err != nil {
			t.Errorf("restore owner session directory permissions: %v", err)
		}
	})
	var logs bytes.Buffer
	fixture.server.logger = slog.New(slog.NewTextHandler(&logs, nil))
	httpServer := httptest.NewServer(fixture.server.Handler())
	t.Cleanup(httpServer.Close)
	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, httpServer.URL+"/api/workspaces/ws-matrix/chats/"+chat.ID+"/goal", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.AddCookie(&http.Cookie{Name: "th_session", Value: fixture.tokens["follower"]})
	response, err := httpServer.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusInternalServerError || bytes.Contains(body, []byte("follower fallback secret")) {
		t.Fatalf("unreadable owner response = %d %s", response.StatusCode, body)
	}
	if !strings.Contains(logs.String(), "permission denied") {
		t.Fatalf("owner read failure cause was not logged: %s", logs.String())
	}
}
