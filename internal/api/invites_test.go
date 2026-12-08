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

func TestProjectOwnerCreatesEmailInviteVisibleOnlyToVerifiedEmailUser(t *testing.T) {
	fixture := newAuthzFixture(t)
	verified := inviteUser(t, fixture, identity.User{ID: "verified", Email: "invitee@example.com", EmailVerified: true})
	unverified := inviteUser(t, fixture, identity.User{ID: "unverified", Email: "Invitee@Example.com"})

	invite := createProjectInvite(t, fixture, projectInviteInput{Email: "Invitee@Example.com"})
	if invite.ID == "" || invite.Email != "invitee@example.com" {
		t.Fatalf("created invite = %+v, want an ID and normalized email", invite)
	}

	list := func(token string) []struct {
		ID string `json:"id"`
	} {
		t.Helper()
		response := serveAs(fixture.server.Handler(), token,
			httptest.NewRequest(http.MethodGet, "/api/invites", nil))
		if response.Code != http.StatusOK {
			t.Fatalf("GET /api/invites = %d %s, want 200", response.Code, response.Body.String())
		}
		var invites []struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &invites); err != nil {
			t.Fatal(err)
		}
		return invites
	}

	visible := list(verified)
	if len(visible) != 1 || visible[0].ID != invite.ID {
		t.Fatalf("verified email invite list = %+v, want invite %q", visible, invite.ID)
	}
	if got := list(unverified); len(got) != 0 {
		t.Fatalf("unverified email invite list = %+v, want empty", got)
	}
	accept := serveAs(fixture.server.Handler(), unverified,
		httptest.NewRequest(http.MethodPost, "/api/invites/"+invite.ID+"/accept", nil))
	if accept.Code != http.StatusForbidden {
		t.Fatalf("unverified email invite acceptance = %d %s, want 403", accept.Code, accept.Body.String())
	}
	if err := fixture.identities.PutGrant(identity.Grant{
		ProjectID: "ws-matrix", Principal: "user:verified", Role: identity.RoleEditor,
	}); err != nil {
		t.Fatal(err)
	}
	accepted := serveAs(fixture.server.Handler(), verified,
		httptest.NewRequest(http.MethodPost, "/api/invites/"+invite.ID+"/accept", nil))
	if accepted.Code != http.StatusOK || !bytes.Contains(accepted.Body.Bytes(), []byte(`"role":"editor"`)) {
		t.Fatalf("verified email invite acceptance = %d %s, want 200 and unchanged editor role", accepted.Code, accepted.Body.String())
	}
	replay := serveAs(fixture.server.Handler(), verified,
		httptest.NewRequest(http.MethodPost, "/api/invites/"+invite.ID+"/accept", nil))
	if replay.Code != http.StatusGone {
		t.Fatalf("replayed email invite acceptance = %d %s, want 410", replay.Code, replay.Body.String())
	}
}

func TestProjectOwnerInviteRejectsMalformedRequests(t *testing.T) {
	fixture := newAuthzFixture(t)
	for _, body := range []string{
		`{"role":"owner","link":true}`,
		`{"role":"follower"}`,
		`{"email":"not-an-email","role":"follower","link":false}`,
		`{"email":"valid@example.com","role":"follower","link":false,"expiresInDays":0}`,
		`{"email":"valid@example.com","role":"follower","link":false,"expiresInDays":31}`,
		`{"role":"follower","link":false}`,
	} {
		response := serveAs(fixture.server.Handler(), fixture.tokens["owner"],
			httptest.NewRequest(http.MethodPost, "/api/workspaces/ws-matrix/invites", strings.NewReader(body)))
		var result struct {
			Code string `json:"code"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if response.Code != http.StatusBadRequest || result.Code != "malformed_input" {
			t.Errorf("create invite body %s = %d %s, want 400 malformed_input", body, response.Code, response.Body.String())
		}
	}
}
