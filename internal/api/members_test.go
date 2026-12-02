package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/auth"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
)

func memberRequest(handler http.Handler, token string, request *http.Request) *httptest.ResponseRecorder {
	if token != "" {
		request.AddCookie(&http.Cookie{Name: auth.CookieName, Value: token})
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

type memberErrorExpectation struct {
	status int
	code   string
}

func assertMemberError(t *testing.T, response *httptest.ResponseRecorder, want memberErrorExpectation) {
	t.Helper()
	var got struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil {
		t.Fatalf("error response %d body %q: %v", response.Code, response.Body.String(), err)
	}
	if response.Code != want.status || got.Code != want.code {
		t.Fatalf("response = %d code %q, want %d code %q", response.Code, got.Code, want.status, want.code)
	}
}

func TestProjectMembersAddChangeRemoveAndTransfer(t *testing.T) {
	f := newAuthzFixture(t)
	for _, user := range []identity.User{
		{ID: "email-editor", DisplayName: "Email Editor", Email: "editor@example.com", EmailVerified: true},
		{ID: "unverified", Email: "unverified@example.com", EmailVerified: false},
		{ID: "verified", Email: "shared@example.com", EmailVerified: true},
	} {
		if err := f.identities.PutUser(user); err != nil {
			t.Fatal(err)
		}
	}
	handler := f.server.Handler()
	target := "/api/workspaces/ws-matrix"

	added := memberRequest(handler, f.tokens["owner"], httptest.NewRequest(http.MethodPost, target+"/members", strings.NewReader(`{"email":"EDITOR@EXAMPLE.COM","role":"editor"}`)))
	if added.Code != http.StatusCreated {
		t.Fatalf("add member = %d %s, want 201", added.Code, added.Body.String())
	}
	unknown := memberRequest(handler, f.tokens["owner"], httptest.NewRequest(http.MethodPost, target+"/members", strings.NewReader(`{"email":"unknown@example.com","role":"follower"}`)))
	if unknown.Code != http.StatusNotFound {
		t.Fatalf("unknown verified email = %d %s, want 404", unknown.Code, unknown.Body.String())
	}
	unverified := memberRequest(handler, f.tokens["owner"], httptest.NewRequest(http.MethodPost, target+"/members", strings.NewReader(`{"email":"unverified@example.com","role":"follower"}`)))
	if unverified.Code != http.StatusNotFound {
		t.Fatalf("unverified email = %d %s, want 404", unverified.Code, unverified.Body.String())
	}
	verified := memberRequest(handler, f.tokens["owner"], httptest.NewRequest(http.MethodPost, target+"/members", strings.NewReader(`{"email":"shared@example.com","role":"follower"}`)))
	if verified.Code != http.StatusCreated || !bytes.Contains(verified.Body.Bytes(), []byte(`"principal":"user:verified"`)) {
		t.Fatalf("verified email lookup = %d %s, want user:verified", verified.Code, verified.Body.String())
	}
	duplicate := memberRequest(handler, f.tokens["owner"], httptest.NewRequest(http.MethodPost, target+"/members", strings.NewReader(`{"userId":"verified","role":"editor"}`)))
	assertMemberError(t, duplicate, memberErrorExpectation{status: http.StatusConflict, code: "already_member"})

	changed := memberRequest(handler, f.tokens["owner"], httptest.NewRequest(http.MethodPatch, target+"/members/user%3Aemail-editor", strings.NewReader(`{"role":"follower"}`)))
	if changed.Code != http.StatusOK {
		t.Fatalf("change role = %d %s, want 200", changed.Code, changed.Body.String())
	}
	listed := memberRequest(handler, f.tokens["follower"], httptest.NewRequest(http.MethodGet, target+"/members", nil))
	if listed.Code != http.StatusOK || !bytes.Contains(listed.Body.Bytes(), []byte(`"id":"email-editor"`)) {
		t.Fatalf("member list = %d %s, want direct email-editor", listed.Code, listed.Body.String())
	}
	removed := memberRequest(handler, f.tokens["owner"], httptest.NewRequest(http.MethodDelete, target+"/members/user%3Aemail-editor", nil))
	if removed.Code != http.StatusNoContent {
		t.Fatalf("remove member = %d %s, want 204", removed.Code, removed.Body.String())
	}
	stale := memberRequest(handler, f.tokens["owner"], httptest.NewRequest(http.MethodPatch, target+"/members/user%3Aemail-editor", strings.NewReader(`{"role":"editor"}`)))
	if stale.Code != http.StatusNotFound {
		t.Fatalf("role change for removed member = %d %s, want 404", stale.Code, stale.Body.String())
	}

	transferred := memberRequest(handler, f.tokens["owner"], httptest.NewRequest(http.MethodPost, target+"/owner", strings.NewReader(`{"userId":"email-editor","keepAs":"editor"}`)))
	if transferred.Code != http.StatusOK {
		t.Fatalf("transfer ownership = %d %s, want 200", transferred.Code, transferred.Body.String())
	}
	if role := f.server.authorizer.ProjectRole("email-editor", "ws-matrix"); role != identity.RoleOwner {
		t.Fatalf("new owner role = %s, want owner", role)
	}
}

func TestAdminWithDirectOwnerGrantAppliesKeepAs(t *testing.T) {
	f := newAuthzFixture(t)
	if err := f.identities.PutUser(identity.User{ID: "target"}); err != nil {
		t.Fatal(err)
	}
	if err := f.identities.PutGrant(identity.Grant{
		ProjectID: "ws-matrix", Principal: "user:admin", Role: identity.RoleOwner,
	}); err != nil {
		t.Fatal(err)
	}

	response := memberRequest(f.server.Handler(), f.tokens["admin"], httptest.NewRequest(
		http.MethodPost, "/api/workspaces/ws-matrix/owner",
		strings.NewReader(`{"userId":"target","keepAs":"editor"}`),
	))
	if response.Code != http.StatusOK {
		t.Fatalf("admin ownership transfer = %d %s, want 200", response.Code, response.Body.String())
	}
	if grant, ok := f.identities.Grant("ws-matrix", "user:admin"); !ok || grant.Role != identity.RoleEditor {
		t.Fatalf("admin direct grant = %+v, exists %v, want editor after keepAs", grant, ok)
	}
	if grant, ok := f.identities.Grant("ws-matrix", "user:target"); !ok || grant.Role != identity.RoleOwner {
		t.Fatalf("target grant = %+v, exists %v, want direct owner", grant, ok)
	}
}

func TestProjectMembersRejectMalformedInputAndUnauthorizedChanges(t *testing.T) {
	f := newAuthzFixture(t)
	handler := f.server.Handler()
	target := "/api/workspaces/ws-matrix"

	for _, test := range []struct {
		name  string
		token string
		path  string
		body  string
	}{
		{name: "invalid role", token: f.tokens["owner"], path: target + "/members", body: `{"userId":"editor","role":"admin"}`},
		{name: "empty user id", token: f.tokens["owner"], path: target + "/members", body: `{"userId":"","role":"editor"}`},
		{name: "malformed json", token: f.tokens["owner"], path: target + "/members", body: `{"userId":`},
		{name: "follower cannot manage members", token: f.tokens["follower"], path: target + "/members", body: `{"userId":"editor","role":"editor"}`},
		{name: "editor cannot manage members", token: f.tokens["editor"], path: target + "/members", body: `{"userId":"follower","role":"editor"}`},
	} {
		response := memberRequest(handler, test.token, httptest.NewRequest(http.MethodPost, test.path, strings.NewReader(test.body)))
		if test.name == "follower cannot manage members" || test.name == "editor cannot manage members" {
			if response.Code != http.StatusForbidden {
				t.Errorf("%s = %d %s, want 403", test.name, response.Code, response.Body.String())
			}
			continue
		}
		if response.Code != http.StatusBadRequest {
			t.Errorf("%s = %d %s, want 400", test.name, response.Code, response.Body.String())
		}
	}
}
