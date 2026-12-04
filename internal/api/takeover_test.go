package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/config"
	"github.com/DevNewbie1826/omo-webchat/internal/cursorstore"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/omorpc"
	"github.com/DevNewbie1826/omo-webchat/internal/omorpc/omorpctest"
	"github.com/DevNewbie1826/omo-webchat/internal/privhelper"
	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
	"github.com/DevNewbie1826/omo-webchat/internal/session"
	"github.com/DevNewbie1826/omo-webchat/internal/wsbridge"
)

type takeoverSupervisor struct {
	*privhelper.Fake
	afterCopy func(privproto.CopyFileAsArgs) error
}

type takeoverSessionFixture struct {
	chatID string
	source string
	owner  string
}

func (s *takeoverSupervisor) CopyFileAs(ctx context.Context, args privproto.CopyFileAsArgs) error {
	if err := s.Fake.CopyFileAs(ctx, args); err != nil {
		return err
	}
	content, err := os.ReadFile(args.Src)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(args.Dst), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(args.Dst, content, 0o600); err != nil {
		return err
	}
	if s.afterCopy != nil {
		return s.afterCopy(args)
	}
	return nil
}

func (s *takeoverSupervisor) RemoveAs(ctx context.Context, args privproto.RemoveAsArgs) error {
	if err := s.Fake.RemoveAs(ctx, args); err != nil {
		return err
	}
	return os.Remove(args.Path)
}

func configureTakeover(t *testing.T, fixture authzFixture, legacyDir string) *takeoverSupervisor {
	t.Helper()
	fixture.server.cfg = &config.Config{Root: fixture.cursors.StateDir(), MultiUser: true, LegacyAgentDir: legacyDir}
	home := filepath.Join(t.TempDir(), "owner-home")
	uidRange, err := identity.NewUIDRange(20000, 59999)
	if err != nil {
		t.Fatal(err)
	}
	account, err := fixture.identities.ReserveAccount(identity.AccountAllocation{
		UserID: "owner", Username: "omo-u-abcdefghij", Home: home,
	}, uidRange)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.identities.MarkAccountProvisioned(account); err != nil {
		t.Fatal(err)
	}
	supervisor := &takeoverSupervisor{Fake: privhelper.NewFake()}
	fixture.server.supervisor = supervisor
	return supervisor
}

func sessionForTakeover(t *testing.T, fixture authzFixture, setup takeoverSessionFixture) []byte {
	t.Helper()
	chat, err := fixture.cursors.GetChat(setup.chatID)
	if err != nil {
		t.Fatal(err)
	}
	header, err := json.Marshal(map[string]any{
		"type": "session", "id": "durable-" + setup.chatID, "version": 3,
		"timestamp": "2026-09-02T00:00:00Z", "cwd": chat.CWD,
	})
	if err != nil {
		t.Fatal(err)
	}
	content := append(header, '\n')
	if err := os.MkdirAll(filepath.Dir(setup.source), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(setup.source, content, 0o600); err != nil {
		t.Fatal(err)
	}
	chat.SessionFile = setup.source
	chat.DurableSessionID = "durable-" + setup.chatID
	chat.SessionProvenance = ""
	chat.EngineOwner = setup.owner
	if err := fixture.cursors.UpdateChat(chat); err != nil {
		t.Fatal(err)
	}
	return content
}

func takeoverRequest(f authzFixture, userID, chatID string) *httptest.ResponseRecorder {
	return serveAs(f.server.Handler(), f.tokens[userID], httptest.NewRequest(
		http.MethodPost, "/api/workspaces/ws-matrix/chats/"+chatID+"/takeover", nil,
	))
}

func TestChatTakeoverMovesCursorAndKeepsOriginal(t *testing.T) {
	// Given
	fixture := newAuthzFixture(t)
	supervisor := configureTakeover(t, fixture, "")
	source := filepath.Join(fixture.cursors.StateDir(), "source.jsonl")
	content := sessionForTakeover(t, fixture, takeoverSessionFixture{chatID: "chat-editor", source: source, owner: "editor"})

	// When
	response := takeoverRequest(fixture, "owner", "chat-editor")

	// Then
	if response.Code != http.StatusOK {
		t.Fatalf("takeover = %d %s, want 200", response.Code, response.Body.String())
	}
	chat, err := fixture.cursors.GetChat("chat-editor")
	if err != nil {
		t.Fatal(err)
	}
	if chat.EngineOwner != "owner" || chat.SessionFile == source || chat.DurableSessionID != "durable-chat-editor" ||
		chat.SessionProvenance != cursorstore.SessionProvenanceAdopted ||
		!cursorstore.IsOwnedSession(chat, filepath.Join(homeForTakeover(t, fixture), ".omo", "agent", "sessions")) {
		t.Fatalf("taken over cursor = %+v, want owner's adopted session", chat)
	}
	if original, err := os.ReadFile(source); err != nil || string(original) != string(content) {
		t.Fatalf("original file = %q (err %v), want intact source", original, err)
	}
	if copied, err := os.ReadFile(chat.SessionFile); err != nil || string(copied) != string(content) {
		t.Fatalf("owner copy = %q (err %v), want source content", copied, err)
	}
	calls := supervisor.Calls()
	if len(calls) != 1 || calls[0].Op != privproto.OpCopyFileAs {
		t.Fatalf("supervisor calls = %+v, want one copy-file-as", calls)
	}
	var copied privproto.CopyFileAsArgs
	if err := json.Unmarshal(calls[0].Args, &copied); err != nil || copied.Src != source || copied.Username != "omo-u-abcdefghij" {
		t.Fatalf("copy args = %+v (err %v)", copied, err)
	}
}

func TestChatTakeoverNextPromptUsesNewOwnerEngine(t *testing.T) {
	// Given
	fixture := newAuthzFixture(t)
	legacyDir := t.TempDir()
	configureTakeover(t, fixture, legacyDir)
	source := writeAdoptableDiskSession(t, legacyDir, fixture.cursors.StateDir(), "durable-chat-editor", "Before takeover")
	sessionForTakeover(t, fixture, takeoverSessionFixture{chatID: "chat-editor", source: source, owner: "editor"})
	response := takeoverRequest(fixture, "owner", "chat-editor")
	if response.Code != http.StatusOK {
		t.Fatalf("takeover = %d %s, want 200", response.Code, response.Body.String())
	}
	chat, err := fixture.cursors.GetChat("chat-editor")
	if err != nil {
		t.Fatal(err)
	}

	engineRoot, err := os.MkdirTemp("", "tko-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(engineRoot); err != nil {
			t.Error(err)
		}
	})
	oldEngine := omorpctest.NewAt(filepath.Join(engineRoot, "old"), filepath.Join(engineRoot, "old.sock"))
	newEngine := omorpctest.NewAt(filepath.Join(engineRoot, "new"), filepath.Join(engineRoot, "new.sock"))
	if err := newEngine.LoadSessionFile(chat.SessionFile); err != nil {
		t.Fatal(err)
	}
	for _, daemon := range []*omorpctest.Daemon{oldEngine, newEngine} {
		if err := daemon.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(daemon.Stop)
	}
	newEngine.SetDefaultPromptScript(
		map[string]any{"type": omorpctest.EventAgentStart},
		map[string]any{"type": omorpctest.EventMessage, "message": map[string]any{"role": "assistant", "content": "new owner engine"}},
		map[string]any{"type": omorpctest.EventAgentSettled, "reason": "end_turn"},
	)
	oldClient, err := omorpc.Dial(t.Context(), oldEngine.SocketPath())
	if err != nil {
		t.Fatal(err)
	}
	newClient, err := omorpc.Dial(t.Context(), newEngine.SocketPath())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = oldClient.Close()
		_ = newClient.Close()
	})
	fixture.server.manager = session.NewManager(session.Config{
		Client: oldClient, Store: (*wsbridge.CursorStore)(fixture.cursors),
		EngineFor: func(_ context.Context, chatID string) (session.Engine, error) {
			current, err := fixture.cursors.GetChat(chatID)
			if err != nil {
				return session.Engine{}, err
			}
			if current.EngineOwner == "owner" {
				return session.Engine{Client: newClient}, nil
			}
			return session.Engine{Client: oldClient}, nil
		},
	})
	t.Cleanup(func() {
		if err := fixture.server.manager.CloseAll(context.Background()); err != nil {
			t.Error(err)
		}
	})

	// When
	opened, _, detach, err := fixture.server.manager.Acquire(t.Context(), adoptionChatRef{chat: chat}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer detach()
	if err := opened.SendPrompt(t.Context(), "after takeover", nil); err != nil {
		t.Fatal(err)
	}
	if !newEngine.AwaitRequestCount(omorpc.CmdPrompt, 1, userEngineTimeout) {
		t.Fatal("new owner's engine did not receive the next prompt")
	}

	// Then
	if got := newEngine.RequestCount(omorpc.CmdPrompt); got != 1 {
		t.Fatalf("new engine prompt count = %d, want 1", got)
	}
	if got := oldEngine.RequestCount(omorpc.CmdPrompt); got != 0 {
		t.Fatalf("old engine prompt count = %d, want 0", got)
	}
}

func homeForTakeover(t *testing.T, fixture authzFixture) string {
	t.Helper()
	account, ok := fixture.identities.Account("owner")
	if !ok {
		t.Fatal("owner account missing")
	}
	return account.Home
}
