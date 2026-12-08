package wsbridge

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/auth"
	"github.com/DevNewbie1826/omo-webchat/internal/cursorstore"
	"github.com/DevNewbie1826/omo-webchat/internal/engines"
	"github.com/DevNewbie1826/omo-webchat/internal/omorpc"
	"github.com/DevNewbie1826/omo-webchat/internal/omorpc/omorpctest"
	"github.com/DevNewbie1826/omo-webchat/internal/session"
	"github.com/lxzan/gws"
)

func TestGoalWatchReadsTheChatOwnersAgentDirectory(t *testing.T) {
	dir, err := os.MkdirTemp("", "wsba-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	ownerDir, creatorDir := t.TempDir(), t.TempDir()
	agentDirs := map[string]string{"owner": ownerDir, "creator": creatorDir}
	resolver := engines.AgentDirResolver{
		MultiUser: true,
		UserAgentDir: func(userID string) (string, error) {
			agentDir, ok := agentDirs[userID]
			if !ok {
				return "", errors.New("unknown test user")
			}
			return agentDir, nil
		},
	}
	daemon := omorpctest.New(dir)
	if err := daemon.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(daemon.Stop)
	client, err := omorpc.Dial(t.Context(), daemon.SocketPath())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	store, err := cursorstore.Open(filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SaveWorkspace(cursorstore.Workspace{ID: "ws-owner-dir", Name: "work", Path: dir}); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveChat(cursorstore.Chat{
		ID: "chat-owner-dir", WorkspaceID: "ws-owner-dir", CWD: dir, Name: "owner chat",
		CreatedBy: "creator", EngineOwner: "owner",
	}); err != nil {
		t.Fatal(err)
	}
	manager := session.NewManager(session.Config{Client: client, Store: (*CursorStore)(store)})
	t.Cleanup(func() { _ = manager.CloseAll(context.Background()) })
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	sessions := auth.NewSessionStore(t.Context(), "pw", logger)
	token, err := sessions.Create(t.Context(), "local")
	if err != nil {
		t.Fatal(err)
	}
	handler := sessions.Middleware(func(userID string) (auth.Principal, bool) {
		return auth.Principal{UserID: userID, Admin: userID == "local"}, userID == "local"
	}, New(Config{
		Manager: manager, Store: store, MultiUser: true, ServerVersion: client.ServerVersion(),
		Logger: logger, AgentDirFor: resolver.AgentDirFor,
		Principal: LocalAdminForTests, Authorize: AllowAllForTests,
	}))
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	frames := &collector{notify: make(chan struct{}, 256)}
	conn, _, err := gws.NewClient(frames, &gws.ClientOption{
		Addr:          "ws" + strings.TrimPrefix(server.URL, "http"),
		RequestHeader: map[string][]string{"Cookie": {auth.CookieName + "=" + token}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.WriteClose(1000, nil) })
	go conn.ReadLoop()
	frames.next(t, "hello")
	writeClient(t, conn, map[string]any{"type": "hello", "version": 2})
	writeClient(t, conn, map[string]any{"type": "chat.create", "wsId": "ws-owner-dir", "chatId": "chat-owner-dir"})
	frames.next(t, "ready")
	initial := frames.nextWithin(t, "chat.goal", 5*time.Second)
	if goal, exists := initial["goal"]; !exists || goal != nil {
		t.Fatalf("bind-time frame = %v, want explicit goal:null", initial)
	}

	chat, err := store.GetChat("chat-owner-dir")
	if err != nil {
		t.Fatal(err)
	}
	if chat.EngineOwner != "owner" || chat.CreatedBy != "creator" || chat.DurableSessionID == "" {
		t.Fatalf("opened chat identity = %+v, want owner, creator and a durable session", chat)
	}
	writeGoal := func(agentDir, objective string) {
		t.Helper()
		path, ok := session.GoalStatePath(agentDir, chat.CWD, chat.DurableSessionID)
		if !ok {
			t.Fatal("goal path rejected")
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		body, err := json.Marshal(map[string]any{
			"version": 1,
			"goal": map[string]any{
				"threadId": chat.DurableSessionID, "objective": objective, "status": "active",
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, body, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeGoal(ownerDir, "owner objective")
	writeGoal(creatorDir, "creator objective")

	frame := frames.nextWithin(t, "chat.goal", 5*time.Second)
	goal, ok := frame["goal"].(map[string]any)
	if !ok || goal["objective"] != "owner objective" {
		t.Fatalf("goal-watch frame = %v, want the engine owner's goal", frame)
	}
}
