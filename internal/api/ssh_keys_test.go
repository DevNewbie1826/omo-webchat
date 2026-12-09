package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/accounts"
	"github.com/DevNewbie1826/omo-webchat/internal/config"
)

type sshKeyCall struct {
	op, userID, name string
	imported         accounts.SSHKeyImport
}

type sshKeyControllerStub struct {
	calls chan sshKeyCall
	err   error
}

func (s sshKeyControllerStub) ListSSHKeys(_ context.Context, userID string) ([]accounts.SSHKey, error) {
	s.calls <- sshKeyCall{op: "list", userID: userID}
	return []accounts.SSHKey{{Name: "id_ed25519", Type: "ssh-ed25519", PublicKey: "ssh-ed25519 AAAA omo-webchat"}}, s.err
}

func (s sshKeyControllerStub) GenerateSSHKey(_ context.Context, userID string, request accounts.SSHKeyGenerate) (accounts.SSHKey, error) {
	s.calls <- sshKeyCall{op: "generate", userID: userID, name: request.Name}
	return accounts.SSHKey{Name: request.Name}, s.err
}

func (s sshKeyControllerStub) ImportSSHKey(_ context.Context, userID string, request accounts.SSHKeyImport) (accounts.SSHKey, error) {
	s.calls <- sshKeyCall{op: "import", userID: userID, name: request.Name, imported: request}
	return accounts.SSHKey{Name: request.Name}, s.err
}

func (s sshKeyControllerStub) DeleteSSHKey(_ context.Context, userID, name string) error {
	s.calls <- sshKeyCall{op: "delete", userID: userID, name: name}
	return s.err
}

func newSSHKeyRouteServer(t *testing.T, cfg *config.Config, stub sshKeyControllerStub) authzFixture {
	t.Helper()
	fixture := newAuthzFixture(t)
	fixture.server = New(t.Context(), cfg, nil, fixture.server.sessions, nil, http.NotFoundHandler(),
		slog.New(slog.NewTextHandler(io.Discard, nil)), WithIdentity(fixture.identities, nil), WithSSHKeys(stub))
	return fixture
}

func (f authzFixture) sshKeyRequest(method, path, user, body string) *httptest.ResponseRecorder {
	return serveAs(f.server.Handler(), f.tokens[user], httptest.NewRequest(method, path, strings.NewReader(body)))
}

func TestSSHKeyRoutesActForTheSignedInUserOnly(t *testing.T) {
	stub := sshKeyControllerStub{calls: make(chan sshKeyCall, 4)}
	f := newSSHKeyRouteServer(t, &config.Config{MultiUser: true}, stub)

	// Each route resolves the account from the session, never from the request.
	response := f.sshKeyRequest(http.MethodGet, "/api/me/ssh-keys", "editor", "")
	var listed struct {
		Keys []accounts.SSHKey `json:"keys"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &listed); err != nil || response.Code != http.StatusOK || len(listed.Keys) != 1 {
		t.Fatalf("list = %d %s", response.Code, response.Body.String())
	}
	if response := f.sshKeyRequest(http.MethodPost, "/api/me/ssh-keys/generate", "editor", `{"name":"work"}`); response.Code != http.StatusCreated {
		t.Fatalf("generate = %d %s", response.Code, response.Body.String())
	}
	if response := f.sshKeyRequest(http.MethodPost, "/api/me/ssh-keys/import", "editor",
		`{"name":"laptop","privateKey":"-----BEGIN OPENSSH PRIVATE KEY-----","passphrase":"pw"}`); response.Code != http.StatusCreated {
		t.Fatalf("import = %d %s", response.Code, response.Body.String())
	}
	if response := f.sshKeyRequest(http.MethodDelete, "/api/me/ssh-keys/laptop", "editor", ""); response.Code != http.StatusNoContent {
		t.Fatalf("delete = %d %s", response.Code, response.Body.String())
	}
	want := []sshKeyCall{
		{op: "list", userID: "editor"},
		{op: "generate", userID: "editor", name: "work"},
		{op: "import", userID: "editor", name: "laptop", imported: accounts.SSHKeyImport{Name: "laptop", PrivateKey: "-----BEGIN OPENSSH PRIVATE KEY-----", Passphrase: "pw"}},
		{op: "delete", userID: "editor", name: "laptop"},
	}
	for _, expected := range want {
		if got := <-stub.calls; got != expected {
			t.Fatalf("controller call = %+v, want %+v", got, expected)
		}
	}
}

func TestSSHKeyRoutesMapFailuresToStableCodes(t *testing.T) {
	cases := []struct {
		name   string
		cfg    *config.Config
		err    error
		body   string
		status int
		code   string
	}{
		{"single-user mode", &config.Config{}, nil, `{"privateKey":"k"}`, http.StatusConflict, "requires_multi_user"},
		{"unknown field", &config.Config{MultiUser: true}, nil, `{"privateKey":"k","path":"/etc"}`, http.StatusBadRequest, "invalid_request"},
		{"empty key", &config.Config{MultiUser: true}, nil, `{"name":"x"}`, http.StatusBadRequest, "invalid_key"},
		{"passphrase missing", &config.Config{MultiUser: true}, accounts.ErrSSHKeyPassphraseRequired, `{"privateKey":"k"}`, http.StatusBadRequest, "passphrase_required"},
		{"passphrase wrong", &config.Config{MultiUser: true}, accounts.ErrSSHKeyPassphraseWrong, `{"privateKey":"k"}`, http.StatusBadRequest, "passphrase_incorrect"},
		{"name taken", &config.Config{MultiUser: true}, accounts.ErrSSHKeyExists, `{"privateKey":"k"}`, http.StatusConflict, "key_exists"},
		{"no account yet", &config.Config{MultiUser: true}, accounts.ErrProvisioning, `{"privateKey":"k"}`, http.StatusConflict, "account_not_ready"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newSSHKeyRouteServer(t, tc.cfg, sshKeyControllerStub{calls: make(chan sshKeyCall, 1), err: tc.err})
			response := f.sshKeyRequest(http.MethodPost, "/api/me/ssh-keys/import", "owner", tc.body)
			if response.Code != tc.status || !strings.Contains(response.Body.String(), `"`+tc.code+`"`) {
				t.Fatalf("import = %d %s, want %d %s", response.Code, response.Body.String(), tc.status, tc.code)
			}
		})
	}
}
