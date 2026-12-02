// Package oidctest is an in-process fake OpenID Connect provider for tests and
// the test/fakeidp binary: discovery, JWKS, an auto-approving authorization
// endpoint with PKCE, a token endpoint that signs RS256 ID tokens with a
// per-process key, and an end-session endpoint. Claims are controllable so
// tests can produce every verification failure.
package oidctest

import (
	"crypto/rand"
	"crypto/rsa"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

const keyID = "fakeidp-1"

// User is one account the fake IdP signs in.
type User struct {
	Subject       string
	Email         string
	EmailVerified bool
	Name          string
}

// Config describes the fake provider. Issuer must be the URL it is served at.
type Config struct {
	Issuer       string
	ClientID     string
	ClientSecret string
	Users        []User
	// Now drives iat/exp of issued tokens; nil means time.Now.
	Now func() time.Time
}

// TokenHook may rewrite the claims of the next ID tokens before signing.
type TokenHook func(claims map[string]any)

type grant struct {
	user        User
	nonce       string
	challenge   string
	redirectURI string
}

// IdP is the fake provider; it is an http.Handler.
type IdP struct {
	cfg Config
	key *rsa.PrivateKey
	mux *http.ServeMux

	mu             sync.Mutex
	codes          map[string]grant
	discoveryDown  bool
	authorizeError string
	omitIDToken    bool
	hook           TokenHook
	tokenRequests  int
}

// New builds a fake provider with a fresh RSA signing key.
func New(cfg Config) (*IdP, error) {
	if cfg.Issuer == "" || cfg.ClientID == "" || len(cfg.Users) == 0 {
		return nil, errors.New("oidctest: issuer, client id and at least one user are required")
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, fmt.Errorf("oidctest: generate signing key: %w", err)
	}
	p := &IdP{cfg: cfg, key: key, mux: http.NewServeMux(), codes: map[string]grant{}}
	p.mux.HandleFunc("GET /.well-known/openid-configuration", p.discovery)
	p.mux.HandleFunc("GET /jwks", p.jwks)
	p.mux.HandleFunc("GET /authorize", p.authorize)
	p.mux.HandleFunc("POST /token", p.token)
	p.mux.HandleFunc("GET /select", p.selectUser)
	p.mux.HandleFunc("GET /logout", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("signed out\n"))
	})
	return p, nil
}

// NewServer serves a fake provider from an httptest server whose URL is the
// issuer; the server closes when the test ends.
func NewServer(t testing.TB, cfg Config) (*IdP, *httptest.Server) {
	t.Helper()
	var handler http.Handler = http.NotFoundHandler()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { handler.ServeHTTP(w, r) }))
	t.Cleanup(server.Close)
	cfg.Issuer = server.URL
	idp, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	handler = idp
	return idp, server
}

func (p *IdP) ServeHTTP(w http.ResponseWriter, r *http.Request) { p.mux.ServeHTTP(w, r) }

// SetDiscoveryDown makes discovery answer 503 while down is true.
func (p *IdP) SetDiscoveryDown(down bool) { p.mu.Lock(); p.discoveryDown = down; p.mu.Unlock() }

// SetAuthorizeError makes the authorization endpoint redirect back with the
// given OAuth error code instead of a code; "" restores normal behaviour.
func (p *IdP) SetAuthorizeError(code string) { p.mu.Lock(); p.authorizeError = code; p.mu.Unlock() }

// SetOmitIDToken makes the token endpoint leave out id_token.
func (p *IdP) SetOmitIDToken(omit bool) { p.mu.Lock(); p.omitIDToken = omit; p.mu.Unlock() }

// SetTokenHook installs a claims rewrite applied to every issued ID token.
func (p *IdP) SetTokenHook(hook TokenHook) { p.mu.Lock(); p.hook = hook; p.mu.Unlock() }

// TokenRequests reports how many token requests reached the endpoint.
func (p *IdP) TokenRequests() int { p.mu.Lock(); defer p.mu.Unlock(); return p.tokenRequests }

func (p *IdP) discovery(w http.ResponseWriter, _ *http.Request) {
	p.mu.Lock()
	down := p.discoveryDown
	p.mu.Unlock()
	if down {
		http.Error(w, "discovery unavailable", http.StatusServiceUnavailable)
		return
	}
	issuer := p.cfg.Issuer
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                                         issuer,
		"authorization_endpoint":                         issuer + "/authorize",
		"token_endpoint":                                 issuer + "/token",
		"jwks_uri":                                       issuer + "/jwks",
		"end_session_endpoint":                           issuer + "/logout",
		"response_types_supported":                       []string{"code"},
		"subject_types_supported":                        []string{"public"},
		"id_token_signing_alg_values_supported":          []string{"RS256"},
		"code_challenge_methods_supported":               []string{"S256"},
		"authorization_response_iss_parameter_supported": true,
	})
}

func (p *IdP) jwks(w http.ResponseWriter, _ *http.Request) {
	pub := p.key.PublicKey
	writeJSON(w, http.StatusOK, map[string]any{"keys": []map[string]string{{
		"kty": "RSA", "alg": "RS256", "use": "sig", "kid": keyID,
		"n": b64(pub.N.Bytes()), "e": b64(big.NewInt(int64(pub.E)).Bytes()),
	}}})
}

// selectUser stores the chosen account in a cookie so a curl cookie jar can
// sign in as a specific user without a login form.
func (p *IdP) selectUser(w http.ResponseWriter, r *http.Request) {
	if _, ok := p.user(r.URL.Query().Get("user")); !ok {
		http.Error(w, "unknown user", http.StatusNotFound)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: "fakeidp_user", Value: r.URL.Query().Get("user"), Path: "/", HttpOnly: true})
	_, _ = w.Write([]byte("selected\n"))
}

func (p *IdP) user(hint string) (User, bool) {
	if hint == "" {
		return p.cfg.Users[0], true
	}
	for _, user := range p.cfg.Users {
		if user.Subject == hint || strings.EqualFold(user.Email, hint) {
			return user, true
		}
	}
	return User{}, false
}

func (p *IdP) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	redirectURI := q.Get("redirect_uri")
	target, err := url.Parse(redirectURI)
	if err != nil || redirectURI == "" || q.Get("client_id") != p.cfg.ClientID || q.Get("response_type") != "code" {
		http.Error(w, "invalid authorization request", http.StatusBadRequest)
		return
	}
	if q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" {
		http.Error(w, "PKCE S256 required", http.StatusBadRequest)
		return
	}
	hint := q.Get("login_hint")
	if cookie, err := r.Cookie("fakeidp_user"); hint == "" && err == nil {
		hint = cookie.Value
	}
	user, ok := p.user(hint)
	if !ok {
		http.Error(w, "unknown user", http.StatusNotFound)
		return
	}
	values := target.Query()
	values.Set("state", q.Get("state"))
	values.Set("iss", p.cfg.Issuer)
	p.mu.Lock()
	authorizeError := p.authorizeError
	if authorizeError == "" {
		code := b64(randomBytes())
		p.codes[code] = grant{user: user, nonce: q.Get("nonce"), challenge: q.Get("code_challenge"), redirectURI: redirectURI}
		values.Set("code", code)
	}
	p.mu.Unlock()
	if authorizeError != "" {
		values.Set("error", authorizeError)
		values.Set("error_description", "the user <script>denied</script> access")
	}
	target.RawQuery = values.Encode()
	http.Redirect(w, r, target.String(), http.StatusFound)
}
