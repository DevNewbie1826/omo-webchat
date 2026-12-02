package api

import (
	"bytes"
	"encoding/base64"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/auth"
	"github.com/DevNewbie1826/omo-webchat/internal/config"
)

func requireLoginError(t *testing.T, rec *httptest.ResponseRecorder, code string) {
	t.Helper()
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login?error="+code {
		t.Fatalf("callback = %d Location %q, want 303 /login?error=%s", rec.Code, rec.Header().Get("Location"), code)
	}
	if session := sessionCookieOf(rec); session != nil {
		t.Fatalf("rejected callback set a session cookie: %+v", session)
	}
}

func withQuery(u *url.URL, key, value string) *url.URL {
	copied := *u
	query := copied.Query()
	query.Set(key, value)
	copied.RawQuery = query.Encode()
	return &copied
}

func TestOIDCCallbackRejections(t *testing.T) {
	tests := []struct {
		name string
		code string
		run  func(h *oidcHarness) *httptest.ResponseRecorder
	}{
		{"missing transaction cookie", "expired", func(h *oidcHarness) *httptest.ResponseRecorder {
			attempt := h.beginLogin("/")
			return h.callback(h.authorize(attempt, ""))
		}},
		{"state shorter than the cookie prefix", "expired", func(h *oidcHarness) *httptest.ResponseRecorder {
			return h.callback(&url.URL{Path: "/api/auth/oidc/callback", RawQuery: "state=abc&code=x"})
		}},
		{"expired transaction", "expired", func(h *oidcHarness) *httptest.ResponseRecorder {
			attempt := h.beginLogin("/")
			callback := h.authorize(attempt, "")
			h.clock.Advance(10*time.Minute + time.Second)
			return h.callback(callback, attempt.txn)
		}},
		{"tampered transaction cookie", "expired", func(h *oidcHarness) *httptest.ResponseRecorder {
			attempt := h.beginLogin("/")
			raw, err := base64.RawURLEncoding.DecodeString(attempt.txn.Value)
			if err != nil {
				h.t.Fatal(err)
			}
			raw[len(raw)/2] ^= 0x40
			tampered := &http.Cookie{Name: attempt.txn.Name, Value: base64.RawURLEncoding.EncodeToString(raw)}
			return h.callback(h.authorize(attempt, ""), tampered)
		}},
		{"replayed callback with the same cookie", "expired", func(h *oidcHarness) *httptest.ResponseRecorder {
			attempt := h.beginLogin("/")
			callback := h.authorize(attempt, "")
			if first := h.callback(callback, attempt.txn); first.Code != http.StatusOK {
				h.t.Fatalf("first callback = %d", first.Code)
			}
			requests := h.idp.TokenRequests()
			replay := h.callback(callback, attempt.txn)
			if h.idp.TokenRequests() != requests {
				h.t.Fatal("replayed callback reached the token endpoint")
			}
			return replay
		}},
		{"callback CSRF: attacker's callback URL in the victim's browser", "expired", func(h *oidcHarness) *httptest.ResponseRecorder {
			attacker := h.beginLogin("/")
			attackerCallback := h.authorize(attacker, "bob-sub")
			victim := h.beginLogin("/")
			return h.callback(attackerCallback, victim.txn)
		}},
		{"state differs after the cookie prefix", "state_mismatch", func(h *oidcHarness) *httptest.ResponseRecorder {
			attempt := h.beginLogin("/")
			forged := withQuery(h.authorize(attempt, ""), "state", attempt.state[:8]+strings.Repeat("A", 35))
			requests := h.idp.TokenRequests()
			rec := h.callback(forged, attempt.txn)
			if h.idp.TokenRequests() != requests {
				h.t.Fatal("state mismatch reached the token endpoint")
			}
			return rec
		}},
		{"IdP error parameter", "idp_error", func(h *oidcHarness) *httptest.ResponseRecorder {
			h.idp.SetAuthorizeError("access_denied")
			attempt := h.beginLogin("/")
			return h.callback(h.authorize(attempt, ""), attempt.txn)
		}},
		{"RFC 9207 iss parameter from another issuer", "idp_error", func(h *oidcHarness) *httptest.ResponseRecorder {
			attempt := h.beginLogin("/")
			return h.callback(withQuery(h.authorize(attempt, ""), "iss", "https://evil.example"), attempt.txn)
		}},
		{"code rejected by the token endpoint", "exchange_failed", func(h *oidcHarness) *httptest.ResponseRecorder {
			attempt := h.beginLogin("/")
			return h.callback(withQuery(h.authorize(attempt, ""), "code", "forged-code"), attempt.txn)
		}},
		{"token response without id_token", "invalid_token", func(h *oidcHarness) *httptest.ResponseRecorder {
			h.idp.SetOmitIDToken(true)
			attempt := h.beginLogin("/")
			return h.callback(h.authorize(attempt, ""), attempt.txn)
		}},
	}
	claimCases := []struct {
		name   string
		mutate func(claims map[string]any)
	}{
		{"nonce from another login", func(c map[string]any) { c["nonce"] = "another-login-nonce" }},
		{"missing nonce", func(c map[string]any) { delete(c, "nonce") }},
		{"audience of another client", func(c map[string]any) { c["aud"] = "other-client"; c["azp"] = "other-client" }},
		{"issuer of another provider", func(c map[string]any) { c["iss"] = "https://evil.example" }},
		{"expired id token", func(c map[string]any) { c["exp"] = time.Date(2026, 12, 1, 11, 0, 0, 0, time.UTC).Unix() }},
		{"multiple audiences without azp", func(c map[string]any) { c["aud"] = []string{oidcTestClientID, "other"}; delete(c, "azp") }},
		{"azp naming another client", func(c map[string]any) { c["azp"] = "other-client" }},
		{"empty subject", func(c map[string]any) { c["sub"] = "" }},
		{"subject longer than 255 bytes", func(c map[string]any) { c["sub"] = strings.Repeat("s", 256) }},
	}
	for _, cc := range claimCases {
		tests = append(tests, struct {
			name string
			code string
			run  func(h *oidcHarness) *httptest.ResponseRecorder
		}{"id token: " + cc.name, "invalid_token", func(h *oidcHarness) *httptest.ResponseRecorder {
			h.idp.SetTokenHook(cc.mutate)
			attempt := h.beginLogin("/")
			rec := h.callback(h.authorize(attempt, ""), attempt.txn)
			if _, ok := h.identities.Identity(h.cfg.OIDCIssuer, "alice-sub"); ok {
				h.t.Fatal("a rejected id token linked an identity")
			}
			return rec
		}})
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newOIDCHarness(t, oidcHarnessOptions{})
			requireLoginError(t, tt.run(h), tt.code)
		})
	}
}

func TestOIDCCallbackClearsTheTransactionCookieOnRejection(t *testing.T) {
	h := newOIDCHarness(t, oidcHarnessOptions{})
	h.idp.SetAuthorizeError("access_denied")
	attempt := h.beginLogin("/")
	rec := h.callback(h.authorize(attempt, ""), attempt.txn)
	requireLoginError(t, rec, "idp_error")
	if cleared := responseCookie(rec, attempt.txn.Name); cleared == nil || cleared.MaxAge >= 0 || cleared.Path != "/api/auth/oidc/callback" {
		t.Fatalf("rejected callback left the transaction cookie: %+v", cleared)
	}
}

func TestOIDCAdmission(t *testing.T) {
	t.Run("invite registration rejects unknown users", func(t *testing.T) {
		h := newOIDCHarness(t, oidcHarnessOptions{registration: config.RegistrationInvite})
		attempt := h.beginLogin("/")
		requireLoginError(t, h.callback(h.authorize(attempt, "bob-sub"), attempt.txn), "not_invited")
		if _, ok := h.identities.Identity(h.cfg.OIDCIssuer, "bob-sub"); ok {
			t.Fatal("rejected user was linked anyway")
		}
	})
	t.Run("verified admin email is admitted as admin", func(t *testing.T) {
		h := newOIDCHarness(t, oidcHarnessOptions{registration: config.RegistrationInvite, adminEmails: []string{"alice@example.com"}})
		_, session := h.signIn("alice-sub", "")
		if status, body := h.authCheck(session); status != http.StatusOK || body["admin"] != true {
			t.Fatalf("auth/check = %d %v, want admin", status, body)
		}
	})
	t.Run("string email_verified claim is honoured", func(t *testing.T) {
		h := newOIDCHarness(t, oidcHarnessOptions{registration: config.RegistrationInvite, adminEmails: []string{"bob@example.com"}})
		h.idp.SetTokenHook(func(c map[string]any) { c["email_verified"] = "true" })
		_, session := h.signIn("bob-sub", "")
		if status, body := h.authCheck(session); status != http.StatusOK || body["admin"] != true {
			t.Fatalf("auth/check = %d %v, want admin", status, body)
		}
	})
	t.Run("unverified admin email is not admitted", func(t *testing.T) {
		h := newOIDCHarness(t, oidcHarnessOptions{registration: config.RegistrationInvite, adminEmails: []string{"root@example.com"}})
		attempt := h.beginLogin("/")
		requireLoginError(t, h.callback(h.authorize(attempt, "unverified-sub"), attempt.txn), "not_invited")
	})
	t.Run("disabled user cannot sign in", func(t *testing.T) {
		h := newOIDCHarness(t, oidcHarnessOptions{})
		_, session := h.signIn("alice-sub", "")
		link, _ := h.identities.Identity(h.cfg.OIDCIssuer, "alice-sub")
		user, _ := h.identities.User(link.UserID)
		user.Disabled = true
		if err := h.identities.PutUser(user); err != nil {
			t.Fatal(err)
		}
		attempt := h.beginLogin("/")
		requireLoginError(t, h.callback(h.authorize(attempt, "alice-sub"), attempt.txn), "disabled")
		if status, _ := h.authCheck(session); status != http.StatusUnauthorized {
			t.Fatalf("disabled user's old session auth/check = %d, want 401", status)
		}
	})
}

func TestOIDCReturnToFallsBackToRoot(t *testing.T) {
	h := newOIDCHarness(t, oidcHarnessOptions{})
	for _, returnTo := range []string{"//evil.example/x", "https://evil.example/", "/\\evil.example", "/%2F%2Fevil.example", "/ok\r\nSet-Cookie:x=y"} {
		rec, _ := h.signIn("", returnTo)
		if !strings.Contains(rec.Body.String(), `url=/"`) || strings.Contains(rec.Body.String(), "evil") {
			t.Fatalf("return_to %q produced redirect page %s, want /", returnTo, rec.Body.String())
		}
	}
}

func TestOIDCRoutesAbsentWithoutOIDC(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	sessions := auth.NewSessionStore(t.Context(), "dev123", logger)
	server := &Server{sessions: sessions, bridge: http.NotFoundHandler(), logger: logger}
	for _, target := range []string{"/api/auth/oidc/login?return_to=/", "/api/auth/oidc/callback?state=abcdefghij&code=x"} {
		rec := httptest.NewRecorder()
		server.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s in password-only mode = %d, want 404", target, rec.Code)
		}
	}
}

func TestPasswordLoginGates(t *testing.T) {
	login := func(h *oidcHarness, remoteAddr string, headers map[string]string, password string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/login", bytes.NewBufferString(`{"password":"`+password+`"}`))
		req.RemoteAddr = remoteAddr
		for key, value := range headers {
			req.Header.Set(key, value)
		}
		return h.do(req)
	}
	t.Run("no password configured never authenticates", func(t *testing.T) {
		h := newOIDCHarness(t, oidcHarnessOptions{})
		if rec := login(h, "127.0.0.1:5000", nil, ""); rec.Code != http.StatusUnauthorized || sessionCookieOf(rec) != nil {
			t.Fatalf("empty-password login without a configured password = %d, want 401 and no session", rec.Code)
		}
	})
	t.Run("oidc-only disables password login", func(t *testing.T) {
		h := newOIDCHarness(t, oidcHarnessOptions{password: "dev123", oidcOnly: true})
		if rec := login(h, "127.0.0.1:5000", nil, "dev123"); rec.Code != http.StatusNotFound {
			t.Fatalf("login with --oidc-only = %d, want 404", rec.Code)
		}
	})
	t.Run("multi-user break-glass is loopback only and ignores X-Forwarded-For", func(t *testing.T) {
		h := newOIDCHarness(t, oidcHarnessOptions{password: "dev123", multiUser: true})
		if rec := login(h, "127.0.0.1:5000", nil, "dev123"); rec.Code != http.StatusOK {
			t.Fatalf("loopback break-glass login = %d, want 200", rec.Code)
		}
		if rec := login(h, "10.0.0.5:5000", nil, "dev123"); rec.Code != http.StatusNotFound {
			t.Fatalf("remote break-glass login = %d, want 404", rec.Code)
		}
		spoofed := map[string]string{"X-Forwarded-For": "127.0.0.1", "X-Real-IP": "127.0.0.1"}
		if rec := login(h, "10.0.0.5:5000", spoofed, "dev123"); rec.Code != http.StatusNotFound {
			t.Fatalf("remote login claiming loopback via X-Forwarded-For = %d, want 404", rec.Code)
		}
	})
	t.Run("https public URL hardens the password session cookie", func(t *testing.T) {
		h := newOIDCHarness(t, oidcHarnessOptions{password: "dev123", publicURL: "https://chat.example"})
		rec := login(h, "127.0.0.1:5000", nil, "dev123")
		session := sessionCookieOf(rec)
		if rec.Code != http.StatusOK || session == nil || session.Name != auth.SecureCookieName || !session.Secure {
			t.Fatalf("password login = %d, cookie %+v, want __Host- Secure cookie", rec.Code, session)
		}
	})
}
