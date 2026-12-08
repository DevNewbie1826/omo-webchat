package api

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPickerFS_HidesInaccessibleProjectDirectoriesAndFiles(t *testing.T) {
	fixture, _, _ := newProjectFSFixture(t)
	root := fixture.server.cfg.Root
	if err := os.WriteFile(filepath.Join(root, "root-file.txt"), []byte("not a directory"), 0o644); err != nil {
		t.Fatal(err)
	}
	endpoint := "/api/fs/browse?path=" + url.QueryEscape(root)
	rec := projectFSRequest(t, fixture, "editor", http.MethodGet, endpoint, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("browse root: status %d body %s", rec.Code, rec.Body.String())
	}
	var response struct {
		Dirs []string `json:"dirs"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&response); err != nil {
		t.Fatal(err)
	}
	if strings.Join(response.Dirs, ",") != "outside,project" {
		t.Fatalf("picker directories = %v, want [outside project]", response.Dirs)
	}

	privatePath := filepath.Join(root, "private")
	rec = projectFSRequest(t, fixture, "editor", http.MethodGet,
		"/api/fs/browse?path="+url.QueryEscape(privatePath), "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("browse inaccessible project root: status %d, want 404", rec.Code)
	}
}

func TestPickerFS_RejectsMkdirInsideExistingProject(t *testing.T) {
	fixture, projectPath, _ := newProjectFSFixture(t)
	body, err := json.Marshal(map[string]string{"path": projectPath, "name": "nested"})
	if err != nil {
		t.Fatal(err)
	}
	rec := projectFSRequest(t, fixture, "editor", http.MethodPost, "/api/fs/mkdir", string(body))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("mkdir inside project: status %d body %s, want 403", rec.Code, rec.Body.String())
	}
}
