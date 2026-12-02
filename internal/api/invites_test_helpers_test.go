package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/identity"
)

type projectInviteInput struct {
	Email string
	Link  bool
}

type inviteRedemptionInput struct {
	UserToken string
	Token     string
}

type createdInvite struct {
	ID    string `json:"id"`
	Email string `json:"email"`
	Token string `json:"-"`
	Link  string `json:"link"`
}

func inviteUser(t *testing.T, fixture authzFixture, user identity.User) string {
	t.Helper()
	if err := fixture.identities.PutUser(user); err != nil {
		t.Fatal(err)
	}
	token, err := fixture.server.sessions.Create(t.Context(), user.ID)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func createProjectInvite(t *testing.T, fixture authzFixture, input projectInviteInput) createdInvite {
	t.Helper()
	body, err := json.Marshal(struct {
		Email string `json:"email,omitempty"`
		Role  string `json:"role"`
		Link  bool   `json:"link"`
	}{Email: input.Email, Role: "follower", Link: input.Link})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/workspaces/ws-matrix/invites", strings.NewReader(string(body)))
	response := serveAs(fixture.server.Handler(), fixture.tokens["owner"], request)
	if response.Code != http.StatusCreated {
		t.Fatalf("owner create project invite = %d %s, want 201", response.Code, response.Body.String())
	}
	var invite createdInvite
	if err := json.Unmarshal(response.Body.Bytes(), &invite); err != nil {
		t.Fatal(err)
	}
	if input.Link {
		start := strings.LastIndex(invite.Link, "/invite/")
		if start == -1 {
			t.Fatalf("created link invite URL = %q, want /invite/<token>", invite.Link)
		}
		invite.Token = invite.Link[start+len("/invite/"):]
	}
	return invite
}

func redeemProjectInvite(t *testing.T, fixture authzFixture, input inviteRedemptionInput) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(redeemInviteBody{Token: input.Token})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/invites/redeem", strings.NewReader(string(body)))
	return serveAs(fixture.server.Handler(), input.UserToken, request)
}
