package api

import (
	"bytes"
	"net/http"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/identity"
)

func TestTeamOwnerMustTransferBeforeLeaving(t *testing.T) {
	f := newAuthzFixture(t)
	if err := f.identities.PutUser(identity.User{ID: "manager"}); err != nil {
		t.Fatal(err)
	}
	managerToken, err := f.server.sessions.Create(t.Context(), "manager")
	if err != nil {
		t.Fatal(err)
	}
	handler := f.server.Handler()
	created := teamCall(handler, teamCallInput{token: f.tokens["owner"], method: http.MethodPost, path: "/api/teams", body: `{"name":"Platform"}`})
	if created.Code != http.StatusCreated {
		t.Fatalf("create team = %d %s, want 201", created.Code, created.Body.String())
	}
	team := teamID(t, created)
	if added := teamCall(handler, teamCallInput{token: f.tokens["owner"], method: http.MethodPost, path: "/api/teams/" + team + "/members/manager", body: `{"role":"member"}`}); added.Code != http.StatusCreated {
		t.Fatalf("add member = %d %s, want 201", added.Code, added.Body.String())
	}
	if promoted := teamCall(handler, teamCallInput{token: f.tokens["owner"], method: http.MethodPatch, path: "/api/teams/" + team + "/members/manager", body: `{"role":"manager"}`}); promoted.Code != http.StatusOK {
		t.Fatalf("promote member = %d %s, want 200", promoted.Code, promoted.Body.String())
	}
	if renamed := teamCall(handler, teamCallInput{token: managerToken, method: http.MethodPatch, path: "/api/teams/" + team, body: `{"name":"Core"}`}); renamed.Code != http.StatusForbidden {
		t.Fatalf("manager rename = %d %s, want 403", renamed.Code, renamed.Body.String())
	}
	if deleted := teamCall(handler, teamCallInput{token: managerToken, method: http.MethodDelete, path: "/api/teams/" + team}); deleted.Code != http.StatusForbidden {
		t.Fatalf("manager delete = %d %s, want 403", deleted.Code, deleted.Body.String())
	}
	if createdInvite := teamCall(handler, teamCallInput{token: managerToken, method: http.MethodPost, path: "/api/teams/" + team + "/invites", body: `{"email":"next@example.com","role":"manager","link":false}`}); createdInvite.Code != http.StatusCreated {
		t.Fatalf("manager creates team invite = %d %s, want 201", createdInvite.Code, createdInvite.Body.String())
	}
	if left := teamCall(handler, teamCallInput{token: f.tokens["owner"], method: http.MethodDelete, path: "/api/teams/" + team + "/members/me"}); left.Code != http.StatusConflict || !bytes.Contains(left.Body.Bytes(), []byte(`"last_owner"`)) {
		t.Fatalf("owner leave without transfer = %d %s, want 409 last_owner", left.Code, left.Body.String())
	}
	left := teamCall(handler, teamCallInput{token: f.tokens["owner"], method: http.MethodDelete, path: "/api/teams/" + team + "/members/me", body: `{"transferTo":"manager"}`})
	if left.Code != http.StatusNoContent {
		t.Fatalf("owner leave with transfer = %d %s, want 204", left.Code, left.Body.String())
	}
	teamState, ok := f.identities.Team(team)
	if !ok || teamState.OwnerID != "manager" {
		t.Fatalf("team after transfer = %+v, exists %t, want manager owner", teamState, ok)
	}
	if got := teamCall(handler, teamCallInput{token: managerToken, method: http.MethodGet, path: "/api/teams/" + team + "/members"}); got.Code != http.StatusOK {
		t.Fatalf("new owner member list = %d %s, want 200", got.Code, got.Body.String())
	}
}

func TestTeamMemberCanLeave(t *testing.T) {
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
	team := teamID(t, created)
	added := teamCall(handler, teamCallInput{token: f.tokens["owner"], method: http.MethodPost, path: "/api/teams/" + team + "/members/member", body: `{"role":"member"}`})
	if added.Code != http.StatusCreated {
		t.Fatalf("add team member = %d %s, want 201", added.Code, added.Body.String())
	}
	left := teamCall(handler, teamCallInput{token: memberToken, method: http.MethodDelete, path: "/api/teams/" + team + "/members/me"})
	if left.Code != http.StatusNoContent {
		t.Fatalf("member leave = %d %s, want 204", left.Code, left.Body.String())
	}
	if got := teamCall(handler, teamCallInput{token: memberToken, method: http.MethodGet, path: "/api/teams"}); got.Code != http.StatusOK || bytes.Contains(got.Body.Bytes(), []byte(team)) {
		t.Fatalf("team list after leave = %d %s, want no team", got.Code, got.Body.String())
	}
}
