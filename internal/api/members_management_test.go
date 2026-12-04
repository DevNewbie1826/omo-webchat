package api

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/cursorstore"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
)

func TestProjectMembersLastOwnerCannotBeDemotedRemovedOrLeave(t *testing.T) {
	target := "/api/workspaces/ws-matrix"
	for _, test := range []struct {
		name, method, path, body string
	}{
		{"demote", http.MethodPatch, target + "/members/user%3Aowner", `{"role":"editor"}`},
		{"remove role", http.MethodPatch, target + "/members/user%3Aowner", `{"role":"none"}`},
		{"remove", http.MethodDelete, target + "/members/user%3Aowner", ""},
		{"leave", http.MethodDelete, target + "/members/me", ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newAuthzFixture(t)
			response := memberRequest(f.server.Handler(), f.tokens["owner"], httptest.NewRequest(test.method, test.path, strings.NewReader(test.body)))
			assertMemberError(t, response, memberErrorExpectation{status: http.StatusConflict, code: "last_owner"})
		})
	}
}

func TestProjectMembersTransferCanRemovePreviousOwner(t *testing.T) {
	f := newAuthzFixture(t)
	request := httptest.NewRequest(http.MethodPost, "/api/workspaces/ws-matrix/owner", strings.NewReader(`{"userId":"editor","keepAs":"none"}`))
	response := memberRequest(f.server.Handler(), f.tokens["owner"], request)
	if response.Code != http.StatusOK {
		t.Fatalf("transfer with keepAs none = %d %s, want 200", response.Code, response.Body.String())
	}
	if role := f.server.authorizer.ProjectRole("owner", "ws-matrix"); role != identity.RoleNone {
		t.Fatalf("previous owner role = %s, want none", role)
	}
	if role := f.server.authorizer.ProjectRole("editor", "ws-matrix"); role != identity.RoleOwner {
		t.Fatalf("new owner role = %s, want owner", role)
	}
}

func TestProjectMembersEditorCanLeave(t *testing.T) {
	request := httptest.NewRequest(http.MethodDelete, "/api/workspaces/ws-matrix/members/me", nil)
	f := newAuthzFixture(t)
	response := memberRequest(f.server.Handler(), f.tokens["editor"], request)
	if response.Code != http.StatusNoContent {
		t.Fatalf("editor leave = %d %s, want 204", response.Code, response.Body.String())
	}
	if role := f.server.authorizer.ProjectRole("editor", "ws-matrix"); role != identity.RoleNone {
		t.Fatalf("editor role after leave = %s, want none", role)
	}
}

func TestProjectMembersLeaveReportsTeamOnlyAccess(t *testing.T) {
	f := newAuthzFixture(t)
	if err := f.identities.PutTeam(identity.Team{ID: "qa-team", Name: "QA Team", OwnerID: "owner", Members: map[string]identity.TeamRole{"follower": identity.TeamMember}}); err != nil {
		t.Fatal(err)
	}
	if err := f.identities.DeleteGrant("ws-matrix", "user:follower"); err != nil {
		t.Fatal(err)
	}
	if err := f.identities.PutGrant(identity.Grant{ProjectID: "ws-matrix", Principal: "team:qa-team", Role: identity.RoleOwner}); err != nil {
		t.Fatal(err)
	}
	listRequest := httptest.NewRequest(http.MethodGet, "/api/workspaces/ws-matrix/members", nil)
	listed := memberRequest(f.server.Handler(), f.tokens["owner"], listRequest)
	if listed.Code != http.StatusOK || !bytes.Contains(listed.Body.Bytes(), []byte(`"name":"QA Team","role":"editor"`)) {
		t.Fatalf("team member listing = %d %s, want team role capped at editor", listed.Code, listed.Body.String())
	}
	leaveRequest := httptest.NewRequest(http.MethodDelete, "/api/workspaces/ws-matrix/members/me", nil)
	response := memberRequest(f.server.Handler(), f.tokens["follower"], leaveRequest)
	assertMemberError(t, response, memberErrorExpectation{status: http.StatusConflict, code: "access_via_team"})
	if !bytes.Contains(response.Body.Bytes(), []byte("QA Team")) {
		t.Fatalf("team-only leave response = %s, want team name", response.Body.String())
	}
}

func TestProjectMembersSettingsAndChangeFeed(t *testing.T) {
	f := newAuthzFixture(t)
	if err := f.identities.PutUser(identity.User{ID: "new-member"}); err != nil {
		t.Fatal(err)
	}
	changes := make(chan identity.Change, 4)
	f.identities.Subscribe(func(change identity.Change) { changes <- change })
	lifecycle := &memberLifecycleRecorder{}
	f.server.projectLifecycle = lifecycle
	add := httptest.NewRequest(http.MethodPost, "/api/workspaces/ws-matrix/members", strings.NewReader(`{"userId":"new-member","role":"editor"}`))
	added := memberRequest(f.server.Handler(), f.tokens["owner"], add)
	if added.Code != http.StatusCreated {
		t.Fatalf("add member = %d %s, want 201", added.Code, added.Body.String())
	}
	if len(lifecycle.projectIDs) != 1 || lifecycle.projectIDs[0] != "ws-matrix" {
		t.Fatalf("MembersChanged calls after member add = %v, want [ws-matrix]", lifecycle.projectIDs)
	}
	request := httptest.NewRequest(http.MethodPatch, "/api/workspaces/ws-matrix/settings", strings.NewReader(`{"followersCanReadFiles":true}`))
	response := memberRequest(f.server.Handler(), f.tokens["owner"], request)
	if response.Code != http.StatusOK {
		t.Fatalf("settings = %d %s, want 200", response.Code, response.Body.String())
	}
	settings, ok := f.identities.ProjectSettings("ws-matrix")
	if !ok || !settings.FollowersCanReadFiles {
		t.Fatalf("settings = %+v, %v; want followersCanReadFiles true", settings, ok)
	}
	if len(lifecycle.projectIDs) != 1 {
		t.Fatalf("settings change triggered MembersChanged: %v", lifecycle.projectIDs)
	}
	select {
	case change := <-changes:
		if !slices.Contains(change.ProjectIDs, "ws-matrix") {
			t.Fatalf("change = %+v, want project ws-matrix", change)
		}
	default:
		t.Fatal("member mutation emitted no identity change")
	}
	select {
	case change := <-changes:
		if !slices.Contains(change.ProjectIDs, "ws-matrix") {
			t.Fatalf("settings change = %+v, want project ws-matrix", change)
		}
	default:
		t.Fatal("settings mutation emitted no identity change")
	}
}

type memberLifecycleRecorder struct {
	projectIDs []string
	teamIDs    []string
}

func (*memberLifecycleRecorder) Created(_ context.Context, _ cursorstore.Workspace) error { return nil }
func (*memberLifecycleRecorder) Deleted(_ context.Context, _ cursorstore.Workspace) error { return nil }
func (*memberLifecycleRecorder) Retry(_ context.Context, _ cursorstore.Workspace) error   { return nil }
func (*memberLifecycleRecorder) Startup(context.Context) error                            { return nil }
func (*memberLifecycleRecorder) BeforeOpen(context.Context, string, string) (bool, error) {
	return true, nil
}
func (r *memberLifecycleRecorder) MembersChanged(projectID string) {
	r.projectIDs = append(r.projectIDs, projectID)
}
func (r *memberLifecycleRecorder) TeamMembersChanged(teamID string) {
	r.teamIDs = append(r.teamIDs, teamID)
}
