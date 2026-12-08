//go:build darwin || linux

package api

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/identity"
)

func TestProjectFilesystem_newFilesAndDirectoriesUseModeForRuntime(t *testing.T) {
	// This fake-supervisor test has no inherited ACL, so neutralize umask to observe the requested modes.
	previousMask := syscall.Umask(0)
	defer syscall.Umask(previousMask)
	for _, mode := range []struct {
		name      string
		multiUser bool
		file      os.FileMode
		dir       os.FileMode
	}{
		{name: "password-only", file: 0o644, dir: 0o755},
		{name: "multi-user", multiUser: true, file: 0o664, dir: 0o775},
	} {
		t.Run(mode.name, func(t *testing.T) {
			fixture := newAuthzFixture(t)
			fixture.server.cfg.MultiUser = mode.multiUser
			project, err := fixture.cursors.GetWorkspace("ws-matrix")
			if err != nil {
				t.Fatal(err)
			}
			if mode.multiUser {
				if err := fixture.identities.SetProjectProvisioning(project.ID, identity.ProjectProvisioningReady, ""); err != nil {
					t.Fatal(err)
				}
			}
			writePath := filepath.Join(project.Path, "created.txt")
			writeURL := "/api/workspaces/ws-matrix/fs/write?path=" + url.QueryEscape(writePath)
			write := projectFSRequest(t, fixture, "editor", http.MethodPost, writeURL, `{"content":"created"}`)
			if write.Code != http.StatusNoContent {
				t.Fatalf("project write = %d %s", write.Code, write.Body.String())
			}
			assertFileMode(t, writePath, mode.file)

			globalPath := filepath.Join(project.Path, "global-created.txt")
			globalURL := "/api/fs/write?path=" + url.QueryEscape(globalPath)
			globalWrite := httptest.NewRequest(http.MethodPost, globalURL, strings.NewReader(`{"content":"created"}`))
			globalResponse := serveAs(fixture.server.Handler(), fixture.tokens["admin"], globalWrite)
			if globalResponse.Code != http.StatusNoContent {
				t.Fatalf("global write = %d %s", globalResponse.Code, globalResponse.Body.String())
			}
			assertFileMode(t, globalPath, mode.file)

			mkdir := projectFSRequest(t, fixture, "editor", http.MethodPost, "/api/workspaces/ws-matrix/fs/mkdir", `{"path":"","name":"created-dir"}`)
			if mkdir.Code != http.StatusCreated {
				t.Fatalf("project mkdir = %d %s", mkdir.Code, mkdir.Body.String())
			}
			assertFileMode(t, filepath.Join(project.Path, "created-dir"), mode.dir)

			var body bytes.Buffer
			writer := multipart.NewWriter(&body)
			file, err := writer.CreateFormFile("files", "upload.txt")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := file.Write([]byte("uploaded")); err != nil {
				t.Fatal(err)
			}
			if err := writer.Close(); err != nil {
				t.Fatal(err)
			}
			request := httptest.NewRequest(http.MethodPost, "/api/workspaces/ws-matrix/chats/chat-editor/upload", &body)
			request.Header.Set("Content-Type", writer.FormDataContentType())
			response := serveAs(fixture.server.Handler(), fixture.tokens["editor"], request)
			if response.Code != http.StatusOK {
				t.Fatalf("project upload = %d %s", response.Code, response.Body.String())
			}
			assertFileMode(t, filepath.Join(project.Path, "upload.txt"), mode.file)
		})
	}
}

func assertFileMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != want {
		t.Fatalf("mode of %s = %04o, want %04o", path, got, want)
	}
}
