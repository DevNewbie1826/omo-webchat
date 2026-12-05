package api

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/credentials"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

func TestSharedCredentialRuntimeServesLoopbackProxy(t *testing.T) {
	identities := sharedRuntimeIdentities(t)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	runtime, err := startSharedCredentialRuntime(t.TempDir(), identities, logger)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := runtime.Close(context.Background()); err != nil {
			t.Errorf("close credential proxy: %v", err)
		}
	})

	var upstreamAuth string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(upstream.Close)
	credential, err := credentials.NewCredential("openai", "shared-api-key", upstream.URL, credentials.Audience{All: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := runtime.store.Set(t.Context(), credential); err != nil {
		t.Fatal(err)
	}
	token, err := runtime.store.IssuePlaceholder("alice", credential.Provider)
	if err != nil {
		t.Fatal(err)
	}
	managedBaseURL, err := runtime.proxy.ManagedBaseURL("alice", credential.Provider)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(managedBaseURL)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Hostname() != "127.0.0.1" || parsed.Path != "/shared/openai" {
		t.Fatalf("managed base URL = %q, want loopback /shared route", managedBaseURL)
	}
	request, err := http.NewRequest(http.MethodGet, managedBaseURL+"/v1/models", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+token.Value())
	client := &http.Client{Transport: &http.Transport{Proxy: nil}}
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusNoContent || upstreamAuth != "Bearer "+credential.APIKey {
		t.Fatalf("proxy response=%d upstream auth=%q", response.StatusCode, upstreamAuth)
	}
}

func TestSharedProviderResolverUsesLiveAudienceMembership(t *testing.T) {
	identities := sharedRuntimeIdentities(t)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	runtime, err := startSharedCredentialRuntime(t.TempDir(), identities, logger)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := runtime.Close(context.Background()); err != nil {
			t.Errorf("close credential proxy: %v", err)
		}
	})
	credential, err := credentials.NewCredential("openai", "shared-api-key", "https://api.example.test/v1", credentials.Audience{
		TeamIDs: []string{"team-a"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := runtime.store.Set(t.Context(), credential); err != nil {
		t.Fatal(err)
	}

	resolver := sharedProviderResolver(runtime.proxy, logger)
	for _, userID := range []string{"alice", "bob"} {
		providers := resolver(userID)
		if len(providers) != 1 || providers[0].ID != "openai" ||
			!strings.HasPrefix(providers[0].BaseURL, "http://127.0.0.1:") {
			t.Fatalf("shared providers for %s = %+v", userID, providers)
		}
	}
	if got := resolver("carol"); len(got) != 0 {
		t.Fatalf("shared providers for nonmember carol = %+v, want none", got)
	}
}

func TestProviderPlaceholdersRotateAndFollowTheSupervisorContract(t *testing.T) {
	identities := sharedRuntimeIdentities(t)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	runtime, err := startSharedCredentialRuntime(t.TempDir(), identities, logger)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := runtime.Close(context.Background()); err != nil {
			t.Errorf("close credential proxy: %v", err)
		}
	})
	credential, err := credentials.NewCredential("openai", "shared-api-key", "https://api.example.test/v1", credentials.Audience{All: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := runtime.store.Set(t.Context(), credential); err != nil {
		t.Fatal(err)
	}
	account, ok := identities.Account("alice")
	if !ok {
		t.Fatal("alice account missing")
	}
	issue := providerKeyPlaceholders(runtime.store, logger)
	first, second := issue(account), issue(account)
	firstToken, secondToken := placeholderForProvider(t, first, privproto.ProviderOpenAI), placeholderForProvider(t, second, privproto.ProviderOpenAI)
	if firstToken.Value == secondToken.Value {
		t.Fatal("engine restart reused the prior provider placeholder")
	}
	for _, placeholder := range []privproto.ProviderKeyPlaceholder{firstToken, secondToken} {
		if err := placeholder.Validate(); err != nil {
			t.Fatalf("placeholder does not satisfy supervisor contract: %v", err)
		}
		if _, ok := placeholder.Provider.KeyEnvironmentName(); !ok {
			t.Fatalf("unsupported environment mapping for %q", placeholder.Provider)
		}
	}

	request := httptest.NewRequest(http.MethodGet, "/shared/openai/v1/models", nil)
	request.RemoteAddr = "127.0.0.1:44000"
	request.Header.Set("Authorization", "Bearer "+firstToken.Value)
	response := httptest.NewRecorder()
	runtime.proxy.ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("retired placeholder status = %d, want 401", response.Code)
	}
}

func placeholderForProvider(t *testing.T, placeholders []privproto.ProviderKeyPlaceholder, provider privproto.ProviderID) privproto.ProviderKeyPlaceholder {
	t.Helper()
	for _, placeholder := range placeholders {
		if placeholder.Provider == provider {
			return placeholder
		}
	}
	t.Fatalf("placeholder for %q missing from %+v", provider, placeholders)
	return privproto.ProviderKeyPlaceholder{}
}

func sharedRuntimeIdentities(t *testing.T) *identity.Store {
	t.Helper()
	store, err := identity.Open(filepath.Join(t.TempDir(), "identity.json"))
	if err != nil {
		t.Fatal(err)
	}
	uidRange, err := identity.NewUIDRange(20000, 20100)
	if err != nil {
		t.Fatal(err)
	}
	for _, userID := range []string{"alice", "bob", "carol"} {
		if err := store.PutUser(identity.User{ID: userID}); err != nil {
			t.Fatal(err)
		}
		account, err := store.ReserveAccount(identity.AccountAllocation{
			UserID: userID, Username: "omo-u-" + userID, Home: filepath.Join(t.TempDir(), userID),
		}, uidRange)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.MarkAccountProvisioned(account); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.PutTeam(identity.Team{
		ID: "team-a", OwnerID: "alice", Members: map[string]identity.TeamRole{"bob": identity.TeamMember},
	}); err != nil {
		t.Fatal(err)
	}
	return store
}
