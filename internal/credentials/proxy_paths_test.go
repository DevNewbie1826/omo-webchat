package credentials

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestProxyUsesOnlyConfiguredOriginAndRejectsUnsafeRequests(t *testing.T) {
	identities := credentialTestIdentities(t)
	store, err := Open(t.TempDir(), identities)
	if err != nil {
		t.Fatal(err)
	}
	credential := testCredential("upstream-secret")
	requested := make(chan string, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requested <- r.URL.String()
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()
	credential.BaseURL = upstream.URL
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

	for _, target := range []string{
		"/shared/" + string(credential.Provider) + "/../admin",
		"/shared/" + string(credential.Provider) + "/%2e%2e/admin",
		"/shared/" + string(credential.Provider) + "//evil.example/path",
	} {
		request := httptest.NewRequest(http.MethodGet, target, nil)
		request.RemoteAddr = "127.0.0.1:43210"
		request.Header.Set(credential.AuthHeader, "Bearer "+token.Value())
		response := httptest.NewRecorder()
		proxy.ServeHTTP(response, request)
		if response.Code != http.StatusBadRequest {
			t.Errorf("unsafe target %q status = %d, want 400", target, response.Code)
		}
	}
	absolute := httptest.NewRequest(http.MethodGet, "/shared/"+string(credential.Provider)+"/v1/models", nil)
	absolute.RemoteAddr = "127.0.0.1:43210"
	absolute.RequestURI = "http://attacker.example/shared/" + string(credential.Provider) + "/v1/models"
	absolute.Header.Set(credential.AuthHeader, "Bearer "+token.Value())
	absoluteResponse := httptest.NewRecorder()
	proxy.ServeHTTP(absoluteResponse, absolute)
	if absoluteResponse.Code != http.StatusBadRequest {
		t.Fatalf("absolute-form request status = %d, want 400", absoluteResponse.Code)
	}

	request := httptest.NewRequest(http.MethodGet, "/shared/"+string(credential.Provider)+"/v1/models?x=1", nil)
	request.RemoteAddr = "127.0.0.1:43210"
	request.Header.Set(credential.AuthHeader, "Bearer "+token.Value())
	response := httptest.NewRecorder()
	proxy.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("valid proxy status = %d, want 200", response.Code)
	}
	if got := <-requested; !strings.HasSuffix(got, "/v1/models?x=1") {
		t.Fatalf("upstream received path %q", got)
	}
}

func TestProxyDoesNotForwardPlaceholderFromQuery(t *testing.T) {
	identities := credentialTestIdentities(t)
	store, err := Open(t.TempDir(), identities)
	if err != nil {
		t.Fatal(err)
	}
	credential := testCredential("upstream-secret")
	upstreamCalled := false
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		upstreamCalled = true
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()
	credential.BaseURL = upstream.URL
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

	request := httptest.NewRequest(
		http.MethodGet,
		"/shared/"+string(credential.Provider)+"/v1/models?key="+token.Value(),
		nil,
	)
	request.RemoteAddr = "127.0.0.1:43210"
	request.Header.Set(credential.AuthHeader, "Bearer "+token.Value())
	response := httptest.NewRecorder()
	proxy.ServeHTTP(response, request)

	if response.Code != http.StatusBadRequest || upstreamCalled {
		t.Fatalf("proxy status = %d and upstreamCalled = %t, want 400 and false", response.Code, upstreamCalled)
	}
	if strings.Contains(response.Body.String(), token.Value()) {
		t.Fatalf("proxy response exposed the placeholder: %s", response.Body)
	}
}
