package wsbridge

import (
	"testing"

	"github.com/lxzan/gws"

	"github.com/DevNewbie1826/omo-webchat/internal/identity"
)

type teamRevocationFixture struct {
	h          *authzHarness
	identities *identity.Store
	teamID     string
	conn       *gws.Conn
	frames     *collector
}

func newTeamRevocationFixture(t *testing.T, memberID string) teamRevocationFixture {
	t.Helper()
	ids := newIdentityStore(t)
	if err := ids.PutUser(identity.User{ID: memberID, DisplayName: memberID}); err != nil {
		t.Fatal(err)
	}
	team, err := ids.CreateTeam("editor", "Revocation test")
	if err != nil {
		t.Fatal(err)
	}
	if err := ids.MutateTeam(identity.TeamMutation{
		Kind: identity.AddTeamMember, ActorID: "editor", TeamID: team.ID,
		UserID: memberID, Role: identity.TeamMember,
	}); err != nil {
		t.Fatal(err)
	}
	if err := ids.PutGrant(identity.Grant{
		ProjectID: "ws-a", Principal: "team:" + team.ID, Role: identity.RoleEditor,
	}); err != nil {
		t.Fatal(err)
	}
	h := startAuthzHarness(t, identityAccess(ids))
	token, err := h.sessions.Create(t.Context(), memberID)
	if err != nil {
		t.Fatal(err)
	}
	h.tokens[memberID] = token
	conn, frames := h.attach(memberID, "ws-a", "chat-a")
	return teamRevocationFixture{h: h, identities: ids, teamID: team.ID, conn: conn, frames: frames}
}

func assertOneTeamRevocation(t *testing.T, fixture teamRevocationFixture, label string) {
	t.Helper()
	awaitFrame(t, fixture.frames, label, isErrorCode("access_revoked"))
	if err := fixture.identities.PutUser(identity.User{ID: "unrelated", DisplayName: label}); err != nil {
		t.Fatal(err)
	}
	fence(t, fixture.conn, fixture.frames, label+" duplicate check")

	count := 0
	for _, frame := range receivedFrames(t, fixture.frames) {
		if isErrorCode("access_revoked")(frame) {
			count++
			if frame["sessionId"] != "chat-a" {
				t.Fatalf("%s revocation lost its chat: %v", label, frame)
			}
		}
	}
	if count != 1 {
		t.Fatalf("%s emitted %d access_revoked frames, want exactly one", label, count)
	}
}

func TestRevocationFanoutTeamMemberRemovalRevokesOpenSocketOnce(t *testing.T) {
	fixture := newTeamRevocationFixture(t, "team-member")

	if err := fixture.identities.MutateTeam(identity.TeamMutation{
		Kind: identity.RemoveTeamMember, ActorID: "editor", TeamID: fixture.teamID, UserID: "team-member",
	}); err != nil {
		t.Fatal(err)
	}

	assertOneTeamRevocation(t, fixture, "team member removal")
}

func TestRevocationFanoutTeamDeletionRevokesOpenSocketOnce(t *testing.T) {
	fixture := newTeamRevocationFixture(t, "team-member")

	if err := fixture.identities.DeleteTeam("editor", fixture.teamID); err != nil {
		t.Fatal(err)
	}

	assertOneTeamRevocation(t, fixture, "team deletion")
}
