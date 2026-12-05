package accounts

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/privhelper"
	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

func TestSharedProviderComposition_appliesProxyBaseURL(t *testing.T) {
	got, err := composeSharedProviderModels(
		[]byte(`{"providers":{"shared":{"models":[{"id":"model-a","name":"Model A"}]}}}`),
		[]byte(`{}`),
		[]SharedProvider{{ID: "shared", BaseURL: "https://proxy.example/v1"}},
	)
	if err != nil {
		t.Fatal(err)
	}
	var models struct {
		Providers map[string]struct {
			BaseURL string `json:"baseUrl"`
		} `json:"providers"`
	}
	if err := json.Unmarshal(got, &models); err != nil {
		t.Fatal(err)
	}
	if models.Providers["shared"].BaseURL != "https://proxy.example/v1" {
		t.Fatalf("shared provider baseUrl = %q", models.Providers["shared"].BaseURL)
	}
}

func TestSharedProviderComposition_preservesPersonalCredentials(t *testing.T) {
	current := []byte("{ \"providers\" : { \"shared\" : { \"models\" : [{\"id\":\"m\"}] } } }\n")
	got, err := composeSharedProviderModels(
		current,
		[]byte(`{"shared":{"type":"api_key","key":"auth-secret"}}`),
		[]SharedProvider{{ID: "shared", BaseURL: "https://proxy.example/v1"}},
	)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, current) {
		t.Fatalf("personal auth overlay changed models.json: got %q want %q", got, current)
	}
}

func TestSharedProviderComposition_preservesModelsAPIKey(t *testing.T) {
	current := []byte("{ \"providers\" : { \"shared\" : { \"apiKey\" : \"models-secret\", \"models\" : [{\"id\":\"m\"}] } } }\n")
	got, err := composeSharedProviderModels(
		current,
		[]byte(`{}`),
		[]SharedProvider{{ID: "shared", BaseURL: "https://proxy.example/v1"}},
	)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, current) {
		t.Fatalf("models.json apiKey overlay changed models.json: got %q want %q", got, current)
	}
}

func TestSharedProviderComposition_preservesProviderAndModelData(t *testing.T) {
	got, err := composeSharedProviderModels(
		[]byte(`{"providers":{"shared":{"name":"My provider","baseUrl":"https://origin.example/v1","api":"openai-completions","models":[{"id":"m","name":"Authored","contextWindow":64000}]}}}`),
		[]byte(`{}`),
		[]SharedProvider{{ID: "shared", BaseURL: "https://proxy.example/v1"}},
	)
	if err != nil {
		t.Fatal(err)
	}
	for _, preserved := range []string{`"name":"My provider"`, `"api":"openai-completions"`, `"id":"m"`, `"contextWindow":64000`} {
		if !strings.Contains(string(got), preserved) {
			t.Fatalf("provider data %s was lost: %s", preserved, got)
		}
	}
}

func TestSharedProviderComposition_restoresOriginalBaseURL_whenEligibilityEnds(t *testing.T) {
	overlaid, err := composeSharedProviderModels(
		[]byte(`{"providers":{"shared":{"baseUrl":"https://origin.example/v1","models":[{"id":"m"}]}}}`),
		[]byte(`{}`),
		[]SharedProvider{{ID: "shared", BaseURL: "https://proxy.example/v1"}},
	)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := composeSharedProviderModels(overlaid, []byte(`{}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(restored), `"baseUrl":"https://origin.example/v1"`) ||
		strings.Contains(string(restored), "proxy.example") {
		t.Fatalf("removed overlay did not restore original baseUrl: %s", restored)
	}
}

func TestSharedProviderComposition_preservesUserBaseURLEdit_afterOverlay(t *testing.T) {
	overlaid, err := composeSharedProviderModels(
		[]byte(`{"providers":{"shared":{"baseUrl":"https://origin.example/v1"}}}`),
		[]byte(`{}`),
		[]SharedProvider{{ID: "shared", BaseURL: "https://proxy.example/v1"}},
	)
	if err != nil {
		t.Fatal(err)
	}
	edited := []byte(strings.Replace(string(overlaid), "https://proxy.example/v1", "https://user-edit.example/v1", 1))
	restored, err := composeSharedProviderModels(edited, []byte(`{}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(restored), "https://user-edit.example/v1") ||
		strings.Contains(string(restored), "origin.example") {
		t.Fatalf("user baseUrl edit was overwritten: %s", restored)
	}
}

func TestSharedProviderComposition_treatsMissingAuthAsEmpty(t *testing.T) {
	got, err := composeSharedProviderModels(
		[]byte(`{"providers":{"shared":{"models":[{"id":"m"}]}}}`),
		nil,
		[]SharedProvider{{ID: "shared", BaseURL: "https://proxy.example/v1"}},
	)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), "https://proxy.example/v1") {
		t.Fatalf("missing auth prevented shared provider overlay: %s", got)
	}
}

func TestSharedProviderComposition_rejectsMalformedAuthWithoutExposingCredentials(t *testing.T) {
	const secret = "credential-must-not-appear"
	_, err := composeSharedProviderModels(
		[]byte(`{"providers":{"shared":{}}}`),
		[]byte(`{"shared":{"api_key":"`+secret+`"`),
		[]SharedProvider{{ID: "shared", BaseURL: "https://proxy.example/v1"}},
	)
	if err == nil {
		t.Fatal("malformed auth.json was accepted")
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatalf("composition error exposed a credential: %v", err)
	}
}

func TestSharedProviderComposition_neverCopiesAuthCredentialsToModels(t *testing.T) {
	const secret = "personal-key-value"
	got, err := composeSharedProviderModels(
		[]byte(`{"providers":{"shared":{"models":[{"id":"m"}]}}}`),
		[]byte(`{"personal":{"type":"oauth","access":"`+secret+`"}}`),
		[]SharedProvider{{ID: "shared", BaseURL: "https://proxy.example/v1"}},
	)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(got), secret) {
		t.Fatalf("composed models.json contains an auth credential: %s", got)
	}
}

func TestComposeSettings_appliesResolverOverlay_whenAuthFileIsMissing(t *testing.T) {
	identities := openIdentityStore(t)
	putUser(t, identities, "shared-provider-owner")
	supervisor := privhelper.NewFake()
	manager := newManager(t, identities, supervisor)
	account, err := manager.Provision(context.Background(), "shared-provider-owner")
	if err != nil {
		t.Fatal(err)
	}
	models := []byte(`{"providers":{"shared":{"models":[{"id":"model-a"}]}}}`)
	if err := supervisor.SetResult(privproto.OpListDirAs, privproto.ListDirResult{Entries: []privproto.DirEntry{
		{Name: "settings.json", Type: "file"},
		{Name: "models.json", Type: "file"},
		{Name: "skills", Type: "dir"},
		{Name: "extensions", Type: "dir"},
	}}); err != nil {
		t.Fatal(err)
	}
	if err := supervisor.SetResult(privproto.OpReadFileAs, privproto.ReadFileResult{
		ContentBase64: base64.StdEncoding.EncodeToString(models),
	}); err != nil {
		t.Fatal(err)
	}
	manager.SetSharedProviderResolver(func(userID string) []SharedProvider {
		if userID != account.UserID {
			return nil
		}
		return []SharedProvider{{ID: "shared", BaseURL: "https://proxy.example/v1"}}
	})

	before := len(supervisor.Calls())
	if err := manager.ComposeSettings(context.Background(), account.UserID); err != nil {
		t.Fatal(err)
	}
	for _, call := range supervisor.Calls()[before:] {
		if call.Op != privproto.OpWriteFileAs {
			continue
		}
		var write privproto.WriteFileAsArgs
		decodeCall(t, call, &write)
		if write.Path != filepath.Join(account.Home, ".omo", "agent", "models.json") {
			continue
		}
		content, err := base64.StdEncoding.DecodeString(write.ContentBase64)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(content), `"baseUrl":"https://proxy.example/v1"`) {
			t.Fatalf("ComposeSettings did not write the resolver overlay: %s", content)
		}
		return
	}
	t.Fatal("ComposeSettings did not write models.json through the supervisor")
}
