package credentials

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/identity"
)

func TestProxyInjectsProviderKeyAndCountsAuthorizedRequest(t *testing.T) {
	identities := credentialTestIdentities(t)
	store, err := Open(t.TempDir(), identities)
	if err != nil {
		t.Fatal(err)
	}
	credential := testCredential("upstream-secret")
	if err := store.Set(context.Background(), credential); err != nil {
		t.Fatal(err)
	}
	token, err := store.IssuePlaceholder("alice", credential.Provider)
	if err != nil {
		t.Fatal(err)
	}
	var forwarded http.Header
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		forwarded = r.Header.Clone()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer upstream.Close()
	credential.BaseURL = upstream.URL
	if err := store.Set(context.Background(), credential); err != nil {
		t.Fatal(err)
	}

	proxy, err := NewProxy(store, "http://127.0.0.1:8080")
	if err != nil {
		t.Fatal(err)
	}
	managedBaseURL, err := proxy.ManagedBaseURL("alice", credential.Provider)
	if err != nil {
		t.Fatal(err)
	}
	if managedBaseURL != "http://127.0.0.1:8080/shared/openai" {
		t.Fatalf("managed proxy base URL = %q", managedBaseURL)
	}
	request := httptest.NewRequest(http.MethodGet, "/shared/"+string(credential.Provider)+"/v1/models", nil)
	request.RemoteAddr = "127.0.0.1:43210"
	request.Header.Set(credential.AuthHeader, "Bearer "+token.Value())
	request.Header.Set("X-API-Key", "attacker-key")
	request.Header.Set("Connection", "X-Remove-Me")
	request.Header.Set("X-Remove-Me", "connection-token")
	response := httptest.NewRecorder()
	proxy.ServeHTTP(response, request)

	if response.Code != http.StatusNoContent {
		t.Fatalf("proxy status = %d, want 204: %s", response.Code, response.Body)
	}
	if got := forwarded.Get(credential.AuthHeader); got != "Bearer "+credential.APIKey {
		t.Fatalf("upstream auth header = %q, want configured API key", got)
	}
	for _, header := range []string{"X-API-Key", "X-Remove-Me", "Connection"} {
		if got := forwarded.Get(header); got != "" {
			t.Errorf("upstream received stripped header %s=%q", header, got)
		}
	}
	view, err := store.PublicView("alice", credential.Provider)
	if err != nil {
		t.Fatal(err)
	}
	if view.Usage != 1 {
		t.Fatalf("authorized usage = %d, want 1", view.Usage)
	}
}

func TestProxyRejectsUnknownPlaceholderAndAudienceNonmember(t *testing.T) {
	identities := credentialTestIdentities(t)
	store, err := Open(t.TempDir(), identities)
	if err != nil {
		t.Fatal(err)
	}
	credential := testCredential("upstream-secret")
	credential.Audience = Audience{TeamIDs: []string{"team-a"}}
	if err := store.Set(context.Background(), credential); err != nil {
		t.Fatal(err)
	}
	token, err := store.IssuePlaceholder("alice", credential.Provider)
	if err != nil {
		t.Fatal(err)
	}
	if err := identities.PutTeam(identity.Team{
		ID: "team-a", OwnerID: "bob", Members: map[string]identity.TeamRole{},
	}); err != nil {
		t.Fatal(err)
	}
	upstream := httptest.NewServer(http.NotFoundHandler())
	defer upstream.Close()
	credential.BaseURL = upstream.URL
	if err := store.Set(context.Background(), credential); err != nil {
		t.Fatal(err)
	}
	proxy, err := NewProxy(store, "http://127.0.0.1:8080")
	if err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		name   string
		token  string
		status int
	}{
		{name: "missing placeholder", status: http.StatusUnauthorized},
		{name: "invalid placeholder", token: "not-issued", status: http.StatusUnauthorized},
		{name: "audience nonmember", token: token.Value(), status: http.StatusForbidden},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, "/shared/"+string(credential.Provider)+"/v1/models", nil)
			request.RemoteAddr = "127.0.0.1:43210"
			if test.token != "" {
				request.Header.Set(credential.AuthHeader, "Bearer "+test.token)
			}
			response := httptest.NewRecorder()
			proxy.ServeHTTP(response, request)
			if response.Code != test.status {
				t.Fatalf("proxy status = %d, want %d: %s", response.Code, test.status, response.Body)
			}
		})
	}
	if err := identities.PutTeam(identity.Team{
		ID: "team-a", OwnerID: "alice", Members: map[string]identity.TeamRole{},
	}); err != nil {
		t.Fatal(err)
	}
	view, err := store.PublicView("alice", credential.Provider)
	if err != nil {
		t.Fatal(err)
	}
	if view.Usage != 0 {
		t.Fatalf("unauthorized and denied requests counted as %d, want 0", view.Usage)
	}
}

func TestProxyDoesNotFollowRedirectsOrExposeSecretsInErrors(t *testing.T) {
	identities := credentialTestIdentities(t)
	store, err := Open(t.TempDir(), identities)
	if err != nil {
		t.Fatal(err)
	}
	credential := testCredential("key-marker-never-in-error")
	redirect := httptest.NewServer(http.RedirectHandler("http://127.0.0.1:1/leak", http.StatusFound))
	defer redirect.Close()
	credential.BaseURL = redirect.URL
	if err := store.Set(context.Background(), credential); err != nil {
		t.Fatal(err)
	}
	token, err := store.IssuePlaceholder("alice", credential.Provider)
	if err != nil {
		t.Fatal(err)
	}
	proxy, err := NewProxy(store, "http://127.0.0.1:8080")
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/shared/"+string(credential.Provider)+"/v1/models", nil)
	request.RemoteAddr = "127.0.0.1:43210"
	request.Header.Set(credential.AuthHeader, "Bearer "+token.Value())
	response := httptest.NewRecorder()
	proxy.ServeHTTP(response, request)
	if response.Code != http.StatusFound {
		t.Fatalf("redirect response status = %d, want 302", response.Code)
	}
	if strings.Contains(response.Body.String(), credential.APIKey) || strings.Contains(response.Body.String(), token.Value()) {
		t.Fatalf("proxy error response exposed a secret: %s", response.Body)
	}
}

func testCredential(key string) Credential {
	return Credential{
		Provider:   ProviderID("openai"),
		APIKey:     key,
		BaseURL:    "https://api.example.test",
		AuthHeader: "Authorization",
		Audience:   Audience{All: true},
	}
}
