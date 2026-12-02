package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/identity"
)

func TestOwnerRevokesLinkAndRedemptionReturnsGone(t *testing.T) {
	fixture := newAuthzFixture(t)
	recipient := inviteUser(t, fixture, identity.User{ID: "recipient", Email: "recipient@example.com", EmailVerified: true})
	invite := createProjectInvite(t, fixture, projectInviteInput{Link: true})

	revoked := serveAs(fixture.server.Handler(), fixture.tokens["owner"],
		httptest.NewRequest(http.MethodDelete, "/api/workspaces/ws-matrix/invites/"+invite.ID, nil))
	if revoked.Code != http.StatusNoContent {
		t.Fatalf("owner revoke invite = %d %s, want 204", revoked.Code, revoked.Body.String())
	}
	listed := serveAs(fixture.server.Handler(), fixture.tokens["owner"],
		httptest.NewRequest(http.MethodGet, "/api/workspaces/ws-matrix/invites", nil))
	var active []identity.Invite
	if err := json.Unmarshal(listed.Body.Bytes(), &active); err != nil {
		t.Fatal(err)
	}
	if listed.Code != http.StatusOK || len(active) != 0 {
		t.Fatalf("owner pending invites = %d %+v, want 200 and none", listed.Code, active)
	}
	redeemed := redeemProjectInvite(t, fixture, inviteRedemptionInput{UserToken: recipient, Token: invite.Token})
	if redeemed.Code != http.StatusGone {
		t.Fatalf("revoked link redemption = %d %s, want 410", redeemed.Code, redeemed.Body.String())
	}
}

func TestVerifiedUserCanDeclineEmailInviteOnce(t *testing.T) {
	fixture := newAuthzFixture(t)
	recipient := inviteUser(t, fixture, identity.User{ID: "recipient", Email: "recipient@example.com", EmailVerified: true})
	invite := createProjectInvite(t, fixture, projectInviteInput{Email: "recipient@example.com"})

	declined := serveAs(fixture.server.Handler(), recipient,
		httptest.NewRequest(http.MethodPost, "/api/invites/"+invite.ID+"/decline", nil))
	if declined.Code != http.StatusNoContent {
		t.Fatalf("email invite decline = %d %s, want 204", declined.Code, declined.Body.String())
	}
	replay := serveAs(fixture.server.Handler(), recipient,
		httptest.NewRequest(http.MethodPost, "/api/invites/"+invite.ID+"/decline", nil))
	if replay.Code != http.StatusGone {
		t.Fatalf("replayed decline = %d %s, want 410", replay.Code, replay.Body.String())
	}
}
