package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/identity"
)

func TestListWorkspacesExposesEngineOwnerAndEffectiveParticipants(t *testing.T) {
	type projectedChat struct {
		ID              string `json:"id"`
		EngineOwner     string `json:"engineOwner"`
		EngineOwnerName string `json:"engineOwnerName"`
	}

	fixture := newAuthzFixture(t)
	fixture.server.cfg.MultiUser = true

	for _, user := range []identity.User{
		{ID: "admin", DisplayName: "Admin", Admin: true},
		{ID: "owner", DisplayName: "Alice"},
		{ID: "editor", DisplayName: "Bob"},
		{ID: "follower", DisplayName: "Carol"},
		{ID: "outsider", DisplayName: "Outsider"},
		{ID: "team-owner", DisplayName: "Dana"},
		{ID: "team-only", DisplayName: "Evan"},
	} {
		if err := fixture.identities.PutUser(user); err != nil {
			t.Fatal(err)
		}
	}
	if err := fixture.identities.PutTeam(identity.Team{
		ID: "t-shared", Name: "Shared", OwnerID: "team-owner",
		Members: map[string]identity.TeamRole{"team-only": identity.TeamMember},
	}); err != nil {
		t.Fatal(err)
	}
	if err := fixture.identities.PutGrant(identity.Grant{
		ProjectID: "ws-matrix", Principal: "team:t-shared", Role: identity.RoleEditor,
	}); err != nil {
		t.Fatal(err)
	}
	chat, err := fixture.cursors.GetChat("chat-owned")
	if err != nil {
		t.Fatal(err)
	}
	chat.EngineOwner = "owner"
	if err := fixture.cursors.SaveChat(chat); err != nil {
		t.Fatal(err)
	}

	response := serveAs(fixture.server.Handler(), fixture.tokens["owner"], httptest.NewRequest(
		http.MethodGet, "/api/workspaces", nil,
	))
	if response.Code != http.StatusOK {
		t.Fatalf("list workspaces = %d %s, want 200", response.Code, response.Body.String())
	}

	var workspaces []struct {
		ID           string `json:"id"`
		Participants []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"participants"`
		Chats []projectedChat `json:"chats"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &workspaces); err != nil {
		t.Fatal(err)
	}
	if len(workspaces) != 1 || workspaces[0].ID != "ws-matrix" {
		t.Fatalf("visible workspaces = %+v, want ws-matrix only", workspaces)
	}

	var ownedChat *projectedChat
	var createdByChat *projectedChat
	for index := range workspaces[0].Chats {
		chat := &workspaces[0].Chats[index]
		switch chat.ID {
		case "chat-owned":
			ownedChat = chat
		case "chat-editor":
			createdByChat = chat
		}
	}
	if ownedChat == nil || ownedChat.EngineOwner != "owner" || ownedChat.EngineOwnerName != "Alice" {
		t.Fatalf("chat owner = %+v, want owner/Alice", ownedChat)
	}
	if createdByChat == nil || createdByChat.EngineOwner != "editor" || createdByChat.EngineOwnerName != "Bob" {
		t.Fatalf("created-by owner = %+v, want editor/Bob", createdByChat)
	}

	participants := make(map[string]string, len(workspaces[0].Participants))
	for _, participant := range workspaces[0].Participants {
		participants[participant.ID] = participant.Name
	}
	wantParticipants := map[string]string{
		"admin": "Admin", "owner": "Alice", "editor": "Bob", "follower": "Carol",
		"team-owner": "Dana", "team-only": "Evan",
	}
	if len(participants) != len(wantParticipants) {
		t.Fatalf("project participant count = %d, want %d: %v", len(participants), len(wantParticipants), participants)
	}
	for id, name := range wantParticipants {
		if participants[id] != name {
			t.Fatalf("participant %s = %q, want %q", id, participants[id], name)
		}
	}
	if _, exists := participants["outsider"]; exists {
		t.Fatal("workspace response exposed a non-member participant")
	}
}
