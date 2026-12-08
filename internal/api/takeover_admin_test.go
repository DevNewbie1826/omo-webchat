//go:build unix || darwin || linux

package api

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

func TestAdminDeleteTakesChatOverBeforeDisablingUser(t *testing.T) {
	fixture := newAuthzFixture(t)
	handler := fixture.server.Handler()
	supervisor := configureTakeover(t, fixture, "")
	source := filepath.Join(fixture.cursors.StateDir(), "editor-session.jsonl")
	sessionForTakeover(t, fixture, takeoverSessionFixture{chatID: "chat-editor", source: source, owner: "editor"})
	before, err := fixture.cursors.GetChat("chat-editor")
	if err != nil {
		t.Fatal(err)
	}
	blocked := adminRequest(handler, fixture.tokens["admin"], http.MethodDelete, "/api/admin/users/editor", `{}`)
	var conflict struct {
		Code    string   `json:"code"`
		ChatIDs []string `json:"chatIds"`
	}
	if err := json.Unmarshal(blocked.Body.Bytes(), &conflict); err != nil ||
		blocked.Code != http.StatusConflict || conflict.Code != "owns_chats" ||
		len(conflict.ChatIDs) != 1 || conflict.ChatIDs[0] != "chat-editor" {
		t.Fatalf("delete without takeover = %d %s, want owns_chats conflict", blocked.Code, blocked.Body.String())
	}
	afterBlocked, err := fixture.cursors.GetChat("chat-editor")
	if err != nil {
		t.Fatal(err)
	}
	userAfterBlocked, ok := fixture.identities.User("editor")
	if !ok || userAfterBlocked.Disabled || afterBlocked != before || len(supervisor.Calls()) != 0 {
		t.Fatalf("rejected delete changed chat/user or copied a session: user=%+v chat=%+v calls=%+v", userAfterBlocked, afterBlocked, supervisor.Calls())
	}
	response := adminRequest(handler, fixture.tokens["admin"], http.MethodDelete, "/api/admin/users/editor",
		`{"takeoverToOwners":true}`)
	if response.Code != http.StatusNoContent {
		t.Fatalf("delete with takeoverToOwners = %d %s, want 204", response.Code, response.Body.String())
	}
	chat, err := fixture.cursors.GetChat("chat-editor")
	if err != nil || chat.EngineOwner != "owner" || chat.SessionFile == source {
		t.Fatalf("chat after user deletion = %+v (err %v), want owner's copied chat", chat, err)
	}
	if _, err := os.Stat(source); err != nil {
		t.Fatalf("original editor session missing: %v", err)
	}
	foundCopy := false
	for _, call := range supervisor.Calls() {
		foundCopy = foundCopy || call.Op == privproto.OpCopyFileAs
	}
	if !foundCopy {
		t.Fatalf("supervisor calls = %+v, want a chat takeover copy", supervisor.Calls())
	}
	if user, ok := fixture.identities.User("editor"); !ok || !user.Disabled {
		t.Fatalf("deleted user's state = %+v, exists %v, want disabled", user, ok)
	}
}

func TestAdminDeleteLastAdminLeavesChatsUntouched(t *testing.T) {
	fixture := newAuthzFixture(t)
	supervisor := configureTakeover(t, fixture, "")
	if err := fixture.identities.PutGrant(identity.Grant{
		ProjectID: "ws-matrix", Principal: "user:admin", Role: identity.RoleOwner,
	}); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(fixture.cursors.StateDir(), "admin-session.jsonl")
	sessionForTakeover(t, fixture, takeoverSessionFixture{chatID: "chat-owned", source: source, owner: "admin"})
	before, err := fixture.cursors.GetChat("chat-owned")
	if err != nil {
		t.Fatal(err)
	}

	response := adminRequest(fixture.server.Handler(), fixture.tokens["admin"], http.MethodDelete,
		"/api/admin/users/admin", `{"takeoverToOwners":true}`)

	var body struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil ||
		response.Code != http.StatusConflict || body.Code != "last_admin" {
		t.Fatalf("delete last admin = %d %s, want last_admin conflict", response.Code, response.Body.String())
	}
	after, err := fixture.cursors.GetChat("chat-owned")
	if err != nil {
		t.Fatal(err)
	}
	if after != before || len(supervisor.Calls()) != 0 {
		t.Fatalf("chat after rejected deletion = %+v, supervisor calls %+v; want unchanged chat and no copy", after, supervisor.Calls())
	}
}
