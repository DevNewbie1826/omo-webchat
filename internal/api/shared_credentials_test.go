package api

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/credentials"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
)

type sharedCredentialFixture struct {
	server   *Server
	store    *credentials.Store
	stateDir string
	tokens   map[string]string
	logs     *bytes.Buffer
}

func newSharedCredentialFixture(t *testing.T) sharedCredentialFixture {
	t.Helper()
	base := newAuthzFixture(t)
	stateDir := filepath.Join(t.TempDir(), "credentials")
	store, err := credentials.Open(stateDir, base.identities)
	if err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	server := New(t.Context(), base.server.cfg, base.cursors, base.server.sessions, nil,
		http.NotFoundHandler(), logger, WithIdentity(base.identities, base.server.authorizer),
		WithSharedCredentials(store))
	return sharedCredentialFixture{
		server: server, store: store, stateDir: stateDir, tokens: base.tokens, logs: &logs,
	}
}

func TestSharedCredentialRoutesRequireAdminForReadAndMutation(t *testing.T) {
	f := newSharedCredentialFixture(t)
	handler := f.server.Handler()
	cases := []struct {
		method string
		body   string
	}{
		{method: http.MethodGet},
		{method: http.MethodPut, body: `{"apiKey":"route-key","baseUrl":"https://api.example.test/v1","audience":"all"}`},
		{method: http.MethodDelete},
	}
	for _, tc := range cases {
		for _, userID := range []string{"", "owner"} {
			response := adminRequest(handler, f.tokens[userID], tc.method,
				"/api/admin/shared-credentials/openai", tc.body)
			want := http.StatusUnauthorized
			if userID != "" {
				want = http.StatusForbidden
			}
			if response.Code != want {
				t.Errorf("%s as %q = %d, want %d", tc.method, userID, response.Code, want)
			}
		}
	}
	response := adminRequest(handler, f.tokens["admin"], http.MethodPut,
		"/api/admin/shared-credentials/openai",
		`{"apiKey":"route-key","baseUrl":"https://api.example.test/v1","audience":"all"}`)
	if response.Code != http.StatusOK {
		t.Fatalf("admin PUT = %d, want 200", response.Code)
	}
	response = adminRequest(handler, f.tokens["owner"], http.MethodDelete,
		"/api/admin/shared-credentials/openai", "")
	if response.Code != http.StatusForbidden {
		t.Fatalf("non-admin DELETE = %d %s, want 403", response.Code, response.Body.String())
	}
	view, err := f.store.AdminView("openai")
	if err != nil || !view.Configured {
		t.Fatalf("credential after refused DELETE = %+v, %v; want configured", view, err)
	}
}

func TestSharedCredentialAdminCRUDKeepsAPIKeyPrivate(t *testing.T) {
	f := newSharedCredentialFixture(t)
	handler := f.server.Handler()
	const secret = "crud-secret-marker"
	read := func() *httptest.ResponseRecorder {
		return adminRequest(handler, f.tokens["admin"], http.MethodGet,
			"/api/admin/shared-credentials/openai", "")
	}
	unconfigured := read()
	if unconfigured.Code != http.StatusOK ||
		!strings.Contains(unconfigured.Body.String(), `"configured":false`) ||
		strings.Contains(unconfigured.Body.String(), `"apiKey"`) {
		t.Fatalf("unconfigured GET = %d %s, want configured=false", unconfigured.Code, unconfigured.Body.String())
	}
	put := adminRequest(handler, f.tokens["admin"], http.MethodPut,
		"/api/admin/shared-credentials/openai",
		`{"apiKey":"`+secret+`","baseUrl":"https://api.example.test/v1","audience":"all"}`)
	if put.Code != http.StatusOK {
		t.Fatalf("PUT = %d, want 200", put.Code)
	}
	configured := read()
	for label, response := range map[string]*httptest.ResponseRecorder{"PUT": put, "GET": configured} {
		leaked := strings.Contains(response.Body.String(), secret) ||
			strings.Contains(response.Body.String(), `"apiKey"`)
		if response.Code != http.StatusOK || leaked {
			t.Errorf("%s returned status %d or exposed an API key", label, response.Code)
		}
	}
	deleted := adminRequest(handler, f.tokens["admin"], http.MethodDelete,
		"/api/admin/shared-credentials/openai", "")
	if deleted.Code != http.StatusNoContent || strings.Contains(deleted.Body.String(), secret) {
		t.Fatalf("DELETE = %d or returned a body, want empty 204", deleted.Code)
	}
	if after := read(); after.Code != http.StatusOK ||
		!strings.Contains(after.Body.String(), `"configured":false`) ||
		strings.Contains(after.Body.String(), secret) {
		t.Fatalf("GET after DELETE = %d or returned a configured or secret value", after.Code)
	}
}

func TestSharedCredentialPutValidatesAudienceAgainstLiveTeams(t *testing.T) {
	f := newSharedCredentialFixture(t)
	if err := f.server.identities.PutTeam(identity.Team{
		ID: "live-team", Name: "Live", OwnerID: "admin", Members: map[string]identity.TeamRole{},
	}); err != nil {
		t.Fatal(err)
	}
	handler := f.server.Handler()
	put := func(audience string) *httptest.ResponseRecorder {
		body := `{"apiKey":"team-key","baseUrl":"https://api.example.test/v1","audience":` + audience + `}`
		return adminRequest(handler, f.tokens["admin"], http.MethodPut,
			"/api/admin/shared-credentials/anthropic", body)
	}
	if response := put(`{"teams":["live-team"]}`); response.Code != http.StatusOK {
		t.Fatalf("PUT live team = %d, want 200", response.Code)
	}
	for _, audience := range []string{
		`"everyone"`,
		`[]`,
		`{"teams":[]}`,
		`{"teams":["live-team","live-team"]}`,
		`{"teams":["missing-team"]}`,
		`{"teams":["live-team"],"all":true}`,
	} {
		response := put(audience)
		if response.Code != http.StatusBadRequest || strings.Contains(response.Body.String(), "team-key") {
			t.Errorf("PUT audience %s = %d or returned the key, want key-free 400", audience, response.Code)
		}
	}
}

func TestSharedCredentialErrorsHideAPIKeyFromResponsesAndLogs(t *testing.T) {
	f := newSharedCredentialFixture(t)
	const secret = "persistence-secret-marker"
	if err := os.Mkdir(filepath.Join(f.stateDir, "shared-credentials.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	response := adminRequest(f.server.Handler(), f.tokens["admin"], http.MethodPut,
		"/api/admin/shared-credentials/google",
		`{"apiKey":"`+secret+`","baseUrl":"https://api.example.test/v1","audience":"all"}`)
	if response.Code != http.StatusInternalServerError ||
		!strings.Contains(response.Body.String(), `"error":"internal server error"`) ||
		strings.Contains(response.Body.String(), secret) ||
		strings.Contains(f.logs.String(), secret) {
		t.Fatalf("persistence error response/log safety failed (status %d)", response.Code)
	}
}

func TestSharedCredentialAdminGetRejectsUnsupportedProvider(t *testing.T) {
	f := newSharedCredentialFixture(t)
	response := adminRequest(f.server.Handler(), f.tokens["admin"], http.MethodGet,
		"/api/admin/shared-credentials/unsupported", "")
	if response.Code != http.StatusBadRequest {
		t.Fatalf("unsupported provider GET = %d, want 400", response.Code)
	}
}
