package api

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/auth"
	"github.com/DevNewbie1826/omo-webchat/internal/config"
	"github.com/DevNewbie1826/omo-webchat/internal/cursorstore"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/oidc"
	"github.com/DevNewbie1826/omo-webchat/internal/oidc/oidctest"
)

const (
	oidcTestClientID     = "webchat"
	oidcTestClientSecret = "s3cret-client-value"
	oidcTestPublicURL    = "http://127.0.0.1:8080"
)

var oidcTestUsers = []oidctest.User{
	{Subject: "alice-sub", Email: "Alice@Example.com", EmailVerified: true, Name: "Alice"},
	{Subject: "bob-sub", Email: "bob@example.com", EmailVerified: true, Name: "Bob"},
	{Subject: "unverified-sub", Email: "root@example.com", EmailVerified: false, Name: "Mallory"},
}

type oidcClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *oidcClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.now }

func (c *oidcClock) Advance(d time.Duration) { c.mu.Lock(); c.now = c.now.Add(d); c.mu.Unlock() }

type oidcLogBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *oidcLogBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *oidcLogBuffer) String() string { b.mu.Lock(); defer b.mu.Unlock(); return b.buf.String() }

type oidcHarnessOptions struct {
	publicURL    string
	registration string
	adminEmails  []string
	password     string
	oidcOnly     bool
	multiUser    bool
}

type oidcHarness struct {
	t          *testing.T
	clock      *oidcClock
	idp        *oidctest.IdP
	server     *Server
	login      *oidcLogin
	identities *identity.Store
	sessions   *auth.SessionStore
	cfg        *config.Config
	logs       *oidcLogBuffer
}

// newOIDCHarness runs the real server handler in sso-dev shape against an
// in-process fake IdP and waits for discovery to finish.
func newOIDCHarness(t *testing.T, opts oidcHarnessOptions) *oidcHarness {
	t.Helper()
	clock := &oidcClock{now: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)}
	idp, idpServer := oidctest.NewServer(t, oidctest.Config{ClientID: oidcTestClientID, ClientSecret: oidcTestClientSecret, Users: oidcTestUsers, Now: clock.Now})
	h := buildOIDCHarness(t, opts, idp, idpServer.URL, oidc.Clock{Now: clock.Now})
	h.clock = clock
	waitOIDCReady(t, h.login)
	return h
}

func buildOIDCHarness(t *testing.T, opts oidcHarnessOptions, idp *oidctest.IdP, issuer string, clock oidc.Clock) *oidcHarness {
	t.Helper()
	dir := t.TempDir()
	cursors, err := cursorstore.Open(filepath.Join(dir, "state-v2.json"))
	if err != nil {
		t.Fatal(err)
	}
	identities, err := openIdentityStore(filepath.Join(dir, "identity-v1.json"), cursors)
	if err != nil {
		t.Fatal(err)
	}
	logs := &oidcLogBuffer{}
	logger := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	if opts.publicURL == "" {
		opts.publicURL = oidcTestPublicURL
	}
	if opts.registration == "" {
		opts.registration = config.RegistrationOpen
	}
	cfg := &config.Config{
		Root: dir, Password: opts.password, PublicURL: opts.publicURL,
		OIDCIssuer: issuer, OIDCClientID: oidcTestClientID, OIDCClientSecret: oidcTestClientSecret,
		OIDCScopes: []string{"openid", "email", "profile"}, Registration: opts.registration,
		AdminEmails: opts.adminEmails, OIDCOnly: opts.oidcOnly, MultiUser: opts.multiUser,
	}
	sessions := auth.NewSessionStore(t.Context(), opts.password, logger)
	authorizer := identity.NewAuthorizer(identities, func(projectID string) bool {
		_, err := cursors.GetWorkspace(projectID)
		return err == nil
	})
	server := New(t.Context(), cfg, cursors, sessions, nil, http.NotFoundHandler(), logger, WithIdentity(identities, authorizer))
	login, err := newOIDCLogin(cfg, logger, clock)
	if err != nil {
		t.Fatal(err)
	}
	server.oidc = login
	go login.rp.Run(t.Context())
	return &oidcHarness{t: t, idp: idp, server: server, login: login, identities: identities, sessions: sessions, cfg: cfg, logs: logs}
}

func waitOIDCReady(t *testing.T, login *oidcLogin) {
	t.Helper()
	select {
	case <-login.rp.Ready():
	case <-time.After(10 * time.Second):
		t.Fatal("OIDC discovery did not become ready")
	}
}

func (h *oidcHarness) do(req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.server.Handler().ServeHTTP(rec, req)
	return rec
}

type oidcAttempt struct {
	authorizeURL *url.URL
	txn          *http.Cookie
	state        string
	nonce        string
}

func (h *oidcHarness) beginLogin(returnTo string) oidcAttempt {
	h.t.Helper()
	target := "/api/auth/oidc/login"
	if returnTo != "" {
		target += "?return_to=" + url.QueryEscape(returnTo)
	}
	rec := h.do(httptest.NewRequest(http.MethodGet, target, nil))
	if rec.Code != http.StatusFound {
		h.t.Fatalf("login status = %d, want 302: %s", rec.Code, rec.Body.String())
	}
	location, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		h.t.Fatal(err)
	}
	var txn *http.Cookie
	for _, cookie := range rec.Result().Cookies() {
		if strings.HasPrefix(cookie.Name, "th_oidc_") {
			txn = cookie
		}
	}
	if txn == nil {
		h.t.Fatalf("login set no th_oidc_ transaction cookie: %v", rec.Result().Cookies())
	}
	return oidcAttempt{authorizeURL: location, txn: txn, state: location.Query().Get("state"), nonce: location.Query().Get("nonce")}
}

// authorize visits the fake IdP's authorization endpoint like a browser and
// returns the callback URL it redirects to.
func (h *oidcHarness) authorize(attempt oidcAttempt, loginHint string) *url.URL {
	h.t.Helper()
	target := *attempt.authorizeURL
	query := target.Query()
	if loginHint != "" {
		query.Set("login_hint", loginHint)
	}
	target.RawQuery = query.Encode()
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Get(target.String())
	if err != nil {
		h.t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		body, _ := io.ReadAll(resp.Body)
		h.t.Fatalf("authorize status = %d: %s", resp.StatusCode, body)
	}
	callback, err := url.Parse(resp.Header.Get("Location"))
	if err != nil {
		h.t.Fatal(err)
	}
	return callback
}

func (h *oidcHarness) callback(callback *url.URL, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, callback.RequestURI(), nil)
	for _, cookie := range cookies {
		req.AddCookie(&http.Cookie{Name: cookie.Name, Value: cookie.Value})
	}
	return h.do(req)
}

// signIn runs the whole browser flow for one fake-IdP user and returns the
// callback response and the session cookie it set.
func (h *oidcHarness) signIn(loginHint, returnTo string) (*httptest.ResponseRecorder, *http.Cookie) {
	h.t.Helper()
	attempt := h.beginLogin(returnTo)
	rec := h.callback(h.authorize(attempt, loginHint), attempt.txn)
	if rec.Code != http.StatusOK {
		h.t.Fatalf("callback status = %d, want 200 redirect page; Location %q", rec.Code, rec.Header().Get("Location"))
	}
	session := sessionCookieOf(rec)
	if session == nil {
		h.t.Fatalf("callback set no session cookie: %v", rec.Result().Cookies())
	}
	return rec, session
}

func (h *oidcHarness) authCheck(session *http.Cookie) (int, map[string]any) {
	h.t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/auth/check", nil)
	req.AddCookie(&http.Cookie{Name: session.Name, Value: session.Value})
	rec := h.do(req)
	var body map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	return rec.Code, body
}

func sessionCookieOf(rec *httptest.ResponseRecorder) *http.Cookie {
	for _, cookie := range rec.Result().Cookies() {
		if (cookie.Name == auth.CookieName || cookie.Name == auth.SecureCookieName) && cookie.MaxAge > 0 {
			return cookie
		}
	}
	return nil
}

func responseCookie(rec *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == name {
			return cookie
		}
	}
	return nil
}

func TestOIDCSignInCreatesUserSessionAndRedirects(t *testing.T) {
	h := newOIDCHarness(t, oidcHarnessOptions{})
	attempt := h.beginLogin("/chats/abc?pane=1&x=2")

	query := attempt.authorizeURL.Query()
	if got := attempt.authorizeURL.Scheme + "://" + attempt.authorizeURL.Host + attempt.authorizeURL.Path; got != h.cfg.OIDCIssuer+"/authorize" {
		t.Fatalf("authorization endpoint = %q", got)
	}
	for key, want := range map[string]string{
		"client_id": oidcTestClientID, "redirect_uri": oidcTestPublicURL + "/api/auth/oidc/callback",
		"response_type": "code", "scope": "openid email profile", "code_challenge_method": "S256",
	} {
		if got := query.Get(key); got != want {
			t.Fatalf("authorize %s = %q, want %q", key, got, want)
		}
	}
	if len(attempt.state) != 43 || len(attempt.nonce) != 43 || attempt.state == attempt.nonce || query.Get("code_challenge") == "" {
		t.Fatalf("state/nonce/challenge = %q/%q/%q, want two distinct 32-byte base64url values and a challenge", attempt.state, attempt.nonce, query.Get("code_challenge"))
	}
	txn := attempt.txn
	if txn.Name != "th_oidc_"+attempt.state[:8] || !txn.HttpOnly || txn.SameSite != http.SameSiteLaxMode ||
		txn.Path != "/api/auth/oidc/callback" || txn.MaxAge != 600 || txn.Secure {
		t.Fatalf("transaction cookie = %+v", txn)
	}
	if strings.Contains(txn.Value, attempt.state) || strings.Contains(txn.Value, attempt.nonce) {
		t.Fatal("transaction cookie carries the state or nonce in plaintext")
	}

	rec := h.callback(h.authorize(attempt, ""), attempt.txn)
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("callback = %d %q, want 200 HTML redirect page", rec.Code, rec.Header().Get("Content-Type"))
	}
	if !strings.Contains(rec.Body.String(), `url=/chats/abc?pane=1&amp;x=2"`) {
		t.Fatalf("redirect page does not target the escaped return_to: %s", rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("callback headers = %v, want no-store and no-referrer", rec.Header())
	}
	if cleared := responseCookie(rec, txn.Name); cleared == nil || cleared.MaxAge >= 0 || cleared.Path != txn.Path {
		t.Fatalf("callback did not clear the transaction cookie: %+v", cleared)
	}
	session := sessionCookieOf(rec)
	if session == nil || session.Name != auth.CookieName || !session.HttpOnly || session.SameSite != http.SameSiteStrictMode ||
		session.Path != "/" || session.Secure || session.MaxAge != int(auth.SessionTTL.Seconds()) {
		t.Fatalf("session cookie = %+v", session)
	}

	link, ok := h.identities.Identity(h.cfg.OIDCIssuer, "alice-sub")
	if !ok {
		t.Fatal("no identity linked for (issuer, alice-sub)")
	}
	user, _ := h.identities.User(link.UserID)
	if user.Email != "alice@example.com" || !user.EmailVerified || user.DisplayName != "Alice" || user.Admin ||
		!user.LastLoginAt.Equal(h.clock.Now()) {
		t.Fatalf("signed-in user = %+v", user)
	}
	if status, body := h.authCheck(session); status != http.StatusOK || body["userId"] != link.UserID ||
		body["displayName"] != "Alice" || body["admin"] != false || body["mode"] != "sso-dev" {
		t.Fatalf("auth/check = %d %v", status, body)
	}

	h.clock.Advance(time.Hour)
	h.idp.SetTokenHook(func(claims map[string]any) { claims["email"] = "alice@new.example"; claims["name"] = "Alice B" })
	_, second := h.signIn("", "")
	if status, body := h.authCheck(second); status != http.StatusOK || body["userId"] != link.UserID || body["displayName"] != "Alice B" {
		t.Fatalf("returning sign-in auth/check = %d %v, want the same user with a refreshed name", status, body)
	}
	if refreshed, _ := h.identities.User(link.UserID); refreshed.Email != "alice@new.example" || !refreshed.LastLoginAt.Equal(h.clock.Now()) {
		t.Fatalf("returning user = %+v, want refreshed email and last login", refreshed)
	}
}

func TestOIDCHTTPSPublicURLHardensCookies(t *testing.T) {
	h := newOIDCHarness(t, oidcHarnessOptions{publicURL: "https://chat.example"})
	attempt := h.beginLogin("/")
	if !attempt.txn.Secure || attempt.txn.SameSite != http.SameSiteLaxMode {
		t.Fatalf("transaction cookie = %+v, want Secure", attempt.txn)
	}
	if got := attempt.authorizeURL.Query().Get("redirect_uri"); got != "https://chat.example/api/auth/oidc/callback" {
		t.Fatalf("redirect_uri = %q", got)
	}
	rec := h.callback(h.authorize(attempt, ""), attempt.txn)
	if cleared := responseCookie(rec, attempt.txn.Name); cleared == nil || !cleared.Secure {
		t.Fatalf("transaction cookie clearing = %+v, want Secure", cleared)
	}
	session := sessionCookieOf(rec)
	if session == nil || session.Name != auth.SecureCookieName || !session.Secure || session.Path != "/" || session.Domain != "" ||
		!session.HttpOnly || session.SameSite != http.SameSiteStrictMode {
		t.Fatalf("session cookie = %+v, want __Host- Secure host-only cookie", session)
	}
	if status, _ := h.authCheck(session); status != http.StatusOK {
		t.Fatalf("auth/check with the __Host- cookie = %d, want 200", status)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/logout", nil)
	req.AddCookie(&http.Cookie{Name: session.Name, Value: session.Value})
	logout := h.do(req)
	if cleared := responseCookie(logout, auth.SecureCookieName); logout.Code != http.StatusOK || cleared == nil || cleared.MaxAge >= 0 || !cleared.Secure || cleared.Path != "/" {
		t.Fatalf("logout = %d, cleared cookie %+v", logout.Code, cleared)
	}
}

func TestOIDCLogoutRevokesSessionAndReturnsEndSessionURL(t *testing.T) {
	h := newOIDCHarness(t, oidcHarnessOptions{})
	_, session := h.signIn("", "")

	req := httptest.NewRequest(http.MethodPost, "/api/logout", nil)
	req.AddCookie(&http.Cookie{Name: session.Name, Value: session.Value})
	rec := h.do(req)
	if rec.Code != http.StatusOK {
		t.Fatalf("logout status = %d: %s", rec.Code, rec.Body.String())
	}
	if cleared := responseCookie(rec, auth.CookieName); cleared == nil || cleared.MaxAge >= 0 {
		t.Fatalf("logout did not clear the session cookie: %+v", cleared)
	}
	var body struct {
		Status   string `json:"status"`
		Redirect string `json:"redirect"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	redirect, err := url.Parse(body.Redirect)
	if err != nil || body.Status != "ok" || redirect.Scheme+"://"+redirect.Host+redirect.Path != h.cfg.OIDCIssuer+"/logout" {
		t.Fatalf("logout body = %+v, want end_session redirect", body)
	}
	if q := redirect.Query(); q.Get("client_id") != oidcTestClientID || q.Get("post_logout_redirect_uri") != oidcTestPublicURL+"/login" || q.Has("id_token_hint") {
		t.Fatalf("end_session query = %v", q)
	}
	if _, ok := h.sessions.Validate(session.Value); ok {
		t.Fatal("session token still valid after logout")
	}
	if status, _ := h.authCheck(session); status != http.StatusUnauthorized {
		t.Fatalf("auth/check after logout = %d, want 401", status)
	}
}

func TestOIDCCallbackRevokesPresentedSession(t *testing.T) {
	h := newOIDCHarness(t, oidcHarnessOptions{})
	_, alice := h.signIn("alice-sub", "")

	attempt := h.beginLogin("/")
	rec := h.callback(h.authorize(attempt, "bob-sub"), attempt.txn, alice)
	bob := sessionCookieOf(rec)
	if rec.Code != http.StatusOK || bob == nil || bob.Value == alice.Value {
		t.Fatalf("callback = %d, session %+v, want a fresh token", rec.Code, bob)
	}
	if _, ok := h.sessions.Validate(alice.Value); ok {
		t.Fatal("pre-existing session presented at the callback stayed valid (fixation)")
	}
}

type manualWait struct {
	delay time.Duration
	fire  chan time.Time
}

type manualAfter struct{ waits chan manualWait }

func (m *manualAfter) After(d time.Duration) <-chan time.Time {
	fire := make(chan time.Time, 1)
	m.waits <- manualWait{delay: d, fire: fire}
	return fire
}

func (m *manualAfter) next(t *testing.T) manualWait {
	t.Helper()
	select {
	case wait := <-m.waits:
		return wait
	case <-time.After(10 * time.Second):
		t.Fatal("discovery loop never scheduled a retry")
		return manualWait{}
	}
}

func TestOIDCLoginAnswers503UntilDiscoverySucceeds(t *testing.T) {
	clock := &oidcClock{now: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)}
	idp, idpServer := oidctest.NewServer(t, oidctest.Config{ClientID: oidcTestClientID, ClientSecret: oidcTestClientSecret, Users: oidcTestUsers, Now: clock.Now})
	idp.SetDiscoveryDown(true)
	after := &manualAfter{waits: make(chan manualWait)}
	h := buildOIDCHarness(t, oidcHarnessOptions{}, idp, idpServer.URL, oidc.Clock{Now: clock.Now, After: after.After})

	first := after.next(t)
	rec := h.do(httptest.NewRequest(http.MethodGet, "/api/auth/oidc/login", nil))
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"code":"idp_unavailable"`) {
		t.Fatalf("login while discovery fails = %d %s, want 503 idp_unavailable", rec.Code, rec.Body.String())
	}
	if len(rec.Result().Cookies()) != 0 {
		t.Fatalf("unavailable login set cookies: %v", rec.Result().Cookies())
	}
	first.fire <- time.Time{}
	second := after.next(t)
	if first.delay != time.Second || second.delay != 2*time.Second {
		t.Fatalf("retry delays = %v, %v, want 1s then 2s backoff", first.delay, second.delay)
	}

	idp.SetDiscoveryDown(false)
	second.fire <- time.Time{}
	waitOIDCReady(t, h.login)
	if rec := h.do(httptest.NewRequest(http.MethodGet, "/api/auth/oidc/login", nil)); rec.Code != http.StatusFound {
		t.Fatalf("login after discovery recovered = %d, want 302", rec.Code)
	}
}

func TestOIDCLogsNoSecrets(t *testing.T) {
	h := newOIDCHarness(t, oidcHarnessOptions{})
	attempt := h.beginLogin("/")
	callback := h.authorize(attempt, "")
	rec := h.callback(callback, attempt.txn)
	session := sessionCookieOf(rec)
	if session == nil {
		t.Fatalf("callback = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	replay := h.callback(callback, attempt.txn)
	if replay.Header().Get("Location") != "/login?error=expired" {
		t.Fatalf("replay Location = %q", replay.Header().Get("Location"))
	}
	h.idp.SetTokenHook(func(claims map[string]any) { claims["nonce"] = "forged" })
	bad := h.beginLogin("/")
	_ = h.callback(h.authorize(bad, ""), bad.txn)

	logs := h.logs.String()
	if !strings.Contains(logs, "invalid_token") {
		t.Fatalf("rejections were not logged server-side:\n%s", logs)
	}
	for label, secret := range map[string]string{
		"client secret": oidcTestClientSecret, "authorization code": callback.Query().Get("code"),
		"state": attempt.state, "nonce": attempt.nonce, "session token": session.Value,
		"transaction cookie": attempt.txn.Value, "JWT": "eyJ",
	} {
		if strings.Contains(logs, secret) {
			t.Fatalf("logs contain the %s:\n%s", label, logs)
		}
	}
}
