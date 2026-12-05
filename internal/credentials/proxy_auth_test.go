package credentials

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/identity"
)

func TestProxyReturnsUnauthorizedForRevokedAndDisabledPlaceholders(t *testing.T) {
	identities := credentialTestIdentities(t)
	store, err := Open(t.TempDir(), identities)
	if err != nil {
		t.Fatal(err)
	}
	credential := testCredential("upstream-secret")
	if err := store.Set(context.Background(), credential); err != nil {
		t.Fatal(err)
	}
	proxy, err := NewProxy(store, "http://127.0.0.1:8080")
	if err != nil {
		t.Fatal(err)
	}

	token, err := store.IssuePlaceholder("alice", credential.Provider)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.RevokePlaceholder("alice", credential.Provider); err != nil {
		t.Fatal(err)
	}
	if got := proxyStatus(proxy, credential, token); got != http.StatusUnauthorized {
		t.Fatalf("revoked placeholder status = %d, want 401", got)
	}

	token, err = store.IssuePlaceholder("alice", credential.Provider)
	if err != nil {
		t.Fatal(err)
	}
	if err := identities.PutUser(identity.User{ID: "alice", Disabled: true}); err != nil {
		t.Fatal(err)
	}
	if got := proxyStatus(proxy, credential, token); got != http.StatusUnauthorized {
		t.Fatalf("disabled-user placeholder status = %d, want 401", got)
	}
}

func proxyStatus(proxy *Proxy, credential Credential, token PlaceholderToken) int {
	request := httptest.NewRequest(http.MethodGet, "/shared/"+string(credential.Provider)+"/v1/models", nil)
	request.RemoteAddr = "127.0.0.1:41000"
	if credential.AuthHeader == "Authorization" {
		request.Header.Set(credential.AuthHeader, "Bearer "+token.Value())
	} else {
		request.Header.Set(credential.AuthHeader, token.Value())
	}
	response := httptest.NewRecorder()
	proxy.ServeHTTP(response, request)
	return response.Code
}
