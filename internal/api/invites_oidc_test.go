package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/auth"
	"github.com/DevNewbie1826/omo-webchat/internal/config"
	"github.com/DevNewbie1826/omo-webchat/internal/cursorstore"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
)

func beginInviteOIDCLogin(t *testing.T, h *oidcHarness, token string) oidcAttempt {
	t.Helper()
	login := h.do(httptest.NewRequest(http.MethodGet, "/api/auth/oidc/login?invite="+url.QueryEscape(token), nil))
	if login.Code != http.StatusFound {
		t.Fatalf("invite login = %d %s, want 302", login.Code, login.Body.String())
	}
	target, err := url.Parse(login.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	var txn *http.Cookie
	for _, cookie := range login.Result().Cookies() {
		if strings.HasPrefix(cookie.Name, "th_oidc_") {
			txn = cookie
		}
	}
	if txn == nil {
		t.Fatal("invite login did not set its transaction cookie")
	}
	return oidcAttempt{
		authorizeURL: target, txn: txn, state: target.Query().Get("state"), nonce: target.Query().Get("nonce"),
	}
}

func createOIDCProjectInvite(t *testing.T, h *oidcHarness, input projectInviteInput) createdInvite {
	t.Helper()
	if err := h.identities.PutUser(identity.User{ID: "owner", Admin: true}); err != nil {
		t.Fatal(err)
	}
	if err := h.server.cursors.SaveWorkspace(cursorstore.Workspace{ID: "ws-invite", Name: "Invite", Path: h.cfg.Root}); err != nil {
		t.Fatal(err)
	}
	ownerToken, err := h.sessions.Create(t.Context(), "owner")
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(struct {
		Email string `json:"email,omitempty"`
		Role  string `json:"role"`
		Link  bool   `json:"link"`
	}{Email: input.Email, Role: "follower", Link: input.Link})
	if err != nil {
		t.Fatal(err)
	}
	createRequest := httptest.NewRequest(http.MethodPost, "/api/workspaces/ws-invite/invites",
		strings.NewReader(string(body)))
	createRequest.AddCookie(&http.Cookie{Name: auth.CookieName, Value: ownerToken})
	created := h.do(createRequest)
	if created.Code != http.StatusCreated {
		t.Fatalf("owner create link invite = %d %s, want 201", created.Code, created.Body.String())
	}
	var invite createdInvite
	if err := json.Unmarshal(created.Body.Bytes(), &invite); err != nil {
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

func TestOIDCInviteLinkAdmitsNewUserAndGrantsProjectAccess(t *testing.T) {
	h := newOIDCHarness(t, oidcHarnessOptions{registration: config.RegistrationInvite})
	invite := createOIDCProjectInvite(t, h, projectInviteInput{Link: true})
	attempt := beginInviteOIDCLogin(t, h, invite.Token)
	callback := h.callback(h.authorize(attempt, "bob-sub"), attempt.txn)
	if callback.Code != http.StatusOK {
		t.Fatalf("callback for invited user = %d Location %q, want 200", callback.Code, callback.Header().Get("Location"))
	}
	link, ok := h.identities.Identity(h.cfg.OIDCIssuer, "bob-sub")
	if !ok {
		t.Fatal("valid invite did not link the new user's identity")
	}
	if role := h.server.authorizer.ProjectRole(link.UserID, "ws-invite"); role != identity.RoleFollower {
		t.Fatalf("new user's project role = %s, want follower", role)
	}
	replay := beginInviteOIDCLogin(t, h, invite.Token)
	replayedCallback := h.callback(h.authorize(replay, "bob-sub"), replay.txn)
	if replayedCallback.Code != http.StatusOK || !strings.Contains(replayedCallback.Body.String(), "invite_error=expired") {
		t.Fatalf("replayed invite sign-in = %d %s, want successful login with expired banner code", replayedCallback.Code, replayedCallback.Body.String())
	}
	if sessionCookieOf(replayedCallback) == nil {
		t.Fatal("invite redemption failure after sign-in removed the authenticated session")
	}
	if strings.Contains(h.logs.String(), invite.Token) {
		t.Fatal("OIDC logs contain the invite token")
	}
}

func TestOIDCVerifiedEmailInviteAdmitsMatchingNewUser(t *testing.T) {
	h := newOIDCHarness(t, oidcHarnessOptions{registration: config.RegistrationInvite})
	createOIDCProjectInvite(t, h, projectInviteInput{Email: "BOB@EXAMPLE.COM"})

	attempt := h.beginLogin("/")
	callback := h.callback(h.authorize(attempt, "bob-sub"), attempt.txn)
	if callback.Code != http.StatusOK {
		t.Fatalf("callback for email-invited user = %d Location %q, want 200", callback.Code, callback.Header().Get("Location"))
	}
	link, ok := h.identities.Identity(h.cfg.OIDCIssuer, "bob-sub")
	if !ok {
		t.Fatal("verified email invite did not admit the new user's identity")
	}
	session := sessionCookieOf(callback)
	if session == nil {
		t.Fatal("email-invited sign-in set no authenticated session")
	}
	pendingRequest := httptest.NewRequest(http.MethodGet, "/api/invites", nil)
	pendingRequest.AddCookie(session)
	pending := h.do(pendingRequest)
	if pending.Code != http.StatusOK {
		t.Fatalf("new user's pending invites = %d %s, want 200", pending.Code, pending.Body.String())
	}
	var invites []struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(pending.Body.Bytes(), &invites); err != nil || len(invites) != 1 {
		t.Fatalf("new user's pending invites = %+v, decode error = %v", invites, err)
	}
	accept := httptest.NewRequest(http.MethodPost, "/api/invites/"+invites[0].ID+"/accept", nil)
	accept.AddCookie(session)
	accepted := h.do(accept)
	if accepted.Code != http.StatusOK {
		t.Fatalf("new user's email invite acceptance = %d %s, want 200", accepted.Code, accepted.Body.String())
	}
	if role := h.server.authorizer.ProjectRole(link.UserID, "ws-invite"); role != identity.RoleFollower {
		t.Fatalf("new user's project role = %s, want follower", role)
	}
}

func TestOIDCInviteRegistrationRejectsUnverifiedMatchingEmail(t *testing.T) {
	h := newOIDCHarness(t, oidcHarnessOptions{registration: config.RegistrationInvite})
	createOIDCProjectInvite(t, h, projectInviteInput{Email: "root@example.com"})

	attempt := h.beginLogin("/")
	requireLoginError(t, h.callback(h.authorize(attempt, "unverified-sub"), attempt.txn), "not_invited")
	if _, ok := h.identities.Identity(h.cfg.OIDCIssuer, "unverified-sub"); ok {
		t.Fatal("unverified matching email created an identity")
	}
	pending := h.identities.InvitesForTarget(identity.InviteKindProject, "ws-invite", h.clock.Now())
	if len(pending) != 1 || pending[0].Email != "root@example.com" {
		t.Fatalf("unverified matching email changed the invite: %+v", pending)
	}
}

func TestOIDCInviteRegistrationRejectsUnknownLink(t *testing.T) {
	h := newOIDCHarness(t, oidcHarnessOptions{registration: config.RegistrationInvite})
	attempt := beginInviteOIDCLogin(t, h, strings.Repeat("A", 43))
	callback := h.callback(h.authorize(attempt, "bob-sub"), attempt.txn)
	if callback.Code != http.StatusSeeOther || callback.Header().Get("Location") != "/login?error=not_invited" {
		t.Fatalf("callback with unknown invite = %d Location %q, want 303 not_invited", callback.Code, callback.Header().Get("Location"))
	}
	if _, ok := h.identities.Identity(h.cfg.OIDCIssuer, "bob-sub"); ok {
		t.Fatal("unknown invite linked a new user's identity")
	}
}
