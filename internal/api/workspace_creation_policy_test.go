package api

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/auth"
	"github.com/DevNewbie1826/omo-webchat/internal/config"
	"github.com/DevNewbie1826/omo-webchat/internal/cursorstore"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/rpcwatch"
)

type workspaceCreationFixture struct {
	server       *Server
	handler      http.Handler
	root         string
	existing     cursorstore.Workspace
	identities   *identity.Store
	identityPath string
	tokens       map[string]string
}

func newWorkspaceCreationFixture(t *testing.T, cfg *config.Config) workspaceCreationFixture {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "root")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	existingPath := filepath.Join(root, "existing")
	if err := os.MkdirAll(existingPath, 0o755); err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(dir, "state")
	cursors, err := cursorstore.Open(filepath.Join(state, "state-v2.json"))
	if err != nil {
		t.Fatal(err)
	}
	existing := cursorstore.Workspace{ID: "ws-existing", Name: "Private existing", Path: existingPath}
	if err := cursors.SaveWorkspace(existing); err != nil {
		t.Fatal(err)
	}
	identityPath := filepath.Join(state, "identity-v1.json")
	identities, err := identity.Open(identityPath)
	if err != nil {
		t.Fatal(err)
	}
	users := []identity.User{
		{ID: "admin", Admin: true},
		{ID: "local"},
		{ID: "owner"},
		{ID: "editor"},
		{ID: "follower"},
		{ID: "outsider"},
	}
	for _, user := range users {
		if err := identities.PutUser(user); err != nil {
			t.Fatal(err)
		}
	}
	if err := identities.PutGrant(identity.Grant{
		ProjectID: existing.ID,
		Principal: "user:owner",
		Role:      identity.RoleOwner,
	}); err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	sessions := auth.NewSessionStore(t.Context(), "project-creation-password", logger)
	tokens := make(map[string]string, len(users))
	for _, user := range users {
		token, err := sessions.Create(t.Context(), user.ID)
		if err != nil {
			t.Fatal(err)
		}
		tokens[user.ID] = token
	}
	cfg.Root = root
	authorizer := identity.NewAuthorizer(identities, func(projectID string) bool {
		_, err := cursors.GetWorkspace(projectID)
		return err == nil
	})
	server := New(t.Context(), cfg, cursors, sessions, nil, http.NotFoundHandler(), logger, WithIdentity(identities, authorizer))
	return workspaceCreationFixture{
		server: server, handler: server.Handler(), root: root, existing: existing,
		identities: identities, identityPath: identityPath, tokens: tokens,
	}
}

func (f workspaceCreationFixture) create(userID, name, path string) *httptest.ResponseRecorder {
	body, _ := json.Marshal(createWorkspaceRequest{Name: name, Path: path})
	request := httptest.NewRequest(http.MethodPost, "/api/workspaces", strings.NewReader(string(body)))
	if token := f.tokens[userID]; token != "" {
		request.AddCookie(&http.Cookie{Name: auth.CookieName, Value: token})
	}
	response := httptest.NewRecorder()
	f.handler.ServeHTTP(response, request)
	return response
}

func TestCreateWorkspaceAuthenticatedCreatorsReceiveOwnerGrant(t *testing.T) {
	for _, mode := range []struct {
		name      string
		configure func(*config.Config)
	}{
		{name: "password-only", configure: func(*config.Config) {}},
		{name: "sso-dev", configure: func(cfg *config.Config) { cfg.OIDCIssuer = "https://idp.example" }},
		{name: "multi-user", configure: func(cfg *config.Config) { cfg.OIDCIssuer, cfg.MultiUser = "https://idp.example", true }},
	} {
		t.Run(mode.name, func(t *testing.T) {
			cfg := &config.Config{}
			mode.configure(cfg)
			f := newWorkspaceCreationFixture(t, cfg)
			for _, userID := range []string{"admin", "owner", "editor", "follower", "outsider"} {
				path := filepath.Join(f.root, "created-"+userID)
				if err := os.MkdirAll(path, 0o755); err != nil {
					t.Fatal(err)
				}
				response := f.create(userID, "created by "+userID, path)
				if response.Code != http.StatusCreated {
					t.Fatalf("POST /api/workspaces as %s = %d %s, want 201", userID, response.Code, response.Body.String())
				}
				var workspace workspaceResponse
				if err := json.Unmarshal(response.Body.Bytes(), &workspace); err != nil {
					t.Fatal(err)
				}
				if workspace.Role != "owner" {
					t.Errorf("created workspace role for %s = %q, want owner", userID, workspace.Role)
				}
				grant, ok := f.identities.Grant(workspace.ID, "user:"+userID)
				if !ok || grant.Role != identity.RoleOwner {
					t.Errorf("owner grant for creator %s = %+v, present %v; want direct Owner", userID, grant, ok)
				}
			}
			response := f.create("", "unauthenticated", filepath.Join(f.root, "unauthenticated"))
			if response.Code != http.StatusUnauthorized {
				t.Fatalf("POST /api/workspaces without a session = %d %s, want 401", response.Code, response.Body.String())
			}
		})
	}
}

func TestCreateWorkspaceRejectsOverlapsOnlyInSSOModes(t *testing.T) {
	for _, mode := range []struct {
		name      string
		configure func(*config.Config)
	}{
		{name: "sso-dev", configure: func(cfg *config.Config) { cfg.OIDCIssuer = "https://idp.example" }},
		{name: "multi-user", configure: func(cfg *config.Config) { cfg.OIDCIssuer, cfg.MultiUser = "https://idp.example", true }},
	} {
		t.Run(mode.name, func(t *testing.T) {
			cfg := &config.Config{}
			mode.configure(cfg)
			f := newWorkspaceCreationFixture(t, cfg)
			child := filepath.Join(f.existing.Path, "child")
			alias := filepath.Join(f.root, "alias")
			if err := os.MkdirAll(child, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(f.existing.Path, alias); err != nil {
				t.Fatal(err)
			}
			for _, path := range []string{f.existing.Path, f.root, child, filepath.Join(alias, "child")} {
				response := f.create("outsider", "private overlap", path)
				if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), `"code":"path_overlap"`) {
					t.Errorf("overlapping path %q = %d %s, want 409 path_overlap", path, response.Code, response.Body.String())
				}
				if strings.Contains(response.Body.String(), f.existing.ID) || strings.Contains(response.Body.String(), f.existing.Name) || strings.Contains(response.Body.String(), f.existing.Path) {
					t.Errorf("overlap response disclosed existing project: %s", response.Body.String())
				}
			}
		})
	}

	t.Run("password-only allows legacy overlaps", func(t *testing.T) {
		f := newWorkspaceCreationFixture(t, &config.Config{})
		response := f.create("outsider", "legacy overlap", f.existing.Path)
		if response.Code != http.StatusCreated {
			t.Fatalf("overlapping password-only create = %d %s, want 201", response.Code, response.Body.String())
		}
	})
}

func TestCreateWorkspaceOverlapsFollowFilesystemIdentity(t *testing.T) {
	for _, mode := range []struct {
		name      string
		configure func(*config.Config)
	}{
		{name: "sso-dev", configure: func(cfg *config.Config) { cfg.OIDCIssuer = "https://idp.example" }},
		{name: "multi-user", configure: func(cfg *config.Config) { cfg.OIDCIssuer, cfg.MultiUser = "https://idp.example", true }},
	} {
		t.Run(mode.name, func(t *testing.T) {
			newFixture := func() workspaceCreationFixture {
				cfg := &config.Config{}
				mode.configure(cfg)
				return newWorkspaceCreationFixture(t, cfg)
			}
			f := newFixture()
			missingDescendant := filepath.Join(f.existing.Path, "not-yet-created", "child")
			if overlaps, err := f.server.projectPathOverlaps(missingDescendant); err != nil || !overlaps {
				t.Errorf("missing descendant path overlap = %v, %v; want true, nil", overlaps, err)
			}
			// The filesystem, not the test host, decides whether a differently
			// cased name is the same directory. Create the candidate only when it
			// is a distinct inode, so a case-sensitive filesystem is asked about a
			// real path rather than a missing one.
			for _, child := range []bool{false, true} {
				f = newFixture()
				existingPath := f.existing.Path
				caseVariant := filepath.Join(f.root, "EXISTING")
				if child {
					existingPath = filepath.Join(existingPath, "child")
					if err := os.MkdirAll(existingPath, 0o755); err != nil {
						t.Fatal(err)
					}
					caseVariant = filepath.Join(caseVariant, "child")
				}
				sameDirectory, err := directoriesShareIdentity(existingPath, caseVariant)
				if err != nil {
					t.Fatal(err)
				}
				if !sameDirectory {
					if err := os.MkdirAll(caseVariant, 0o755); err != nil {
						t.Fatal(err)
					}
				}
				response := f.create("outsider", "case variant", caseVariant)
				if sameDirectory {
					if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), `"code":"path_overlap"`) {
						t.Errorf("case-variant overlapping path %q = %d %s, want 409 path_overlap", caseVariant, response.Code, response.Body.String())
					}
				} else if response.Code != http.StatusCreated {
					t.Errorf("case-distinct path %q on case-sensitive filesystem = %d %s, want 201", caseVariant, response.Code, response.Body.String())
				}
			}

			f = newFixture()
			nfc := filepath.Join(f.root, "caf\u00e9")
			nfd := filepath.Join(f.root, "cafe\u0301")
			if err := os.MkdirAll(nfc, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := f.server.cursors.SaveWorkspace(cursorstore.Workspace{ID: "ws-unicode", Name: "Unicode", Path: nfc}); err != nil {
				t.Fatal(err)
			}
			sameUnicodeDirectory, err := directoriesShareIdentity(nfc, nfd)
			if err != nil {
				t.Fatal(err)
			}
			if !sameUnicodeDirectory {
				if err := os.MkdirAll(nfd, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			response := f.create("outsider", "unicode form", nfd)
			if sameUnicodeDirectory {
				if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), `"code":"path_overlap"`) {
					t.Errorf("normalization-variant path = %d %s, want 409 path_overlap", response.Code, response.Body.String())
				}
			} else if response.Code != http.StatusCreated {
				t.Errorf("distinct Unicode path on normalization-sensitive filesystem = %d %s, want 201", response.Code, response.Body.String())
			}
		})
	}
}

// directoriesShareIdentity reports whether two existing names resolve to the
// same directory. A name that does not exist is distinct by definition.
func directoriesShareIdentity(a, b string) (bool, error) {
	aInfo, err := os.Stat(a)
	if err != nil {
		return false, err
	}
	bInfo, err := os.Stat(b)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return os.SameFile(aInfo, bInfo), nil
}

func TestCreateWorkspaceSSODevQAScenarios(t *testing.T) {
	f := newWorkspaceCreationFixture(t, &config.Config{OIDCIssuer: "https://idp.example"})
	project := filepath.Join(f.root, "proj-a")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	created := f.create("outsider", "p", project)
	if created.Code != http.StatusCreated {
		t.Fatalf("POST /api/workspaces {name:p,path:proj-a} = %d %s, want 201", created.Code, created.Body.String())
	}
	var workspace workspaceResponse
	if err := json.Unmarshal(created.Body.Bytes(), &workspace); err != nil {
		t.Fatal(err)
	}
	if workspace.Role != "owner" {
		t.Fatalf("created project role = %q, want owner", workspace.Role)
	}
	if grant, ok := f.identities.Grant(workspace.ID, "user:outsider"); !ok || grant.Role != identity.RoleOwner {
		t.Fatalf("creator grant = %+v, present %v; want direct Owner", grant, ok)
	}

	child := filepath.Join(project, "sub")
	if err := os.MkdirAll(child, 0o755); err != nil {
		t.Fatal(err)
	}
	overlap := f.create("outsider", "child", child)
	want := `{"code":"path_overlap","error":"path overlaps an existing project"}`
	if overlap.Code != http.StatusConflict || strings.TrimSpace(overlap.Body.String()) != want {
		t.Fatalf("POST /api/workspaces {name:child,path:proj-a/sub} = %d %s, want 409 %s", overlap.Code, overlap.Body.String(), want)
	}
}

func TestCreateWorkspaceGrantFlushFailureRollsBackWorkspace(t *testing.T) {
	cfg := &config.Config{OIDCIssuer: "https://idp.example"}
	f := newWorkspaceCreationFixture(t, cfg)
	var logOutput bytes.Buffer
	f.server.logger = slog.New(slog.NewTextHandler(&logOutput, nil))
	if err := os.Remove(f.identityPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(f.identityPath, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(f.root, "grant-failure")
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	response := f.create("outsider", "grant failure", path)
	if response.Code != http.StatusInternalServerError {
		t.Fatalf("create after identity flush failure = %d %s, want 500", response.Code, response.Body.String())
	}
	for _, workspace := range f.server.cursors.ListWorkspaces() {
		if workspace.Path == path {
			t.Fatalf("workspace survived creator grant flush failure: %+v", workspace)
		}
	}
	logText := logOutput.String()
	marker := "workspaceId="
	index := strings.Index(logText, marker)
	if index < 0 {
		t.Fatalf("identity write failure log omitted the workspace ID: %s", logText)
	}
	workspaceID := strings.Fields(logText[index+len(marker):])[0]
	if _, ok := f.identities.Grant(workspaceID, "user:outsider"); ok {
		t.Fatalf("failed identity flush left an owner grant for %s", workspaceID)
	}
}

func TestCreateWorkspaceRejectsMalformedAndDisabledRequests(t *testing.T) {
	f := newWorkspaceCreationFixture(t, &config.Config{OIDCIssuer: "https://idp.example"})
	before := len(f.server.cursors.ListWorkspaces())
	request := httptest.NewRequest(http.MethodPost, "/api/workspaces", strings.NewReader(`{"name":"bad","path":7}`))
	request.AddCookie(&http.Cookie{Name: auth.CookieName, Value: f.tokens["outsider"]})
	response := httptest.NewRecorder()
	f.handler.ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("malformed create = %d %s, want 400", response.Code, response.Body.String())
	}
	if got := len(f.server.cursors.ListWorkspaces()); got != before {
		t.Fatalf("malformed create changed workspace count to %d, want %d", got, before)
	}
	if err := f.identities.PutUser(identity.User{ID: "outsider", Disabled: true}); err != nil {
		t.Fatal(err)
	}
	validPath := filepath.Join(f.root, "disabled")
	if err := os.MkdirAll(validPath, 0o755); err != nil {
		t.Fatal(err)
	}
	response = f.create("outsider", "disabled", validPath)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("disabled creator = %d %s, want 401", response.Code, response.Body.String())
	}
	if got := len(f.server.cursors.ListWorkspaces()); got != before {
		t.Fatalf("disabled create changed workspace count to %d, want %d", got, before)
	}
}

func TestConcurrentSSOProjectCreatesForSamePathHaveOneWinner(t *testing.T) {
	f := newWorkspaceCreationFixture(t, &config.Config{OIDCIssuer: "https://idp.example"})
	path := filepath.Join(f.root, "concurrent")
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	var wait sync.WaitGroup
	responses := make(chan *httptest.ResponseRecorder, 2)
	for _, userID := range []string{"editor", "follower"} {
		wait.Add(1)
		go func(userID string) {
			defer wait.Done()
			responses <- f.create(userID, "concurrent "+userID, path)
		}(userID)
	}
	wait.Wait()
	close(responses)
	created, overlaps := 0, 0
	for response := range responses {
		switch response.Code {
		case http.StatusCreated:
			created++
		case http.StatusConflict:
			overlaps++
			if !strings.Contains(response.Body.String(), `"code":"path_overlap"`) {
				t.Errorf("overlap response = %s, want path_overlap", response.Body.String())
			}
		default:
			t.Errorf("concurrent create = %d %s, want 201 or path_overlap", response.Code, response.Body.String())
		}
	}
	if created != 1 || overlaps != 1 {
		t.Fatalf("concurrent creates = %d created, %d overlap; want one of each", created, overlaps)
	}
}

func TestEnrolledWorkspaceBlocksOverlappingSSOCreateWithoutGrant(t *testing.T) {
	f := newWorkspaceCreationFixture(t, &config.Config{OIDCIssuer: "https://idp.example"})
	enrolledPath := filepath.Join(f.root, "enrolled-secret-project")
	if err := os.MkdirAll(enrolledPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := f.server.reconcileEnrollment([]rpcwatch.Session{{
		DurableSessionID: "durable-enrolled-policy",
		SessionPath:      filepath.Join(enrolledPath, "durable-enrolled-policy.jsonl"),
		Cwd:              enrolledPath,
		Status:           "working",
	}}); err != nil {
		t.Fatal(err)
	}
	var enrolled cursorstore.Workspace
	for _, workspace := range f.server.cursors.ListWorkspaces() {
		if workspace.Path == enrolledPath {
			enrolled = workspace
			break
		}
	}
	if enrolled.ID == "" {
		t.Fatal("enrollment did not create the expected workspace")
	}
	for _, userID := range []string{"admin", "local", "owner", "editor", "follower", "outsider"} {
		if _, ok := f.identities.Grant(enrolled.ID, "user:"+userID); ok {
			t.Fatalf("enrollment granted project access to %s automatically", userID)
		}
	}
	response := f.create("outsider", "overlap", enrolledPath)
	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), `"code":"path_overlap"`) {
		t.Fatalf("create overlapping enrolled path = %d %s, want 409 path_overlap", response.Code, response.Body.String())
	}
	for _, userID := range []string{"admin", "local", "owner", "editor", "follower", "outsider"} {
		if _, ok := f.identities.Grant(enrolled.ID, "user:"+userID); ok {
			t.Fatalf("overlap check trusted enrollment by granting %s", userID)
		}
	}
}

func TestDeleteWorkspaceRemovesProjectIdentityRecords(t *testing.T) {
	f := newWorkspaceCreationFixture(t, &config.Config{OIDCIssuer: "https://idp.example"})
	if err := f.identities.PutProjectSettings(identity.ProjectSettings{ProjectID: f.existing.ID, FollowersCanReadFiles: true}); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodDelete, "/api/workspaces/"+f.existing.ID, nil)
	request.AddCookie(&http.Cookie{Name: auth.CookieName, Value: f.tokens["owner"]})
	response := httptest.NewRecorder()
	f.handler.ServeHTTP(response, request)
	if response.Code != http.StatusNoContent {
		t.Fatalf("DELETE /api/workspaces/%s = %d %s, want 204", f.existing.ID, response.Code, response.Body.String())
	}
	if _, ok := f.identities.Grant(f.existing.ID, "user:owner"); ok {
		t.Fatal("project grant survived workspace deletion")
	}
	if _, ok := f.identities.ProjectSettings(f.existing.ID); ok {
		t.Fatal("project settings survived workspace deletion")
	}
	if role := f.server.authorizer.ProjectRole("owner", f.existing.ID); role != identity.RoleNone {
		t.Fatalf("deleted workspace role = %v, want none", role)
	}
}

func TestDeleteWorkspaceKeepsDeletionAndLogsIdentityCleanupFailure(t *testing.T) {
	f := newWorkspaceCreationFixture(t, &config.Config{OIDCIssuer: "https://idp.example"})
	var logOutput bytes.Buffer
	f.server.logger = slog.New(slog.NewTextHandler(&logOutput, nil))
	if err := os.Remove(f.identityPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(f.identityPath, 0o700); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodDelete, "/api/workspaces/"+f.existing.ID, nil)
	request.AddCookie(&http.Cookie{Name: auth.CookieName, Value: f.tokens["owner"]})
	response := httptest.NewRecorder()
	f.handler.ServeHTTP(response, request)
	if response.Code != http.StatusNoContent {
		t.Fatalf("DELETE after identity cleanup failure = %d %s, want 204", response.Code, response.Body.String())
	}
	if _, err := f.server.cursors.GetWorkspace(f.existing.ID); err == nil {
		t.Fatal("workspace remains after successful stop-first deletion")
	}
	if _, ok := f.identities.Grant(f.existing.ID, "user:owner"); !ok {
		t.Fatal("failed identity cleanup unexpectedly changed in-memory grants")
	}
	if role := f.server.authorizer.ProjectRole("owner", f.existing.ID); role != identity.RoleNone {
		t.Fatalf("orphaned grant authorizes deleted workspace at role %v", role)
	}
	if !strings.Contains(logOutput.String(), "deleting project identity records failed") {
		t.Fatalf("identity cleanup failure was not logged: %s", logOutput.String())
	}
}

func TestEnrollmentDoesNotCreateOverlappingWorkspaceInSSOMode(t *testing.T) {
	f := newWorkspaceCreationFixture(t, &config.Config{OIDCIssuer: "https://idp.example"})
	child := filepath.Join(f.existing.Path, "enrolled-child")
	if err := os.MkdirAll(child, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := f.server.reconcileEnrollment([]rpcwatch.Session{{
		DurableSessionID: "durable-overlap",
		SessionPath:      filepath.Join(child, "durable-overlap.jsonl"),
		Cwd:              child,
		Status:           "working",
	}}); err != nil {
		t.Fatal(err)
	}
	if len(f.server.cursors.ListWorkspaces()) != 1 {
		t.Fatalf("enrollment created an overlapping workspace: %+v", f.server.cursors.ListWorkspaces())
	}
	if len(f.server.cursors.ListChats(f.existing.ID)) != 0 {
		t.Fatalf("overlapping enrollment was attached to an existing project: %+v", f.server.cursors.ListChats(f.existing.ID))
	}
}
