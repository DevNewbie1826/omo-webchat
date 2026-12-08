package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/auth"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
)

// projectFSDo issues a request through the real handler as a minted session.
// It avoids testing.T so the race workers can call it from goroutines.
func projectFSDo(handler http.Handler, token, method, target, body string) *httptest.ResponseRecorder {
	var payload io.Reader
	if body != "" {
		payload = strings.NewReader(body)
	}
	request := httptest.NewRequest(method, target, payload)
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	request.AddCookie(&http.Cookie{Name: auth.CookieName, Value: token})
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, request)
	return rec
}

func projectFSUpload(handler http.Handler, token, target string, body []byte, contentType string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, target, bytes.NewReader(body))
	request.Header.Set("Content-Type", contentType)
	request.AddCookie(&http.Cookie{Name: auth.CookieName, Value: token})
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, request)
	return rec
}

func multipartUploadBody(t *testing.T, name, content string) ([]byte, string) {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	file, err := writer.CreateFormFile("files", name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write([]byte(content)); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return body.Bytes(), writer.FormDataContentType()
}

// TestProjectScopedFS_TOCTOUDirectorySwapCannotEscape drives the real project
// routes while a real directory inside the project is swapped for a symlink to
// an outside directory. It must never read or write outside the project, even
// when the swap lands between path validation and the filesystem operation.
func TestProjectScopedFS_TOCTOUDirectorySwapCannotEscape(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows refuses to rename a directory while a handle inside it is open, so the swap race cannot be staged")
	}
	fixture, projectPath, outsidePath := newProjectFSFixture(t)
	handler := fixture.server.Handler()
	token := fixture.tokens["editor"]

	const (
		projectSecret = "project secret"
		outsideSecret = "outside secret"
	)
	slot := filepath.Join(projectPath, "slot")
	parked := filepath.Join(projectPath, "slot-parked")
	if err := os.Mkdir(slot, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(slot, "secret.txt"), []byte(projectSecret), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outsidePath, "outside-only.txt"), []byte("outside only"), 0o644); err != nil {
		t.Fatal(err)
	}

	readURL := "/api/workspaces/ws-matrix/fs/read?path=" + url.QueryEscape(filepath.Join(slot, "secret.txt"))
	downloadURL := "/api/workspaces/ws-matrix/fs/download?path=" + url.QueryEscape(filepath.Join(slot, "secret.txt"))
	browseURL := "/api/workspaces/ws-matrix/fs/browse?path=" + url.QueryEscape(slot)
	listURL := "/api/workspaces/ws-matrix/fs/list?path=" + url.QueryEscape(slot)
	writeURL := "/api/workspaces/ws-matrix/fs/write?path=" + url.QueryEscape(filepath.Join(slot, "escape-write.txt"))
	mkdirURL := "/api/workspaces/ws-matrix/fs/mkdir"
	mkdirBody, err := json.Marshal(map[string]string{"path": slot, "name": "escape-dir"})
	if err != nil {
		t.Fatal(err)
	}
	uploadURL := "/api/workspaces/ws-matrix/chats/chat-editor/upload"

	const (
		workers    = 6
		iterations = 500
		raceBudget = 8 * time.Second
	)
	// One upload name per worker: concurrent uploads of the same name trip a
	// separate stdlib openat race that has nothing to do with path confinement.
	uploadBodies := make([][]byte, workers)
	uploadTypes := make([]string, workers)
	for i := range uploadBodies {
		uploadBodies[i], uploadTypes[i] = multipartUploadBody(t, fmt.Sprintf("escape-upload-%d.txt", i), "race upload")
	}

	var stopOnce sync.Once
	stop := make(chan struct{})
	shutdown := func() { stopOnce.Do(func() { close(stop) }) }
	timer := time.AfterFunc(raceBudget, shutdown)
	defer timer.Stop()

	var (
		swaps       atomic.Int64
		requests    atomic.Int64
		insideReads atomic.Int64
		leaks       atomic.Int64
		swapFailure atomic.Value
	)
	var (
		mu       sync.Mutex
		failures []string
	)
	record := func(format string, args ...any) {
		mu.Lock()
		defer mu.Unlock()
		if len(failures) < 25 {
			failures = append(failures, fmt.Sprintf(format, args...))
		}
	}

	swapperDone := make(chan struct{})
	go func() {
		defer close(swapperDone)
		for {
			select {
			case <-stop:
				return
			default:
			}
			// State A: slot is a real directory inside the project.
			// State B: slot is a symlink to the outside directory.
			if err := os.Rename(slot, parked); err != nil {
				swapFailure.Store(err.Error())
				return
			}
			if err := os.Symlink(outsidePath, slot); err != nil {
				_ = os.Rename(parked, slot)
				swapFailure.Store(err.Error())
				return
			}
			if err := os.Remove(slot); err != nil {
				swapFailure.Store(err.Error())
				return
			}
			if err := os.Rename(parked, slot); err != nil {
				swapFailure.Store(err.Error())
				return
			}
			swaps.Add(1)
		}
	}()

	var wg sync.WaitGroup
	worker := func(id int) {
		defer wg.Done()
		for i := 0; i < iterations; i++ {
			select {
			case <-stop:
				return
			default:
			}

			rec := projectFSDo(handler, token, http.MethodGet, readURL, "")
			requests.Add(1)
			body := rec.Body.String()
			if strings.Contains(body, outsideSecret) {
				leaks.Add(1)
				record("read returned outside content: status %d body %q", rec.Code, body)
			} else if rec.Code == http.StatusOK && strings.Contains(body, projectSecret) {
				insideReads.Add(1)
			}

			rec = projectFSDo(handler, token, http.MethodGet, downloadURL, "")
			requests.Add(1)
			if strings.Contains(rec.Body.String(), outsideSecret) {
				leaks.Add(1)
				record("download returned outside content: status %d body %q", rec.Code, rec.Body.String())
			}

			rec = projectFSDo(handler, token, http.MethodGet, browseURL, "")
			requests.Add(1)
			if strings.Contains(rec.Body.String(), "outside-only") {
				leaks.Add(1)
				record("browse listed an outside-only entry: status %d body %q", rec.Code, rec.Body.String())
			}

			rec = projectFSDo(handler, token, http.MethodGet, listURL, "")
			requests.Add(1)
			if strings.Contains(rec.Body.String(), "outside-only") {
				leaks.Add(1)
				record("list returned an outside-only entry: status %d body %q", rec.Code, rec.Body.String())
			}

			projectFSDo(handler, token, http.MethodPost, writeURL, `{"content":"race write"}`)
			requests.Add(1)

			projectFSDo(handler, token, http.MethodPost, mkdirURL, string(mkdirBody))
			requests.Add(1)

			rec = projectFSUpload(handler, token, uploadURL, uploadBodies[id], uploadTypes[id])
			requests.Add(1)
			if rec.Code != http.StatusOK {
				record("upload during the race: status %d body %q", rec.Code, rec.Body.String())
			}
		}
	}
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go worker(i)
	}
	wg.Wait()
	shutdown()
	<-swapperDone

	// Leave slot as the real directory again so the fixture is inspectable.
	switch info, statErr := os.Lstat(slot); {
	case statErr == nil && info.Mode()&os.ModeSymlink != 0:
		if err := os.Remove(slot); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(parked, slot); err != nil {
			t.Fatal(err)
		}
	case errors.Is(statErr, os.ErrNotExist):
		if err := os.Rename(parked, slot); err != nil {
			t.Fatal(err)
		}
	}

	if value := swapFailure.Load(); value != nil {
		t.Fatalf("directory swap loop stopped early: %v", value)
	}
	mu.Lock()
	recorded := slices.Clone(failures)
	mu.Unlock()
	for _, failure := range recorded {
		t.Error(failure)
	}
	if got := leaks.Load(); got != 0 {
		t.Errorf("outside content leaked %d times through the project routes", got)
	}
	if insideReads.Load() == 0 {
		t.Fatal("race performed no successful inside read; it cannot prove the handler is confined")
	}

	entries, err := os.ReadDir(outsidePath)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	slices.Sort(names)
	if want := []string{"outside-only.txt", "secret.txt"}; !slices.Equal(names, want) {
		t.Errorf("outside directory after the race = %v, want %v", names, want)
	}
	data, err := os.ReadFile(filepath.Join(outsidePath, "secret.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != outsideSecret {
		t.Errorf("outside secret after the race = %q, want %q", data, outsideSecret)
	}
	for _, name := range []string{"escape-write.txt", "escape-dir"} {
		if _, err := os.Lstat(filepath.Join(outsidePath, name)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("outside path %s exists after the race (err %v)", name, err)
		}
	}
	t.Logf("dir swaps=%d requests=%d successful inside reads=%d leaks=%d",
		swaps.Load(), requests.Load(), insideReads.Load(), leaks.Load())
}

// TestProjectScopedFS_FollowerCannotMutateWhenFileReadsAreEnabled pins that the
// followersCanReadFiles toggle grants reads only: write, mkdir, upload and the
// project-scoped delete stay editor-only with the toggle on.
func TestProjectScopedFS_FollowerCannotMutateWhenFileReadsAreEnabled(t *testing.T) {
	fixture, projectPath, _ := newProjectFSFixture(t)
	if err := fixture.identities.PutProjectSettings(identity.ProjectSettings{
		ProjectID: "ws-matrix", FollowersCanReadFiles: true,
	}); err != nil {
		t.Fatal(err)
	}
	notePath := filepath.Join(projectPath, "note.txt")
	readEndpoint := "/api/workspaces/ws-matrix/fs/read?path=" + url.QueryEscape(notePath)
	rec := projectFSRequest(t, fixture, "follower", http.MethodGet, readEndpoint, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("follower read with the toggle on: status %d body %s, want 200", rec.Code, rec.Body.String())
	}

	mkdirBody, err := json.Marshal(map[string]string{"path": projectPath, "name": "follower-dir"})
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name     string
		method   string
		endpoint string
		body     string
	}{
		{
			name:     "write existing file",
			method:   http.MethodPost,
			endpoint: "/api/workspaces/ws-matrix/fs/write?path=" + url.QueryEscape(notePath),
			body:     `{"content":"follower overwrite"}`,
		},
		{
			name:     "write new file",
			method:   http.MethodPost,
			endpoint: "/api/workspaces/ws-matrix/fs/write?path=" + url.QueryEscape(filepath.Join(projectPath, "follower-created.txt")),
			body:     `{"content":"follower"}`,
		},
		{name: "mkdir", method: http.MethodPost, endpoint: "/api/workspaces/ws-matrix/fs/mkdir", body: string(mkdirBody)},
		{
			name:     "upload",
			method:   http.MethodPost,
			endpoint: "/api/workspaces/ws-matrix/chats/chat-editor/upload",
		},
		{
			name:     "delete",
			method:   http.MethodDelete,
			endpoint: "/api/workspaces/ws-matrix/chats/chat-editor",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			var rec *httptest.ResponseRecorder
			if test.name == "upload" {
				body, contentType := multipartUploadBody(t, "follower-upload.txt", "follower upload")
				rec = projectFSUpload(fixture.server.Handler(), fixture.tokens["follower"], test.endpoint, body, contentType)
			} else {
				rec = projectFSRequest(t, fixture, "follower", test.method, test.endpoint, test.body)
			}
			if rec.Code != http.StatusForbidden {
				t.Fatalf("follower %s with the toggle on: status %d body %s, want 403", test.name, rec.Code, rec.Body.String())
			}
			assertDenialBody(t, "follower "+test.name, rec)
		})
	}

	data, err := os.ReadFile(notePath)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "project file" {
		t.Fatalf("project file after refused follower writes = %q, want unchanged", data)
	}
	for _, name := range []string{"follower-created.txt", "follower-dir", "follower-upload.txt"} {
		if _, err := os.Lstat(filepath.Join(projectPath, name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("project path %s exists after refused follower mutation (err %v)", name, err)
		}
	}
	if _, err := fixture.cursors.GetChat("chat-editor"); err != nil {
		t.Fatalf("chat after refused follower delete: %v", err)
	}

	// The toggle must not weaken the editor path either.
	rec = projectFSRequest(t, fixture, "editor", http.MethodPost,
		"/api/workspaces/ws-matrix/fs/write?path="+url.QueryEscape(filepath.Join(projectPath, "editor-created.txt")),
		`{"content":"editor"}`)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("editor write with the toggle on: status %d body %s, want 204", rec.Code, rec.Body.String())
	}
}

// TestProjectScopedFS_MalformedPathsReturnBadRequest pins the 400 mapping for
// path input the OS rejects (NUL bytes, over-long names) and that no host path
// reaches the client.
func TestProjectScopedFS_MalformedPathsReturnBadRequest(t *testing.T) {
	fixture, projectPath, _ := newProjectFSFixture(t)
	for _, malformed := range []struct {
		name string
		path string
	}{
		{name: "nul byte", path: projectPath + "/note" + string(rune(0)) + ".txt"},
		{name: "over-long name", path: filepath.Join(projectPath, strings.Repeat("a", 4096))},
	} {
		t.Run(malformed.name, func(t *testing.T) {
			encoded := url.QueryEscape(malformed.path)
			mkdirBody, err := json.Marshal(map[string]string{"path": malformed.path, "name": "created"})
			if err != nil {
				t.Fatal(err)
			}
			for _, probe := range []struct {
				name     string
				method   string
				endpoint string
				body     string
			}{
				{name: "read", method: http.MethodGet, endpoint: "/api/workspaces/ws-matrix/fs/read?path=" + encoded},
				{name: "download", method: http.MethodGet, endpoint: "/api/workspaces/ws-matrix/fs/download?path=" + encoded},
				{name: "list", method: http.MethodGet, endpoint: "/api/workspaces/ws-matrix/fs/list?path=" + encoded},
				{name: "browse", method: http.MethodGet, endpoint: "/api/workspaces/ws-matrix/fs/browse?path=" + encoded},
				{name: "search", method: http.MethodGet, endpoint: "/api/workspaces/ws-matrix/fs/search?path=" + encoded},
				{name: "write", method: http.MethodPost, endpoint: "/api/workspaces/ws-matrix/fs/write?path=" + encoded, body: `{"content":"x"}`},
				{name: "mkdir", method: http.MethodPost, endpoint: "/api/workspaces/ws-matrix/fs/mkdir", body: string(mkdirBody)},
				{name: "mention", method: http.MethodGet, endpoint: "/api/workspaces/ws-matrix/fs/list?cwd=" + encoded},
			} {
				rec := projectFSRequest(t, fixture, "editor", probe.method, probe.endpoint, probe.body)
				if rec.Code != http.StatusBadRequest {
					t.Errorf("%s: status %d body %q, want 400", probe.name, rec.Code, rec.Body.String())
				}
				if got, want := strings.TrimSpace(rec.Body.String()), `{"error":"invalid path"}`; got != want {
					t.Errorf("%s: body %q, want %q", probe.name, got, want)
				}
				if strings.Contains(rec.Body.String(), projectPath) || strings.Contains(rec.Body.String(), strings.Repeat("a", 64)) {
					t.Errorf("%s: response leaks a host path: %q", probe.name, rec.Body.String())
				}
			}
		})
	}
}
