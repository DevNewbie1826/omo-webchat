package api

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/identity"
)

func TestTeamGrantAndMembershipRevocation(t *testing.T) {
	f := newAuthzFixture(t)
	for _, id := range []string{"member", "surviving-member"} {
		if err := f.identities.PutUser(identity.User{ID: id}); err != nil {
			t.Fatal(err)
		}
	}
	memberToken, err := f.server.sessions.Create(t.Context(), "member")
	if err != nil {
		t.Fatal(err)
	}
	handler := f.server.Handler()
	lifecycle := &memberLifecycleRecorder{}
	f.server.projectLifecycle = lifecycle
	created := teamCall(handler, teamCallInput{token: f.tokens["owner"], method: http.MethodPost, path: "/api/teams", body: `{"name":"Platform"}`})
	if created.Code != http.StatusCreated {
		t.Fatalf("create team = %d %s, want 201", created.Code, created.Body.String())
	}
	team := teamID(t, created)
	added := teamCall(handler, teamCallInput{token: f.tokens["owner"], method: http.MethodPost, path: "/api/teams/" + team + "/members/member", body: `{"role":"member"}`})
	if added.Code != http.StatusCreated {
		t.Fatalf("add team member = %d %s, want 201", added.Code, added.Body.String())
	}
	if addedSurvivor := teamCall(handler, teamCallInput{token: f.tokens["owner"], method: http.MethodPost, path: "/api/teams/" + team + "/members/surviving-member", body: `{"role":"member"}`}); addedSurvivor.Code != http.StatusCreated {
		t.Fatalf("add surviving team member = %d %s, want 201", addedSurvivor.Code, addedSurvivor.Body.String())
	}
	if len(lifecycle.teamIDs) != 3 || lifecycle.teamIDs[0] != team || lifecycle.teamIDs[1] != team || lifecycle.teamIDs[2] != team {
		t.Fatalf("team account hooks after create and adds = %v, want three events for %s", lifecycle.teamIDs, team)
	}
	grant := teamCall(handler, teamCallInput{token: f.tokens["owner"], method: http.MethodPost, path: "/api/workspaces/ws-matrix/teams", body: `{"teamId":"` + team + `","role":"editor"}`})
	if grant.Code != http.StatusCreated {
		t.Fatalf("grant team = %d %s, want 201", grant.Code, grant.Body.String())
	}
	if err := f.identities.PutGrant(identity.Grant{ProjectID: "ws-other", Principal: "team:" + team, Role: identity.RoleFollower}); err != nil {
		t.Fatal(err)
	}
	if role := f.server.authorizer.ProjectRole("member", "ws-matrix"); role != identity.RoleEditor {
		t.Fatalf("team member project role = %q, want editor", role)
	}
	projects := teamCall(handler, teamCallInput{token: memberToken, method: http.MethodGet, path: "/api/workspaces"})
	var workspaces []workspaceResponse
	if err := json.Unmarshal(projects.Body.Bytes(), &workspaces); err != nil {
		t.Fatalf("decode workspace list %q: %v", projects.Body.String(), err)
	}
	projectVisible := false
	for _, workspace := range workspaces {
		if workspace.ID == "ws-matrix" && workspace.Role == identity.RoleEditor.String() {
			projectVisible = true
		}
	}
	if projects.Code != http.StatusOK || !projectVisible {
		t.Fatalf("team member workspace list = %d %s, want ws-matrix editor", projects.Code, projects.Body.String())
	}

	changes := make(chan identity.Change, 1)
	cancel := f.identities.Subscribe(func(change identity.Change) { changes <- change })
	defer cancel()
	removed := teamCall(handler, teamCallInput{token: f.tokens["owner"], method: http.MethodDelete, path: "/api/teams/" + team + "/members/member"})
	if removed.Code != http.StatusNoContent {
		t.Fatalf("remove team member = %d %s, want 204", removed.Code, removed.Body.String())
	}
	if len(lifecycle.teamIDs) != 4 || lifecycle.teamIDs[3] != team {
		t.Fatalf("team account hooks after remove = %v, want team %s", lifecycle.teamIDs, team)
	}
	if role := f.server.authorizer.ProjectRole("member", "ws-matrix"); role != identity.RoleNone {
		t.Fatalf("removed team member project role = %q, want none", role)
	}
	if denied := teamCall(handler, teamCallInput{token: memberToken, method: http.MethodPost, path: "/api/teams/" + team + "/members/another", body: `{"role":"member"}`}); denied.Code != http.StatusForbidden {
		t.Fatalf("member manages membership = %d %s, want 403", denied.Code, denied.Body.String())
	}
	select {
	case change := <-changes:
		if !slices.Equal(change.ProjectIDs, []string{"ws-matrix", "ws-other"}) {
			t.Fatalf("membership change project IDs = %v, want both granted projects", change.ProjectIDs)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("membership change was not emitted")
	}
	cancel()
	if role := f.server.authorizer.ProjectRole("surviving-member", "ws-matrix"); role != identity.RoleEditor {
		t.Fatalf("team member project role = %q, want editor", role)
	}
	if got := teamCall(handler, teamCallInput{token: f.tokens["owner"], method: http.MethodDelete, path: "/api/teams/" + team}); got.Code != http.StatusNoContent {
		t.Fatalf("delete granted team = %d %s, want 204", got.Code, got.Body.String())
	}
	if len(lifecycle.teamIDs) != 5 || lifecycle.teamIDs[4] != team {
		t.Fatalf("team account hooks after delete = %v, want team %s", lifecycle.teamIDs, team)
	}
	if _, exists := f.identities.Grant("ws-matrix", "team:"+team); exists {
		t.Fatal("team deletion retained its project grant")
	}
	if role := f.server.authorizer.ProjectRole("surviving-member", "ws-matrix"); role != identity.RoleNone {
		t.Fatalf("deleted team member project role = %q, want none", role)
	}
}

func TestTeamGrantRejectsOwnerAndCallerOutsideTeam(t *testing.T) {
	f := newAuthzFixture(t)
	if err := f.identities.PutUser(identity.User{ID: "co-owner"}); err != nil {
		t.Fatal(err)
	}
	if err := f.identities.PutGrant(identity.Grant{ProjectID: "ws-matrix", Principal: "user:co-owner", Role: identity.RoleOwner}); err != nil {
		t.Fatal(err)
	}
	coOwnerToken, err := f.server.sessions.Create(t.Context(), "co-owner")
	if err != nil {
		t.Fatal(err)
	}
	handler := f.server.Handler()
	created := teamCall(handler, teamCallInput{token: f.tokens["owner"], method: http.MethodPost, path: "/api/teams", body: `{"name":"Platform"}`})
	if created.Code != http.StatusCreated {
		t.Fatalf("create team = %d %s, want 201", created.Code, created.Body.String())
	}
	team := teamID(t, created)
	body := `{"teamId":"` + team + `","role":"editor"}`
	if got := teamCall(handler, teamCallInput{token: coOwnerToken, method: http.MethodPost, path: "/api/workspaces/ws-matrix/teams", body: body}); got.Code != http.StatusForbidden {
		t.Fatalf("nonmember project owner team grant = %d %s, want 403", got.Code, got.Body.String())
	}
	if got := teamCall(handler, teamCallInput{token: f.tokens["owner"], method: http.MethodPost, path: "/api/workspaces/ws-matrix/teams", body: `{"teamId":"` + team + `","role":"owner"}`}); got.Code != http.StatusBadRequest {
		t.Fatalf("owner team grant = %d %s, want 400", got.Code, got.Body.String())
	}
	if got := teamCall(handler, teamCallInput{token: f.tokens["admin"], method: http.MethodPost, path: "/api/workspaces/ws-matrix/teams", body: body}); got.Code != http.StatusCreated {
		t.Fatalf("admin team grant = %d %s, want 201", got.Code, got.Body.String())
	}
}

func TestProjectOwnerCanChangeAndRemoveTeamGrant(t *testing.T) {
	f := newAuthzFixture(t)
	for _, id := range []string{"co-owner", "team-member"} {
		if err := f.identities.PutUser(identity.User{ID: id}); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.identities.PutGrant(identity.Grant{ProjectID: "ws-matrix", Principal: "user:co-owner", Role: identity.RoleOwner}); err != nil {
		t.Fatal(err)
	}
	coOwnerToken, err := f.server.sessions.Create(t.Context(), "co-owner")
	if err != nil {
		t.Fatal(err)
	}
	handler := f.server.Handler()
	created := teamCall(handler, teamCallInput{token: f.tokens["owner"], method: http.MethodPost, path: "/api/teams", body: `{"name":"Platform"}`})
	if created.Code != http.StatusCreated {
		t.Fatalf("create team = %d %s, want 201", created.Code, created.Body.String())
	}
	team := teamID(t, created)
	if addedMember := teamCall(handler, teamCallInput{token: f.tokens["owner"], method: http.MethodPost, path: "/api/teams/" + team + "/members/team-member", body: `{"role":"member"}`}); addedMember.Code != http.StatusCreated {
		t.Fatalf("add team member = %d %s, want 201", addedMember.Code, addedMember.Body.String())
	}
	added := teamCall(handler, teamCallInput{token: f.tokens["owner"], method: http.MethodPost, path: "/api/workspaces/ws-matrix/teams", body: `{"teamId":"` + team + `","role":"follower"}`})
	if added.Code != http.StatusCreated {
		t.Fatalf("add team grant = %d %s, want 201", added.Code, added.Body.String())
	}
	changed := teamCall(handler, teamCallInput{token: coOwnerToken, method: http.MethodPatch, path: "/api/workspaces/ws-matrix/teams/" + team, body: `{"role":"editor"}`})
	if changed.Code != http.StatusOK {
		t.Fatalf("nonmember project owner changes team grant = %d %s, want 200", changed.Code, changed.Body.String())
	}
	if role := f.server.authorizer.ProjectRole("team-member", "ws-matrix"); role != identity.RoleEditor {
		t.Fatalf("team role after project owner changes grant = %q, want editor", role)
	}
	removed := teamCall(handler, teamCallInput{token: coOwnerToken, method: http.MethodDelete, path: "/api/workspaces/ws-matrix/teams/" + team})
	if removed.Code != http.StatusNoContent {
		t.Fatalf("nonmember project owner removes team grant = %d %s, want 204", removed.Code, removed.Body.String())
	}
	if role := f.server.authorizer.ProjectRole("team-member", "ws-matrix"); role != identity.RoleNone {
		t.Fatalf("team role after grant removal = %q, want none", role)
	}
}
