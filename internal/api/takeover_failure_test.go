package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

func TestChatTakeoverRejectsEditor(t *testing.T) {
	fixture := newAuthzFixture(t)
	configureTakeover(t, fixture, "")
	response := takeoverRequest(fixture, "editor", "chat-owned")
	if response.Code != http.StatusForbidden {
		t.Fatalf("editor takeover = %d %s, want 403", response.Code, response.Body.String())
	}
	assertDenialBody(t, "editor takeover", response)
}

func TestChatTakeoverCopyFailureLeavesCursorUnchanged(t *testing.T) {
	fixture := newAuthzFixture(t)
	supervisor := configureTakeover(t, fixture, "")
	supervisor.Fail(privproto.OpCopyFileAs, errors.New("copy refused"))
	source := filepath.Join(fixture.cursors.StateDir(), "source.jsonl")
	sessionForTakeover(t, fixture, takeoverSessionFixture{chatID: "chat-editor", source: source, owner: "editor"})
	before, err := fixture.cursors.GetChat("chat-editor")
	if err != nil {
		t.Fatal(err)
	}

	response := takeoverRequest(fixture, "owner", "chat-editor")
	after, err := fixture.cursors.GetChat("chat-editor")
	if err != nil {
		t.Fatal(err)
	}
	if response.Code != http.StatusInternalServerError || after != before {
		t.Fatalf("copy failure response/cursor = %d %+v, want 500 and unchanged %+v", response.Code, after, before)
	}
}

func TestChatTakeoverCopiesLegacyAgentSession(t *testing.T) {
	fixture := newAuthzFixture(t)
	legacy := filepath.Join(t.TempDir(), "legacy-agent")
	supervisor := configureTakeover(t, fixture, legacy)
	source := filepath.Join(legacy, "sessions", "old.jsonl")
	sessionForTakeover(t, fixture, takeoverSessionFixture{chatID: "chat-editor", source: source, owner: "local"})

	response := takeoverRequest(fixture, "owner", "chat-editor")
	if response.Code != http.StatusOK {
		t.Fatalf("legacy takeover = %d %s, want 200", response.Code, response.Body.String())
	}
	chat, err := fixture.cursors.GetChat("chat-editor")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.cursors.GetChatForOpen(chat.ID); err != nil {
		t.Fatalf("taken-over legacy chat is not runnable: %v", err)
	}
	var copyArgs privproto.CopyFileAsArgs
	for _, call := range supervisor.Calls() {
		if call.Op == privproto.OpCopyFileAs {
			if err := json.Unmarshal(call.Args, &copyArgs); err != nil {
				t.Fatal(err)
			}
		}
	}
	if copyArgs.Src != source {
		t.Fatalf("legacy copy source = %q, want %q", copyArgs.Src, source)
	}
}

func TestChatTakeoverRejectsUntrustedSessionPathWithoutCopy(t *testing.T) {
	fixture := newAuthzFixture(t)
	supervisor := configureTakeover(t, fixture, "")
	source := filepath.Join(t.TempDir(), "outside.jsonl")
	sessionForTakeover(t, fixture, takeoverSessionFixture{chatID: "chat-editor", source: source, owner: "editor"})

	response := takeoverRequest(fixture, "owner", "chat-editor")
	var body map[string]string
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if response.Code != http.StatusConflict || body["code"] != "takeover_source_unavailable" || len(supervisor.Calls()) != 0 {
		t.Fatalf("outside source response = %d %s, helper calls %+v", response.Code, response.Body.String(), supervisor.Calls())
	}
}

func TestChatTakeoverRejectsSymlinkedSourceOutsideAllowedRootWithoutCopy(t *testing.T) {
	fixture := newAuthzFixture(t)
	supervisor := configureTakeover(t, fixture, "")
	outside := filepath.Join(t.TempDir(), "outside.jsonl")
	source := filepath.Join(fixture.cursors.StateDir(), "sessions", "outside.jsonl")
	if err := os.MkdirAll(filepath.Dir(source), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outside, []byte("outside session"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, source); err != nil {
		t.Fatal(err)
	}
	sessionForTakeover(t, fixture, takeoverSessionFixture{chatID: "chat-editor", source: source, owner: "editor"})

	response := takeoverRequest(fixture, "owner", "chat-editor")
	if response.Code != http.StatusConflict {
		t.Fatalf("symlink source response = %d %s, want 409", response.Code, response.Body.String())
	}
	var body map[string]string
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["code"] != "takeover_source_unavailable" || len(supervisor.Calls()) != 0 {
		t.Fatalf("symlink source response = %d %s, helper calls %+v", response.Code, response.Body.String(), supervisor.Calls())
	}
}

func TestChatTakeoverCursorConflictRemovesCopy(t *testing.T) {
	fixture := newAuthzFixture(t)
	supervisor := configureTakeover(t, fixture, "")
	source := filepath.Join(fixture.cursors.StateDir(), "source.jsonl")
	sessionForTakeover(t, fixture, takeoverSessionFixture{chatID: "chat-editor", source: source, owner: "editor"})
	supervisor.afterCopy = func(privproto.CopyFileAsArgs) error {
		chat, err := fixture.cursors.GetChat("chat-editor")
		if err != nil {
			return err
		}
		chat.Name = "concurrent update"
		return fixture.cursors.UpdateChat(chat)
	}

	response := takeoverRequest(fixture, "owner", "chat-editor")
	chat, err := fixture.cursors.GetChat("chat-editor")
	if err != nil {
		t.Fatal(err)
	}
	if response.Code != http.StatusConflict || chat.EngineOwner != "editor" || chat.Name != "concurrent update" {
		t.Fatalf("conflicted takeover = %d %+v, want untouched owner and concurrent update", response.Code, chat)
	}
	var removeArgs privproto.RemoveAsArgs
	for _, call := range supervisor.Calls() {
		if call.Op == privproto.OpRemoveAs {
			if err := json.Unmarshal(call.Args, &removeArgs); err != nil {
				t.Fatal(err)
			}
		}
	}
	if removeArgs.Path == "" {
		t.Fatalf("supervisor calls = %+v, want copy cleanup", supervisor.Calls())
	}
	if _, err := os.Stat(removeArgs.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("conflict copy still exists: stat %q = %v", removeArgs.Path, err)
	}
}

func TestChatTakeoverRequiresMultiUserMode(t *testing.T) {
	fixture := newAuthzFixture(t)
	response := takeoverRequest(fixture, "owner", "chat-owned")
	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), `"code":"requires_multi_user"`) {
		t.Fatalf("password-mode takeover = %d %s, want requires_multi_user", response.Code, response.Body.String())
	}
}
