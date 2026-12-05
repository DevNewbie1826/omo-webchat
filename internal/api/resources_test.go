package api

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/accounts"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
)

type resourceRecorder struct {
	listCalls         int
	installCalls      int
	composeCalls      int
	recomposeAllCalls int
	recomposeUsers    []string
}

func (r *resourceRecorder) ListResources(_ context.Context, _ string, _ accounts.ResourceRequest) ([]accounts.ResourceInfo, error) {
	r.listCalls++
	return []accounts.ResourceInfo{}, nil
}

func (r *resourceRecorder) InstallResource(_ context.Context, _ string, _ accounts.ResourceRequest) error {
	r.installCalls++
	return nil
}

func (r *resourceRecorder) RemoveResource(_ context.Context, _ string, _ accounts.ResourceRequest) error {
	return nil
}

func (r *resourceRecorder) SetResourceEnabled(_ context.Context, _ string, _ accounts.ResourceRequest) error {
	return nil
}

func (r *resourceRecorder) ComposeSettings(_ context.Context, _ string) error {
	r.composeCalls++
	return nil
}

func (r *resourceRecorder) RecomposeAll(context.Context) ([]string, error) {
	r.recomposeAllCalls++
	return append([]string(nil), r.recomposeUsers...), nil
}

type pendingResourceRestarter struct{}

func (pendingResourceRestarter) RequestRestart(context.Context, string) (bool, bool, error) {
	return true, true, nil
}

type recordingResourceRestarter struct {
	userIDs []string
}

func (r *recordingResourceRestarter) RequestRestart(_ context.Context, userID string) (bool, bool, error) {
	r.userIDs = append(r.userIDs, userID)
	return false, false, nil
}

func TestResourceRoutesEnforceScopePermissions(t *testing.T) {
	fixture := newAuthzFixture(t)
	fixture.server.cfg.MultiUser = true
	team := identity.Team{
		ID: "t-resource", Name: "Resources", OwnerID: "owner",
		Members: map[string]identity.TeamRole{
			"editor":   identity.TeamManager,
			"follower": identity.TeamMember,
		},
	}
	if err := fixture.identities.PutTeam(team); err != nil {
		t.Fatal(err)
	}
	resources := &resourceRecorder{}
	fixture.server.resources = resources
	handler := fixture.server.Handler()

	for _, testCase := range []struct {
		name     string
		userID   string
		method   string
		path     string
		wantCode int
	}{
		{name: "personal self can list", userID: "outsider", method: http.MethodGet, path: "/api/resources/user/skills", wantCode: http.StatusOK},
		{name: "team owner can list", userID: "owner", method: http.MethodGet, path: "/api/resources/team:t-resource/skills", wantCode: http.StatusOK},
		{name: "team manager can list", userID: "editor", method: http.MethodGet, path: "/api/resources/team:t-resource/skills", wantCode: http.StatusOK},
		{name: "team member can list read-only", userID: "follower", method: http.MethodGet, path: "/api/resources/team:t-resource/skills", wantCode: http.StatusOK},
		{name: "nonmember cannot list team resources", userID: "outsider", method: http.MethodGet, path: "/api/resources/team:t-resource/skills", wantCode: http.StatusForbidden},
		{name: "non-admin can list global resources read-only", userID: "owner", method: http.MethodGet, path: "/api/resources/global/skills", wantCode: http.StatusOK},
		{name: "admin can list global resources", userID: "admin", method: http.MethodGet, path: "/api/resources/global/skills", wantCode: http.StatusOK},
		{name: "team member cannot install", userID: "follower", method: http.MethodPost, path: "/api/resources/team:t-resource/skills", wantCode: http.StatusForbidden},
		{name: "team member cannot toggle", userID: "follower", method: http.MethodPatch, path: "/api/resources/team:t-resource/skills/team-tool", wantCode: http.StatusForbidden},
		{name: "team member cannot remove", userID: "follower", method: http.MethodDelete, path: "/api/resources/team:t-resource/skills/team-tool", wantCode: http.StatusForbidden},
		{name: "non-admin cannot install globally", userID: "owner", method: http.MethodPost, path: "/api/resources/global/skills", wantCode: http.StatusForbidden},
		{name: "non-admin cannot toggle globally", userID: "owner", method: http.MethodPatch, path: "/api/resources/global/skills/global-tool", wantCode: http.StatusForbidden},
		{name: "non-admin cannot remove globally", userID: "owner", method: http.MethodDelete, path: "/api/resources/global/skills/global-tool", wantCode: http.StatusForbidden},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			rec := serveAs(handler, fixture.tokens[testCase.userID], httptest.NewRequest(testCase.method, testCase.path, nil))
			if rec.Code != testCase.wantCode {
				t.Fatalf("%s %s as %s = %d %s, want %d", testCase.method, testCase.path, testCase.userID, rec.Code, rec.Body.String(), testCase.wantCode)
			}
		})
	}
	if resources.listCalls != 6 {
		t.Fatalf("authorized list calls = %d, want six", resources.listCalls)
	}
}

func TestResourceManagerCanInstallTeamResource(t *testing.T) {
	fixture := newAuthzFixture(t)
	fixture.server.cfg.MultiUser = true
	if err := fixture.identities.PutTeam(identity.Team{
		ID: "t-resource", Name: "Resources", OwnerID: "owner",
		Members: map[string]identity.TeamRole{"editor": identity.TeamManager},
	}); err != nil {
		t.Fatal(err)
	}
	resources := &resourceRecorder{}
	fixture.server.resources = resources
	body, contentType := resourceForm(t, map[string]string{
		"name": "team-skill", "source": "git", "url": "https://example.test/team-skill.git",
	})
	request := httptest.NewRequest(
		http.MethodPost, "/api/resources/team:t-resource/skills", body,
	)
	request.Header.Set("Content-Type", contentType)

	response := serveAs(fixture.server.Handler(), fixture.tokens["editor"], request)

	if response.Code != http.StatusOK || resources.installCalls != 1 {
		t.Fatalf("team manager install = %d %s, install calls %d; want 200 and one install",
			response.Code, response.Body.String(), resources.installCalls)
	}
}

func TestResourceInstallRejectsNPMAtTeamAndGlobalScope(t *testing.T) {
	fixture := newAuthzFixture(t)
	fixture.server.cfg.MultiUser = true
	if err := fixture.identities.PutTeam(identity.Team{
		ID: "t-resource", Name: "Resources", OwnerID: "owner", Members: map[string]identity.TeamRole{},
	}); err != nil {
		t.Fatal(err)
	}
	recorder := &resourceRecorder{}
	fixture.server.resources = recorder
	handler := fixture.server.Handler()

	for _, testCase := range []struct {
		path   string
		userID string
	}{
		{path: "/api/resources/global/extensions", userID: "admin"},
		{path: "/api/resources/team:t-resource/extensions", userID: "owner"},
	} {
		body, contentType := resourceForm(t, map[string]string{"source": "npm", "package": "npm:example-package"})
		req := httptest.NewRequest(http.MethodPost, testCase.path, body)
		req.Header.Set("Content-Type", contentType)
		response := serveAs(handler, fixture.tokens[testCase.userID], req)
		if response.Code != http.StatusBadRequest {
			t.Fatalf("POST %s = %d %s, want 400", testCase.path, response.Code, response.Body.String())
		}
	}
	if recorder.installCalls != 0 {
		t.Fatalf("rejected npm installs reached resource manager %d times", recorder.installCalls)
	}
}

func TestRecomposeRestartMarksBusyEnginePending(t *testing.T) {
	fixture := newAuthzFixture(t)
	fixture.server.cfg.MultiUser = true
	recorder := &resourceRecorder{}
	fixture.server.resources = recorder
	fixture.server.resourceRestarter = pendingResourceRestarter{}
	body, contentType := resourceForm(t, map[string]string{
		"name": "demo", "source": "git", "url": "https://example.test/demo.git",
	})
	request := httptest.NewRequest(http.MethodPost, "/api/resources/user/skills", body)
	request.Header.Set("Content-Type", contentType)
	response := serveAs(fixture.server.Handler(), fixture.tokens["owner"], request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"engine":"restart_pending"`) {
		t.Fatalf("resource install response = %d %s, want restart_pending", response.Code, response.Body.String())
	}
	if recorder.installCalls != 1 || recorder.composeCalls != 1 {
		t.Fatalf("install/recompose calls = %d/%d, want one each", recorder.installCalls, recorder.composeCalls)
	}
}

func TestGlobalResourceMutationsRecomposeEveryUser(t *testing.T) {
	fixture := newAuthzFixture(t)
	fixture.server.cfg.MultiUser = true
	users := []string{"admin", "editor", "owner"}
	resources := &resourceRecorder{recomposeUsers: users}
	restarter := &recordingResourceRestarter{}
	fixture.server.resources = resources
	fixture.server.resourceRestarter = restarter
	handler := fixture.server.Handler()

	for _, testCase := range []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{name: "install", method: http.MethodPost, path: "/api/resources/global/skills"},
		{name: "toggle", method: http.MethodPatch, path: "/api/resources/global/skills/global-tool", body: `{"enabled":true}`},
		{name: "remove", method: http.MethodDelete, path: "/api/resources/global/skills/global-tool"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			beforeRecompose := resources.recomposeAllCalls
			beforeCompose := resources.composeCalls
			beforeRestarts := len(restarter.userIDs)
			var request *http.Request
			if testCase.method == http.MethodPost {
				body, contentType := resourceForm(t, map[string]string{
					"name":   "global-tool",
					"source": "git",
					"url":    "https://example.test/global-tool.git",
				})
				request = httptest.NewRequest(testCase.method, testCase.path, body)
				request.Header.Set("Content-Type", contentType)
			} else if testCase.method == http.MethodPatch {
				request = httptest.NewRequest(testCase.method, testCase.path, strings.NewReader(testCase.body))
				request.Header.Set("Content-Type", "application/json")
			} else {
				request = httptest.NewRequest(testCase.method, testCase.path, nil)
			}

			response := serveAs(handler, fixture.tokens["admin"], request)
			if response.Code != http.StatusOK {
				t.Fatalf("%s global resource = %d %s, want 200", testCase.name, response.Code, response.Body.String())
			}
			if resources.recomposeAllCalls != beforeRecompose+1 || resources.composeCalls != beforeCompose {
				t.Fatalf("recompose calls after %s = all:%d user:%d, want one all-user call and no caller-only call",
					testCase.name, resources.recomposeAllCalls-beforeRecompose, resources.composeCalls-beforeCompose)
			}
			if got := restarter.userIDs[beforeRestarts:]; !slices.Equal(got, users) {
				t.Fatalf("restart users after %s = %v, want %v", testCase.name, got, users)
			}
		})
	}
}

func resourceForm(t *testing.T, values map[string]string) (*bytes.Buffer, string) {
	t.Helper()
	body := new(bytes.Buffer)
	writer := multipart.NewWriter(body)
	for name, value := range values {
		if err := writer.WriteField(name, value); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return body, writer.FormDataContentType()
}
