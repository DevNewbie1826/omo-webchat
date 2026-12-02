package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/identity"
)

type teamCallInput struct {
	token  string
	method string
	path   string
	body   string
}

func teamCall(handler http.Handler, input teamCallInput) *httptest.ResponseRecorder {
	return serveAs(handler, input.token, httptest.NewRequest(input.method, input.path, strings.NewReader(input.body)))
}

func teamID(t *testing.T, response *httptest.ResponseRecorder) string {
	t.Helper()
	var team identity.Team
	if err := json.Unmarshal(response.Body.Bytes(), &team); err != nil {
		t.Fatalf("decode team response %q: %v", response.Body.String(), err)
	}
	return team.ID
}

func responseString(t *testing.T, response *httptest.ResponseRecorder, field string) string {
	t.Helper()
	var values map[string]string
	if err := json.Unmarshal(response.Body.Bytes(), &values); err != nil {
		t.Fatalf("decode response %q: %v", response.Body.String(), err)
	}
	return values[field]
}

type teamRoleExpectation struct {
	userID string
	role   identity.TeamRole
}

func assertTeamRole(t *testing.T, response *httptest.ResponseRecorder, want teamRoleExpectation) {
	t.Helper()
	var members []identity.TeamMemberInfo
	if err := json.Unmarshal(response.Body.Bytes(), &members); err != nil {
		t.Fatalf("decode team members %q: %v", response.Body.String(), err)
	}
	for _, member := range members {
		if member.ID == want.userID && member.Role == want.role {
			return
		}
	}
	t.Fatalf("team members = %s, want %s role for %s", response.Body.String(), want.role, want.userID)
}

func TestTeamRoutesAreDeclaredWithExpectedPolicies(t *testing.T) {
	server := &Server{identities: &identity.Store{}}
	routes := server.routes()
	wants := map[string]policy{
		"GET /api/teams":                               authenticatedPolicy,
		"POST /api/teams":                              authenticatedPolicy,
		"PATCH /api/teams/{teamId}":                    authenticatedPolicy,
		"DELETE /api/teams/{teamId}":                   authenticatedPolicy,
		"GET /api/teams/{teamId}/members":              authenticatedPolicy,
		"POST /api/teams/{teamId}/members/{userId}":    authenticatedPolicy,
		"PATCH /api/teams/{teamId}/members/{userId}":   authenticatedPolicy,
		"DELETE /api/teams/{teamId}/members/{userId}":  authenticatedPolicy,
		"DELETE /api/teams/{teamId}/members/me":        authenticatedPolicy,
		"POST /api/teams/{teamId}/invites":             authenticatedPolicy,
		"GET /api/teams/{teamId}/invites":              authenticatedPolicy,
		"DELETE /api/teams/{teamId}/invites/{id}":      authenticatedPolicy,
		"POST /api/workspaces/{wsId}/teams":            projectPolicy(identity.RoleOwner),
		"PATCH /api/workspaces/{wsId}/teams/{teamId}":  projectPolicy(identity.RoleOwner),
		"DELETE /api/workspaces/{wsId}/teams/{teamId}": projectPolicy(identity.RoleOwner),
	}
	for _, rt := range routes {
		key := rt.method + " " + rt.pattern
		if expected, wanted := wants[key]; wanted {
			if rt.policy != expected {
				t.Errorf("%s policy = %+v, want %+v", key, rt.policy, expected)
			}
			delete(wants, key)
		}
	}
	if len(wants) != 0 {
		t.Fatalf("missing team routes: %v", wants)
	}
}

func TestTeamsCreateListRenameGrantAndDelete(t *testing.T) {
	f := newAuthzFixture(t)
	if err := f.identities.PutUser(identity.User{ID: "member"}); err != nil {
		t.Fatal(err)
	}
	memberToken, err := f.server.sessions.Create(t.Context(), "member")
	if err != nil {
		t.Fatal(err)
	}
	handler := f.server.Handler()

	created := teamCall(handler, teamCallInput{token: f.tokens["owner"], method: http.MethodPost, path: "/api/teams", body: `{"name":"Platform"}`})
	if created.Code != http.StatusCreated {
		t.Fatalf("create team = %d %s, want 201", created.Code, created.Body.String())
	}
	if !bytes.Contains(created.Body.Bytes(), []byte(`"ownerId":"owner"`)) {
		t.Fatalf("created team = %s, want owner owner", created.Body.String())
	}
	team := teamID(t, created)
	if added := teamCall(handler, teamCallInput{token: f.tokens["owner"], method: http.MethodPost, path: "/api/teams/" + team + "/members/member", body: `{"role":"member"}`}); added.Code != http.StatusCreated {
		t.Fatalf("add team member = %d %s, want 201", added.Code, added.Body.String())
	}
	if got := teamCall(handler, teamCallInput{token: f.tokens["outsider"], method: http.MethodGet, path: "/api/teams"}); got.Code != http.StatusOK || got.Body.String() != "[]\n" {
		t.Fatalf("outsider team list = %d %s, want empty", got.Code, got.Body.String())
	}
	if got := teamCall(handler, teamCallInput{token: memberToken, method: http.MethodGet, path: "/api/teams"}); got.Code != http.StatusOK || !bytes.Contains(got.Body.Bytes(), []byte(team)) {
		t.Fatalf("member team list = %d %s, want joined team", got.Code, got.Body.String())
	}
	if got := teamCall(handler, teamCallInput{token: f.tokens["admin"], method: http.MethodGet, path: "/api/teams"}); got.Code != http.StatusOK || !bytes.Contains(got.Body.Bytes(), []byte(team)) {
		t.Fatalf("admin team list = %d %s, want all teams", got.Code, got.Body.String())
	}
	if got := teamCall(handler, teamCallInput{token: memberToken, method: http.MethodPatch, path: "/api/teams/" + team, body: `{"name":"Core"}`}); got.Code != http.StatusForbidden {
		t.Fatalf("non-owner rename = %d %s, want 403", got.Code, got.Body.String())
	}
	renamed := teamCall(handler, teamCallInput{token: f.tokens["owner"], method: http.MethodPatch, path: "/api/teams/" + team, body: `{"name":"Core "}`})
	if renamed.Code != http.StatusOK || responseString(t, renamed, "name") != "Core" {
		t.Fatalf("rename = %d %s, want normalized Core", renamed.Code, renamed.Body.String())
	}
	if got := teamCall(handler, teamCallInput{token: f.tokens["admin"], method: http.MethodPatch, path: "/api/teams/" + team, body: `{"name":"Official"}`}); got.Code != http.StatusOK {
		t.Fatalf("admin rename = %d %s, want 200", got.Code, got.Body.String())
	}
	if got := teamCall(handler, teamCallInput{token: f.tokens["outsider"], method: http.MethodGet, path: "/api/teams/" + team + "/members"}); got.Code != http.StatusNotFound {
		t.Fatalf("outsider member list = %d %s, want 404", got.Code, got.Body.String())
	}
	if got := teamCall(handler, teamCallInput{token: f.tokens["admin"], method: http.MethodDelete, path: "/api/teams/" + team}); got.Code != http.StatusNoContent {
		t.Fatalf("admin delete team = %d %s, want 204", got.Code, got.Body.String())
	}
}

func TestTeamManagerCannotAddDisabledUser(t *testing.T) {
	f := newAuthzFixture(t)
	if err := f.identities.PutUser(identity.User{ID: "disabled", Disabled: true}); err != nil {
		t.Fatal(err)
	}
	handler := f.server.Handler()
	created := teamCall(handler, teamCallInput{token: f.tokens["owner"], method: http.MethodPost, path: "/api/teams", body: `{"name":"Platform"}`})
	if created.Code != http.StatusCreated {
		t.Fatalf("create team = %d %s, want 201", created.Code, created.Body.String())
	}
	team := teamID(t, created)
	response := teamCall(handler, teamCallInput{token: f.tokens["owner"], method: http.MethodPost, path: "/api/teams/" + team + "/members/disabled", body: `{"role":"member"}`})
	if response.Code != http.StatusNotFound {
		t.Fatalf("add disabled user = %d %s, want 404", response.Code, response.Body.String())
	}
}
