package credentials

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestCredentialStorePersistsPrivatelyAndPublicViewOmitsKey(t *testing.T) {
	identities := credentialTestIdentities(t)
	store, err := Open(t.TempDir(), identities)
	if err != nil {
		t.Fatal(err)
	}
	credential := testCredential("shared-super-secret")
	if err := store.Set(context.Background(), credential); err != nil {
		t.Fatal(err)
	}

	info, err := os.Stat(filepath.Join(store.stateDir, "shared-credentials.json"))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("credential file mode = %o, want 600", info.Mode().Perm())
	}

	view, err := store.PublicView("alice", credential.Provider)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(view)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), credential.APIKey) {
		t.Fatalf("public view contains API key: %s", encoded)
	}
	if view.BaseURL != credential.BaseURL || view.Provider != credential.Provider {
		t.Fatalf("public view omitted provider configuration: %+v", view)
	}

	persisted, err := os.ReadFile(filepath.Join(store.stateDir, "shared-credentials.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(persisted), credential.APIKey) {
		t.Fatal("private credential file did not persist API key")
	}
	reopened, err := Open(store.stateDir, identities)
	if err != nil {
		t.Fatal(err)
	}
	reopenedView, err := reopened.PublicView("alice", credential.Provider)
	if err != nil || reopenedView.BaseURL != credential.BaseURL {
		t.Fatalf("reopened credential view = %+v, error = %v", reopenedView, err)
	}
}

func TestCredentialStoreAdminViewReturnsUsageWithoutKeyOrPlaceholder(t *testing.T) {
	identities := credentialTestIdentities(t)
	store, err := Open(t.TempDir(), identities)
	if err != nil {
		t.Fatal(err)
	}
	credential := testCredential("admin-view-key-marker")
	if err := store.Set(context.Background(), credential); err != nil {
		t.Fatal(err)
	}
	token, err := store.IssuePlaceholder("alice", credential.Provider)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.authorize(context.Background(), authorizeRequest{
		Provider: credential.Provider, Token: token,
	}); err != nil {
		t.Fatal(err)
	}

	view, err := store.AdminView(credential.Provider)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(view)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), credential.APIKey) || strings.Contains(string(encoded), token.Value()) {
		t.Fatalf("admin view contains a secret: %s", encoded)
	}
	if !view.Configured || view.Usage["alice"] != 1 || view.BaseURL != credential.BaseURL {
		t.Fatalf("admin view = %+v, want configured usage and base URL", view)
	}
}

func TestNewCredentialSelectsTheSupportedProviderAuthHeader(t *testing.T) {
	for _, test := range []struct {
		provider ProviderID
		header   string
	}{
		{provider: "anthropic", header: "x-api-key"},
		{provider: "openai", header: "Authorization"},
		{provider: "google", header: "x-goog-api-key"},
		{provider: "openrouter", header: "Authorization"},
	} {
		credential, err := NewCredential(test.provider, "api-key", "https://api.example.test/v1", Audience{All: true})
		if err != nil || credential.AuthHeader != test.header {
			t.Fatalf("NewCredential(%q) = %+v, %v; want header %q", test.provider, credential, err, test.header)
		}
	}
}

func TestCredentialStoreDeletePersistsAndRevokesPlaceholders(t *testing.T) {
	identities := credentialTestIdentities(t)
	stateDir := t.TempDir()
	store, err := Open(stateDir, identities)
	if err != nil {
		t.Fatal(err)
	}
	credential := testCredential("delete-key-marker")
	if err := store.Set(context.Background(), credential); err != nil {
		t.Fatal(err)
	}
	token, err := store.IssuePlaceholder("alice", credential.Provider)
	if err != nil {
		t.Fatal(err)
	}

	if err := store.Delete(context.Background(), credential.Provider); err != nil {
		t.Fatal(err)
	}
	view, err := store.AdminView(credential.Provider)
	if err != nil || view.Configured {
		t.Fatalf("deleted admin view = %+v, error = %v; want unconfigured", view, err)
	}
	reopened, err := Open(stateDir, identities)
	if err != nil {
		t.Fatal(err)
	}
	view, err = reopened.AdminView(credential.Provider)
	if err != nil || view.Configured {
		t.Fatalf("reopened deleted admin view = %+v, error = %v; want unconfigured", view, err)
	}

	if err := store.Set(context.Background(), credential); err != nil {
		t.Fatal(err)
	}
	if _, err := store.authorize(context.Background(), authorizeRequest{
		Provider: credential.Provider, Token: token,
	}); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("deleted placeholder after credential re-add error = %v, want unauthorized", err)
	}
}

func TestCredentialStoreDeleteValidatesProviderAndContext(t *testing.T) {
	store, err := Open(t.TempDir(), credentialTestIdentities(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Delete(context.Background(), "unsupported"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("Delete unsupported provider error = %v, want invalid", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := store.Delete(ctx, "openai"); !errors.Is(err, context.Canceled) {
		t.Fatalf("Delete canceled context error = %v, want context canceled", err)
	}
}

func TestCredentialStoreRejectsNonOriginBaseURLs(t *testing.T) {
	store, err := Open(t.TempDir(), credentialTestIdentities(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, baseURL := range []string{
		"//attacker.example/path",
		"https://user:pass@api.example.test/v1",
		"https://api.example.test/v1/../admin",
		"https://api.example.test/v1?origin=attacker",
		"http://api.example.test/v1",
	} {
		credential := testCredential("safe-key")
		credential.BaseURL = baseURL
		if err := store.Set(context.Background(), credential); !errors.Is(err, ErrInvalid) {
			t.Errorf("Set(%q) error = %v, want invalid", baseURL, err)
		}
	}
}

func TestCredentialStoreRejectsAuthHeaderForDifferentProvider(t *testing.T) {
	store, err := Open(t.TempDir(), credentialTestIdentities(t))
	if err != nil {
		t.Fatal(err)
	}
	credential := testCredential("safe-key")
	credential.Provider = "anthropic"
	if err := store.Set(context.Background(), credential); !errors.Is(err, ErrInvalid) {
		t.Fatalf("mismatched provider auth header error = %v, want invalid", err)
	}
}
