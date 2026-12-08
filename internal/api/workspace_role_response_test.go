package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/identity"
)

func TestWorkspaceResponsesExposeViewerCapabilities(t *testing.T) {
	fixture := newAuthzFixture(t)
	if err := fixture.identities.PutProjectSettings(identity.ProjectSettings{
		ProjectID: "ws-matrix", FollowersCanReadFiles: true,
	}); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name      string
		userID    string
		role      string
		canDelete map[string]bool
	}{
		{
			name: "owner", userID: "owner", role: "owner",
			canDelete: map[string]bool{"chat-owned": true, "chat-editor": true},
		},
		{
			name: "editor", userID: "editor", role: "editor",
			canDelete: map[string]bool{"chat-owned": false, "chat-editor": true},
		},
		{
			name: "follower", userID: "follower", role: "follower",
			canDelete: map[string]bool{"chat-owned": false, "chat-editor": false},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			workspacesResponse := serveAs(fixture.server.Handler(), fixture.tokens[test.userID],
				httptest.NewRequest(http.MethodGet, "/api/workspaces", nil))
			if workspacesResponse.Code != http.StatusOK {
				t.Fatalf("GET /api/workspaces = %d %s", workspacesResponse.Code, workspacesResponse.Body.String())
			}
			var workspaces []workspaceResponse
			if err := json.NewDecoder(workspacesResponse.Body).Decode(&workspaces); err != nil {
				t.Fatal(err)
			}
			var project *workspaceResponse
			for i := range workspaces {
				if workspaces[i].ID == "ws-matrix" {
					project = &workspaces[i]
					break
				}
			}
			if project == nil {
				t.Fatal("visible project ws-matrix is missing")
			}
			if project.Role != test.role {
				t.Errorf("project role = %q, want %q", project.Role, test.role)
			}
			if !project.FollowersCanReadFiles {
				t.Error("followersCanReadFiles = false, want true")
			}
			if len(project.Chats) != len(test.canDelete) {
				t.Fatalf("project chat count = %d, want %d", len(project.Chats), len(test.canDelete))
			}
			for _, chat := range project.Chats {
				want, ok := test.canDelete[chat.ID]
				if !ok {
					t.Errorf("unexpected chat %s", chat.ID)
					continue
				}
				if chat.CanDelete != want {
					t.Errorf("chat %s canDelete = %t, want %t", chat.ID, chat.CanDelete, want)
				}
			}

		})
	}
}
