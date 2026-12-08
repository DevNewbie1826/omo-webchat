package api

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/identity"
)

func newProjectFSFixture(t *testing.T) (authzFixture, string, string) {
	t.Helper()
	fixture := newAuthzFixture(t)
	root := fixture.server.cfg.Root
	projectPath := filepath.Join(root, "project")
	privatePath := filepath.Join(root, "private")
	outsidePath := filepath.Join(root, "outside")
	for _, dir := range []string{projectPath, privatePath, outsidePath} {
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(projectPath, "note.txt"), []byte("project file"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outsidePath, "secret.txt"), []byte("outside secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	for id, path := range map[string]string{"ws-matrix": projectPath, "ws-other": privatePath} {
		workspace, err := fixture.cursors.GetWorkspace(id)
		if err != nil {
			t.Fatal(err)
		}
		workspace.Path = path
		if err := fixture.cursors.SaveWorkspace(workspace); err != nil {
			t.Fatal(err)
		}
	}
	return fixture, projectPath, outsidePath
}

func projectFSRequest(t *testing.T, fixture authzFixture, userID, method, endpoint string, body string) *httptest.ResponseRecorder {
	t.Helper()
	var request *http.Request
	if body == "" {
		request = httptest.NewRequest(method, endpoint, nil)
	} else {
		request = httptest.NewRequest(method, endpoint, strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
	}
	return serveAs(fixture.server.Handler(), fixture.tokens[userID], request)
}

func TestProjectScopedFS_ReadRequiresProjectFilePermission(t *testing.T) {
	fixture, projectPath, _ := newProjectFSFixture(t)
	endpoint := "/api/workspaces/ws-matrix/fs/read?path=" + url.QueryEscape(filepath.Join(projectPath, "note.txt"))

	for _, test := range []struct {
		userID string
		status int
	}{
		{userID: "admin", status: http.StatusOK},
		{userID: "owner", status: http.StatusOK},
		{userID: "editor", status: http.StatusOK},
		{userID: "follower", status: http.StatusForbidden},
		{userID: "outsider", status: http.StatusNotFound},
	} {
		rec := projectFSRequest(t, fixture, test.userID, http.MethodGet, endpoint, "")
		if rec.Code != test.status {
			t.Errorf("read as %s: status %d, want %d (%s)", test.userID, rec.Code, test.status, rec.Body.String())
		}
		assertDenialBody(t, "read as "+test.userID, rec)
	}

	if err := fixture.identities.PutProjectSettings(identity.ProjectSettings{
		ProjectID: "ws-matrix", FollowersCanReadFiles: true,
	}); err != nil {
		t.Fatal(err)
	}
	rec := projectFSRequest(t, fixture, "follower", http.MethodGet, endpoint, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("follower read after project setting enabled: status %d, want %d (%s)", rec.Code, http.StatusOK, rec.Body.String())
	}
	var response struct {
		Content string `json:"content"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&response); err != nil {
		t.Fatal(err)
	}
	if response.Content != "project file" {
		t.Fatalf("file content = %q, want project file", response.Content)
	}
}
func TestProjectScopedFS_RejectsTraversalAndOutsideAbsolutePaths(t *testing.T) {
	fixture, projectPath, outsidePath := newProjectFSFixture(t)
	for _, test := range []struct {
		name string
		path string
	}{
		{name: "parent traversal", path: "../../outside/secret.txt"},
		{name: "encoded separators", path: "..%2F..%2Foutside%2Fsecret.txt"},
		{name: "absolute outside project", path: filepath.Join(outsidePath, "secret.txt")},
	} {
		t.Run(test.name, func(t *testing.T) {
			endpoint := "/api/workspaces/ws-matrix/fs/read?path=" + test.path
			if test.name != "encoded separators" {
				endpoint = "/api/workspaces/ws-matrix/fs/read?path=" + url.QueryEscape(test.path)
			}
			rec := projectFSRequest(t, fixture, "editor", http.MethodGet, endpoint, "")
			if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "outside") {
				t.Fatalf("read %q: status %d body %q, want 400 outside", test.path, rec.Code, rec.Body.String())
			}
		})
	}
	if _, err := os.Stat(filepath.Join(projectPath, "note.txt")); err != nil {
		t.Fatal(err)
	}
}

func TestProjectScopedFS_SymlinkEscapeIsRejectedByTheRoute(t *testing.T) {
	fixture, projectPath, outsidePath := newProjectFSFixture(t)
	if err := os.Symlink(outsidePath, filepath.Join(projectPath, "escape")); err != nil {
		t.Fatal(err)
	}
	endpoint := "/api/workspaces/ws-matrix/fs/read?path=" +
		url.QueryEscape(filepath.Join(projectPath, "escape", "secret.txt"))
	rec := projectFSRequest(t, fixture, "editor", http.MethodGet, endpoint, "")
	if rec.Code != http.StatusBadRequest || strings.Contains(rec.Body.String(), "outside secret") {
		t.Fatalf("symlink read: status %d body %q, want 400 without file contents", rec.Code, rec.Body.String())
	}
}

func TestProjectScopedFS_RootRejectsSymlinkAddedAfterPathResolution(t *testing.T) {
	_, projectPath, outsidePath := newProjectFSFixture(t)
	slot := filepath.Join(projectPath, "slot")
	if err := os.Mkdir(slot, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(slot, "secret.txt"), []byte("project secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	target, err := openScopedFS(projectPath, filepath.Join(slot, "secret.txt"))
	if err != nil {
		t.Fatal(err)
	}
	defer target.root.Close()
	if err := os.Rename(slot, filepath.Join(projectPath, "slot-original")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsidePath, slot); err != nil {
		t.Fatal(err)
	}
	data, err := target.root.ReadFile(target.relative)
	if err == nil || strings.Contains(string(data), "outside secret") {
		t.Fatalf("read after symlink swap returned %q, error %v", data, err)
	}
}

func TestProjectScopedFS_UploadCannotFollowOutsideSymlink(t *testing.T) {
	fixture, projectPath, outsidePath := newProjectFSFixture(t)
	target := filepath.Join(outsidePath, "secret.txt")
	if err := os.Symlink(target, filepath.Join(projectPath, "secret.txt")); err != nil {
		t.Fatal(err)
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	file, err := writer.CreateFormFile("files", "secret.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write([]byte("overwritten")); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/workspaces/ws-matrix/chats/chat-editor/upload", &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	rec := serveAs(fixture.server.Handler(), fixture.tokens["editor"], request)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("upload through symlink: status %d body %s, want 500", rec.Code, rec.Body.String())
	}
	data, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "outside secret" {
		t.Fatalf("outside file after upload = %q, want unchanged", data)
	}
}

func TestProjectScopedFS_CaseAndUnicodePrefixVariantsCannotEscape(t *testing.T) {
	fixture, projectPath, _ := newProjectFSFixture(t)
	parent := filepath.Dir(projectPath)
	outside := filepath.Join(parent, "CaféProject-secret")
	if err := os.Mkdir(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("outside secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	nfd := strings.ReplaceAll(outside, "é", "e\u0301")
	paths := []string{strings.ToUpper(outside), nfd}
	for _, path := range paths {
		endpoint := "/api/workspaces/ws-matrix/fs/read?path=" + url.QueryEscape(filepath.Join(path, "secret.txt"))
		rec := projectFSRequest(t, fixture, "editor", http.MethodGet, endpoint, "")
		if rec.Code == http.StatusOK || strings.Contains(rec.Body.String(), "outside secret") {
			t.Fatalf("read case/Unicode alias %q: status %d body %q", path, rec.Code, rec.Body.String())
		}
	}
}

func TestProjectScopedFS_AllDeclaredRoutesServeProjectFiles(t *testing.T) {
	fixture, projectPath, _ := newProjectFSFixture(t)
	filePath := filepath.Join(projectPath, "note.txt")
	encodedFile := url.QueryEscape(filePath)
	encodedDir := url.QueryEscape(projectPath)
	mkdirBody, err := json.Marshal(map[string]string{"path": projectPath, "name": "created"})
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		method   string
		endpoint string
		body     string
		status   int
	}{
		{method: http.MethodGet, endpoint: "/api/workspaces/ws-matrix/fs/browse?path=" + encodedDir, status: http.StatusOK},
		{method: http.MethodGet, endpoint: "/api/workspaces/ws-matrix/fs/list?path=" + encodedDir, status: http.StatusOK},
		{method: http.MethodGet, endpoint: "/api/workspaces/ws-matrix/fs/download?path=" + encodedFile, status: http.StatusOK},
		{method: http.MethodGet, endpoint: "/api/workspaces/ws-matrix/fs/read?path=" + encodedFile, status: http.StatusOK},
		{method: http.MethodGet, endpoint: "/api/workspaces/ws-matrix/fs/search?path=" + encodedDir + "&q=note", status: http.StatusOK},
		{method: http.MethodPost, endpoint: "/api/workspaces/ws-matrix/fs/write?path=" + encodedFile, body: `{"content":"saved"}`, status: http.StatusNoContent},
		{method: http.MethodPost, endpoint: "/api/workspaces/ws-matrix/fs/mkdir", body: string(mkdirBody), status: http.StatusCreated},
	} {
		rec := projectFSRequest(t, fixture, "editor", test.method, test.endpoint, test.body)
		if rec.Code != test.status {
			t.Errorf("%s %s: status %d body %s, want %d", test.method, test.endpoint, rec.Code, rec.Body.String(), test.status)
		}
	}
}
