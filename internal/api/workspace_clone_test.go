package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/auth"
	"github.com/DevNewbie1826/omo-webchat/internal/config"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
)

func (f workspaceCreationFixture) createClone(userID, path, cloneURL string) *httptest.ResponseRecorder {
	body, _ := json.Marshal(createWorkspaceRequest{Name: "Cloned", Path: path, CloneURL: cloneURL})
	request := httptest.NewRequest(http.MethodPost, "/api/workspaces", strings.NewReader(string(body)))
	request.AddCookie(&http.Cookie{Name: auth.CookieName, Value: f.tokens[userID]})
	response := httptest.NewRecorder()
	f.handler.ServeHTTP(response, request)
	return response
}

func errorCode(t *testing.T, response *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode %s: %v", response.Body.String(), err)
	}
	return body.Code
}

func TestCreateWorkspaceClone_recordsPendingCloneForTheCreator(t *testing.T) {
	f := newWorkspaceCreationFixture(t, &config.Config{MultiUser: true})
	emptyDir := filepath.Join(f.root, "empty")
	if err := os.Mkdir(emptyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"fresh", emptyDir} {
		response := f.createClone("owner", path, " git@github.com:org/app.git ")
		if response.Code != http.StatusCreated {
			t.Fatalf("clone create %s = %d %s", path, response.Code, response.Body.String())
		}
		var workspace workspaceResponse
		if err := json.Unmarshal(response.Body.Bytes(), &workspace); err != nil {
			t.Fatal(err)
		}
		settings, _ := f.identities.ProjectSettings(workspace.ID)
		if settings.PendingClone != (identity.ProjectClone{URL: "git@github.com:org/app.git", UserID: "owner"}) {
			t.Fatalf("pending clone = %+v", settings.PendingClone)
		}
	}
}

func TestCreateWorkspaceClone_rejectsUnsupportedRequests(t *testing.T) {
	single := newWorkspaceCreationFixture(t, &config.Config{})
	if response := single.createClone("owner", "app", "https://example.com/r.git"); response.Code != http.StatusBadRequest || errorCode(t, response) != "requires_multi_user" {
		t.Fatalf("single-user clone = %d %s", response.Code, response.Body.String())
	}

	f := newWorkspaceCreationFixture(t, &config.Config{MultiUser: true})
	full := filepath.Join(f.root, "full")
	if err := os.Mkdir(full, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(full, "README.md"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for name, test := range map[string]struct {
		user, path, url, code string
		status                int
	}{
		"http url":         {"owner", "app", "http://example.com/r.git", "invalid_clone_url", http.StatusBadRequest},
		"credentials":      {"owner", "app", "https://tok@example.com/r.git", "invalid_clone_url", http.StatusBadRequest},
		"local admin":      {"local", "app", "https://example.com/r.git", "clone_requires_account", http.StatusBadRequest},
		"non-empty folder": {"owner", full, "https://example.com/r.git", "clone_target_not_empty", http.StatusConflict},
	} {
		t.Run(name, func(t *testing.T) {
			response := f.createClone(test.user, test.path, test.url)
			if response.Code != test.status || errorCode(t, response) != test.code {
				t.Fatalf("clone create = %d %s, want %d %s", response.Code, response.Body.String(), test.status, test.code)
			}
		})
	}
	if _, err := os.Stat(filepath.Join(f.root, "app")); !os.IsNotExist(err) {
		t.Fatalf("rejected clone created a folder: %v", err)
	}

	if err := f.server.cursors.DeleteWorkspace(f.existing.ID); err != nil {
		t.Fatal(err)
	}
	if response := f.createClone("owner", "", "https://example.com/r.git"); response.Code != http.StatusBadRequest || errorCode(t, response) != "clone_target_root" {
		t.Fatalf("clone into projects root = %d %s", response.Code, response.Body.String())
	}
}
