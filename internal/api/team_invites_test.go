package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/identity"
)

func TestTeamInviteAcceptedOnceAndAddsInvitedRole(t *testing.T) {
	f := newAuthzFixture(t)
	if err := f.identities.PutUser(identity.User{ID: "member", Email: "member@example.com", EmailVerified: true}); err != nil {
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
	invite := teamCall(handler, teamCallInput{token: f.tokens["owner"], method: http.MethodPost, path: "/api/teams/" + team + "/invites", body: `{"email":"member@example.com","role":"manager","link":false}`})
	if invite.Code != http.StatusCreated {
		t.Fatalf("create team invite = %d %s, want 201", invite.Code, invite.Body.String())
	}
	if got := responseString(t, invite, "role"); got != string(identity.TeamManager) {
		t.Fatalf("team invite role = %q, want manager", got)
	}
	inviteID := responseString(t, invite, "id")
	accepted := teamCall(handler, teamCallInput{token: memberToken, method: http.MethodPost, path: "/api/invites/" + inviteID + "/accept"})
	if accepted.Code != http.StatusOK {
		t.Fatalf("accept team invite = %d %s, want 200", accepted.Code, accepted.Body.String())
	}
	members := teamCall(handler, teamCallInput{token: f.tokens["owner"], method: http.MethodGet, path: "/api/teams/" + team + "/members"})
	if members.Code != http.StatusOK {
		t.Fatalf("team members after acceptance = %d %s, want manager", members.Code, members.Body.String())
	}
	assertTeamRole(t, members, teamRoleExpectation{userID: "member", role: identity.TeamManager})
	replayed := teamCall(handler, teamCallInput{token: memberToken, method: http.MethodPost, path: "/api/invites/" + inviteID + "/accept"})
	if replayed.Code != http.StatusGone {
		t.Fatalf("replayed team invite = %d %s, want 410", replayed.Code, replayed.Body.String())
	}
}

type teamInviteSetup struct {
	fixture     authzFixture
	handler     http.Handler
	teamID      string
	memberToken string
}

func newTeamInviteSetup(t *testing.T) teamInviteSetup {
	t.Helper()
	fixture := newAuthzFixture(t)
	if err := fixture.identities.PutUser(identity.User{ID: "member", Email: "member@example.com", EmailVerified: true}); err != nil {
		t.Fatal(err)
	}
	memberToken, err := fixture.server.sessions.Create(t.Context(), "member")
	if err != nil {
		t.Fatal(err)
	}
	handler := fixture.server.Handler()
	created := teamCall(handler, teamCallInput{
		token: fixture.tokens["owner"], method: http.MethodPost, path: "/api/teams", body: `{"name":"Platform"}`,
	})
	if created.Code != http.StatusCreated {
		t.Fatalf("create team = %d %s, want 201", created.Code, created.Body.String())
	}
	return teamInviteSetup{fixture: fixture, handler: handler, teamID: teamID(t, created), memberToken: memberToken}
}

func (setup teamInviteSetup) invite(body string) *httptest.ResponseRecorder {
	return teamCall(setup.handler, teamCallInput{
		token: setup.fixture.tokens["owner"], method: http.MethodPost,
		path: "/api/teams/" + setup.teamID + "/invites", body: body,
	})
}

func TestAcceptingTeamMemberInviteDoesNotDowngradeManager(t *testing.T) {
	setup := newTeamInviteSetup(t)
	if added := teamCall(setup.handler, teamCallInput{
		token: setup.fixture.tokens["owner"], method: http.MethodPost,
		path: "/api/teams/" + setup.teamID + "/members/member", body: `{"role":"manager"}`,
	}); added.Code != http.StatusCreated {
		t.Fatalf("add manager = %d %s, want 201", added.Code, added.Body.String())
	}
	invite := setup.invite(`{"email":"member@example.com","role":"member","link":false}`)
	if invite.Code != http.StatusCreated {
		t.Fatalf("create member invite = %d %s, want 201", invite.Code, invite.Body.String())
	}
	inviteID := responseString(t, invite, "id")
	accepted := teamCall(setup.handler, teamCallInput{
		token: setup.memberToken, method: http.MethodPost, path: "/api/invites/" + inviteID + "/accept",
	})
	if accepted.Code != http.StatusOK {
		t.Fatalf("accept member invite = %d %s, want 200", accepted.Code, accepted.Body.String())
	}
	members := teamCall(setup.handler, teamCallInput{
		token: setup.fixture.tokens["owner"], method: http.MethodGet,
		path: "/api/teams/" + setup.teamID + "/members",
	})
	assertTeamRole(t, members, teamRoleExpectation{userID: "member", role: identity.TeamManager})
}

func TestRevokedTeamInviteCannotBeAccepted(t *testing.T) {
	setup := newTeamInviteSetup(t)
	invite := setup.invite(`{"email":"member@example.com","role":"member","link":false}`)
	if invite.Code != http.StatusCreated {
		t.Fatalf("create team invite = %d %s, want 201", invite.Code, invite.Body.String())
	}
	inviteID := responseString(t, invite, "id")
	revoked := teamCall(setup.handler, teamCallInput{
		token: setup.fixture.tokens["owner"], method: http.MethodDelete,
		path: "/api/teams/" + setup.teamID + "/invites/" + inviteID,
	})
	if revoked.Code != http.StatusNoContent {
		t.Fatalf("revoke team invite = %d %s, want 204", revoked.Code, revoked.Body.String())
	}
	accepted := teamCall(setup.handler, teamCallInput{
		token: setup.memberToken, method: http.MethodPost, path: "/api/invites/" + inviteID + "/accept",
	})
	if accepted.Code != http.StatusGone {
		t.Fatalf("accept revoked invite = %d %s, want 410", accepted.Code, accepted.Body.String())
	}
}

func TestExpiredTeamInviteCannotBeAccepted(t *testing.T) {
	setup := newTeamInviteSetup(t)
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	setup.fixture.server.now = func() time.Time { return now }
	invite := setup.invite(`{"email":"member@example.com","role":"member","link":false,"expiresInDays":1}`)
	if invite.Code != http.StatusCreated {
		t.Fatalf("create expiring team invite = %d %s, want 201", invite.Code, invite.Body.String())
	}
	inviteID := responseString(t, invite, "id")
	now = now.Add(24 * time.Hour)
	accepted := teamCall(setup.handler, teamCallInput{
		token: setup.memberToken, method: http.MethodPost, path: "/api/invites/" + inviteID + "/accept",
	})
	if accepted.Code != http.StatusGone {
		t.Fatalf("accept expired invite = %d %s, want 410", accepted.Code, accepted.Body.String())
	}
}
