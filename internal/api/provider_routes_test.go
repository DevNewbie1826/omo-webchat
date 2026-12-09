package api

// allow: SIZE_OK — Route integration cases share one real auth and manager fixture in the single requested test file.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/config"
	"github.com/DevNewbie1826/omo-webchat/internal/credentials"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/omorpc"
)

type providerRouteRequest struct {
	method, path, user, body string
}

type providerRouteFixture struct {
	authzFixture
	commands  chan omorpc.Command
	events    map[string]chan *omorpc.Event
	acquired  chan string
	failKey   chan struct{}
	logOutput *bytes.Buffer
	data      *json.RawMessage
}

func newProviderRouteFixture(t *testing.T, cfg *config.Config) providerRouteFixture {
	t.Helper()
	base := newAuthzFixture(t)
	logOutput := new(bytes.Buffer)
	logger := slog.New(slog.NewTextHandler(logOutput, nil))
	commands, acquired := make(chan omorpc.Command, 16), make(chan string, 16)
	events := make(map[string]chan *omorpc.Event)
	failKey := make(chan struct{}, 1)
	data := json.RawMessage(`{"origin":"omo","providers":[{"id":"openai","authenticated":true}]}`)
	call := func(_ context.Context, command omorpc.Command) (*omorpc.Response, error) {
		commands <- command
		switch login := command.(type) {
		case omorpc.GetAuthProviders, omorpc.Logout:
			return &omorpc.Response{Success: true, Data: data}, nil
		case omorpc.LoginAPIKey:
			select {
			case <-failKey:
				return nil, errors.New("provider rejected key " + login.Key)
			default:
				return &omorpc.Response{Success: true}, nil
			}
		default:
			return &omorpc.Response{Success: true}, nil
		}
	}
	manager := NewProviderLoginManager(t.Context(), ProviderLoginManagerConfig{
		Acquire: func(_ context.Context, userID string) (ProviderLoginEngine, func(), error) {
			acquired <- userID
			userEvents := events[userID]
			if userEvents == nil {
				userEvents = make(chan *omorpc.Event, 16)
				events[userID] = userEvents
			}
			client := providerRPCStub{call: call, events: userEvents}
			return ProviderLoginEngine{
				Client: client, DialAttach: func(context.Context) (ProviderRPCClient, error) { return client, nil },
				Done: make(chan struct{}),
			}, func() {}, nil
		},
	})
	base.server = New(t.Context(), cfg, nil, base.server.sessions, nil, http.NotFoundHandler(), logger,
		WithIdentity(base.identities, nil), WithProviderLoginManager(manager))
	t.Cleanup(func() {
		if err := manager.Shutdown(t.Context()); err != nil && !errors.Is(err, ErrProviderLogin) {
			t.Error(err)
		}
	})
	return providerRouteFixture{
		authzFixture: base, commands: commands, events: events, acquired: acquired,
		failKey: failKey, logOutput: logOutput, data: &data,
	}
}

func (f providerRouteFixture) request(input providerRouteRequest) *httptest.ResponseRecorder {
	request := httptest.NewRequest(input.method, input.path, strings.NewReader(input.body))
	response := httptest.NewRecorder()
	if input.user == "" {
		f.server.Handler().ServeHTTP(response, request)
	} else {
		response = serveAs(f.server.Handler(), f.tokens[input.user], request)
	}
	return response
}

func TestProviderListUsesAuthenticatedIdentityAndSafeSharedStatus(t *testing.T) {
	f := newProviderRouteFixture(t, &config.Config{MultiUser: true})
	*f.data = json.RawMessage(`{"origin":"omo","providers":[{"id":"openai","name":"OpenAI","status":{"configured":true,"source":"stored"}},{"id":"anthropic","name":"Anthropic","status":{"configured":true,"source":"environment"}},{"id":"google","name":"Google","status":{"configured":true,"source":"environment"}}]}`)
	idRange, err := identity.NewUIDRange(20_000, 20_010)
	if err != nil {
		t.Fatal(err)
	}
	account, err := f.identities.ReserveAccount(identity.AccountAllocation{
		UserID: "owner", Username: "owner", Home: filepath.Join(t.TempDir(), "owner"),
	}, idRange)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.identities.MarkAccountProvisioned(account); err != nil {
		t.Fatal(err)
	}
	store, err := credentials.Open(t.TempDir(), f.identities)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range [][2]string{{"openai", "shared-openai-secret"}, {"anthropic", "shared-anthropic-secret"}} {
		credential, err := credentials.NewCredential(credentials.ProviderID(entry[0]), entry[1], "https://api.example", credentials.Audience{All: true})
		if err != nil {
			t.Fatal(err)
		}
		if err := store.Set(t.Context(), credential); err != nil {
			t.Fatal(err)
		}
	}
	f.server.sharedCredentials = store

	response := f.request(providerRouteRequest{method: http.MethodGet, path: "/api/me/providers", user: "owner"})
	var body struct {
		Origin    string `json:"origin"`
		Providers []struct {
			ID, Name        string
			SharedAvailable bool `json:"sharedAvailable"`
			UsingSharedKey  bool `json:"usingSharedKey"`
			Status          struct {
				Configured bool   `json:"configured"`
				Source     string `json:"source"`
			} `json:"status"`
		} `json:"providers"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if response.Code != http.StatusOK || body.Origin != "omo" || len(body.Providers) != 3 {
		t.Fatalf("provider response = %d %s", response.Code, response.Body.String())
	}
	personal, shared := body.Providers[0], body.Providers[1]
	if personal.ID != "openai" || personal.Name != "OpenAI" || personal.Status.Source != "stored" ||
		!personal.Status.Configured || !personal.SharedAvailable || personal.UsingSharedKey {
		t.Errorf("personal provider row = %+v", personal)
	}
	if shared.ID != "anthropic" || shared.Name != "Anthropic" || shared.Status.Source != "environment" ||
		!shared.Status.Configured || !shared.SharedAvailable || !shared.UsingSharedKey {
		t.Errorf("shared environment provider row = %+v", shared)
	}
	unavailable := body.Providers[2]
	if unavailable.ID != "google" || unavailable.SharedAvailable || unavailable.UsingSharedKey {
		t.Errorf("provider without an accessible shared view = %+v", unavailable)
	}
	for _, secret := range []string{"shared-openai-secret", "shared-anthropic-secret", "https://api.example", "AuthHeader", `"usage"`, "omo-webchat-placeholder-"} {
		if strings.Contains(response.Body.String(), secret) {
			t.Errorf("provider response exposed shared credential detail %q", secret)
		}
	}
	if userID := <-f.acquired; userID != "owner" {
		t.Fatalf("engine user = %q, want authenticated owner", userID)
	}
	if command := <-f.commands; command != (omorpc.GetAuthProviders{SessionID: "rpc-test"}) {
		t.Fatalf("provider list command = %#v", command)
	}
}

func TestProviderRoutesEnforceModeAndSession(t *testing.T) {
	for _, cfg := range []*config.Config{{}, {OIDCIssuer: "https://idp.example"}} {
		f := newProviderRouteFixture(t, cfg)
		for _, request := range []providerRouteRequest{
			{http.MethodGet, "/api/me/providers", "admin", ""},
			{http.MethodPost, "/api/me/providers/openai/login", "admin", ""},
			{http.MethodPost, "/api/me/provider-login/cancel", "admin", ""},
			{http.MethodPost, "/api/me/providers/openai/api-key", "admin", `{"key":"secret"}`},
			{http.MethodDelete, "/api/me/providers/openai", "admin", ""},
		} {
			response := f.request(request)
			if response.Code != http.StatusConflict || response.Body.String() != `{"error":"requires_multi_user"}`+"\n" {
				t.Errorf("%s %s = %d %s", request.method, request.path, response.Code, response.Body.String())
			}
		}
		if len(f.acquired) != 0 {
			t.Fatal("non-multi-user request accessed provider manager")
		}
	}
	f := newProviderRouteFixture(t, &config.Config{MultiUser: true})
	if response := f.request(providerRouteRequest{method: http.MethodGet, path: "/api/me/providers"}); response.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated provider list = %d %s", response.Code, response.Body.String())
	}
	if response := f.request(providerRouteRequest{
		method: http.MethodPost, path: "/api/me/provider-login/cancel",
	}); response.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated provider login cancel = %d %s", response.Code, response.Body.String())
	}
	if len(f.acquired) != 0 {
		t.Fatal("unauthenticated request accessed provider manager")
	}
}

func TestProviderAPIKeyRouteValidatesAndRedactsBody(t *testing.T) {
	f := newProviderRouteFixture(t, &config.Config{MultiUser: true})
	const secret = "sensitive-key-do-not-log"
	for _, body := range []string{
		`{"key":"` + secret + `","extra":true}`, `{"key":"` + secret + `"} {"second":true}`,
		`{"key":"` + secret + `"`, `{"key":"` + strings.Repeat("x", maxProviderAPIKeyBodyBytes) + `"}`,
		`{"key":""}`, `{"region":"us-east"}`,
	} {
		response := f.request(providerRouteRequest{http.MethodPost, "/api/me/providers/openai/api-key", "admin", body})
		if response.Code != http.StatusBadRequest || strings.Contains(response.Body.String(), secret) ||
			strings.Contains(f.logOutput.String(), secret) {
			t.Errorf("malformed API-key response = %d %s", response.Code, response.Body.String())
		}
	}
	if len(f.acquired) != 0 {
		t.Fatal("malformed API-key body accessed provider manager")
	}

	response := f.request(providerRouteRequest{
		http.MethodPost, "/api/me/providers/openai/api-key", "owner", `{"key":"` + secret + `","region":"eu-west"}`,
	})
	if response.Code != http.StatusNoContent || strings.Contains(response.Body.String(), secret) ||
		strings.Contains(f.logOutput.String(), secret) || <-f.acquired != "owner" {
		t.Fatalf("API-key response = %d %s; key exposed or wrong user routed", response.Code, response.Body.String())
	}
	if command := <-f.commands; command != (omorpc.LoginAPIKey{SessionID: "rpc-test", Provider: "openai", Key: secret, Region: "eu-west"}) {
		t.Fatalf("API-key command = %#v", command)
	}
	f.failKey <- struct{}{}
	response = f.request(providerRouteRequest{
		http.MethodPost, "/api/me/providers/openai/api-key", "owner", `{"key":"` + secret + `"}`,
	})
	if response.Code != http.StatusInternalServerError || strings.Contains(response.Body.String(), secret) ||
		strings.Contains(f.logOutput.String(), secret) {
		t.Fatalf("failed API-key response = %d %s; key exposed", response.Code, response.Body.String())
	}
}

func TestProviderLoginRouteMapsURLLocalCallbackAndConflict(t *testing.T) {
	f := newProviderRouteFixture(t, &config.Config{MultiUser: true})
	result := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		result <- f.request(providerRouteRequest{http.MethodPost, "/api/me/providers/openai/login", "owner", ""})
	}()
	if command := <-f.commands; command != (omorpc.LoginStart{SessionID: "rpc-test", Provider: "openai"}) {
		t.Fatalf("OAuth command = %#v", command)
	}
	f.events["owner"] <- providerEvent("auth_login_url", `{"provider":"openai","url":"https://auth.example/login"}`)
	response := <-result
	var loginBody providerLoginStartResponse
	if err := json.Unmarshal(response.Body.Bytes(), &loginBody); err != nil {
		t.Fatal(err)
	}
	if response.Code != http.StatusOK || loginBody != (providerLoginStartResponse{
		URL: "https://auth.example/login", APIKeyEndpoint: "/api/me/providers/openai/api-key",
	}) {
		t.Fatalf("OAuth response = %d %#v", response.Code, loginBody)
	}
	if response := f.request(providerRouteRequest{http.MethodPost, "/api/me/providers/openai/login", "owner", ""}); response.Code != http.StatusConflict ||
		!strings.Contains(response.Body.String(), `"code":"login_in_progress"`) {
		t.Fatalf("concurrent OAuth response = %d %s", response.Code, response.Body.String())
	}
	f.events["owner"] <- providerEvent("auth_login_end", `{"provider":"openai","success":false}`)
	result = make(chan *httptest.ResponseRecorder, 1)
	go func() {
		result <- f.request(providerRouteRequest{http.MethodPost, "/api/me/providers/anthropic/login", "editor", ""})
	}()
	if command := <-f.commands; command != (omorpc.LoginStart{SessionID: "rpc-test", Provider: "anthropic"}) {
		t.Fatalf("remote OAuth command = %#v", command)
	}
	f.events["editor"] <- providerEvent("auth_login_url", `{"provider":"anthropic","url":"http://127.0.0.1:4312/callback"}`)
	response = <-result
	loginBody = providerLoginStartResponse{}
	if err := json.Unmarshal(response.Body.Bytes(), &loginBody); err != nil {
		t.Fatal(err)
	}
	if response.Code != http.StatusOK || loginBody != (providerLoginStartResponse{
		URL: "http://127.0.0.1:4312/callback", APIKeyEndpoint: "/api/me/providers/anthropic/api-key", LocalCallback: true,
	}) {
		t.Fatalf("local callback response = %d %s", response.Code, response.Body.String())
	}
}

func TestProviderLoginCancelRouteReleasesTheAuthenticatedUserFlow(t *testing.T) {
	f := newProviderRouteFixture(t, &config.Config{MultiUser: true})
	startResult := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		startResult <- f.request(providerRouteRequest{
			method: http.MethodPost, path: "/api/me/providers/openai/login", user: "owner",
		})
	}()
	if command := <-f.commands; command != (omorpc.LoginStart{SessionID: "rpc-test", Provider: "openai"}) {
		t.Fatalf("OAuth command = %#v", command)
	}
	f.events["owner"] <- providerEvent("auth_login_url", `{"provider":"openai","url":"https://auth.example/login"}`)
	if response := <-startResult; response.Code != http.StatusOK {
		t.Fatalf("OAuth start = %d %s, want 200", response.Code, response.Body.String())
	}

	cancelResult := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		cancelResult <- f.request(providerRouteRequest{
			method: http.MethodPost, path: "/api/me/provider-login/cancel", user: "owner",
		})
	}()
	select {
	case response := <-cancelResult:
		t.Fatalf("provider login cancel = %d %s before a cancel command", response.Code, response.Body.String())
	case command := <-f.commands:
		if command != (omorpc.LoginCancel{SessionID: "rpc-test", Provider: "openai"}) {
			t.Fatalf("cancel command = %#v, want the active user's provider", command)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("provider login cancel did not reach the active flow")
	}
	f.events["owner"] <- providerEvent("auth_login_end", `{"provider":"openai","success":false}`)
	select {
	case response := <-cancelResult:
		if response.Code != http.StatusNoContent {
			t.Fatalf("provider login cancel = %d %s, want 204", response.Code, response.Body.String())
		}
	case <-time.After(2 * time.Second):
		t.Fatal("provider login cancel did not wait for the login flow to close")
	}
	if response := f.request(providerRouteRequest{
		method: http.MethodPost, path: "/api/me/provider-login/cancel", user: "owner",
	}); response.Code != http.StatusNoContent {
		t.Fatalf("idle provider login cancel = %d %s, want 204", response.Code, response.Body.String())
	}
}

func TestProviderLogoutRouteReturnsNoContent(t *testing.T) {
	f := newProviderRouteFixture(t, &config.Config{MultiUser: true})
	response := f.request(providerRouteRequest{http.MethodDelete, "/api/me/providers/anthropic", "owner", ""})
	if response.Code != http.StatusNoContent || <-f.acquired != "owner" {
		t.Fatalf("provider logout = %d %s, wrong user routed", response.Code, response.Body.String())
	}
	if command := <-f.commands; command != (omorpc.Logout{SessionID: "rpc-test", Provider: "anthropic"}) {
		t.Fatalf("logout command = %#v", command)
	}
}
