package api

import (
	"crypto/subtle"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/oauth2"

	"github.com/DevNewbie1826/omo-webchat/internal/auth"
	"github.com/DevNewbie1826/omo-webchat/internal/config"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/oidc"
)

const (
	oidcCallbackPath    = "/api/auth/oidc/callback"
	oidcTxnCookiePrefix = "th_oidc_"
	oidcTxnTTL          = 10 * time.Minute
	maxInviteTokenBytes = 256
)

// oidcLogin is the SSO sign-in state of one server process: the relying
// party, the in-memory transaction key, and the states already redeemed.
type oidcLogin struct {
	rp     *oidc.RelyingParty
	sealer *oidc.Sealer
	now    func() time.Time

	mu       sync.Mutex
	consumed map[string]time.Time
}

func newOIDCLogin(cfg *config.Config, logger *slog.Logger, clock oidc.Clock) (*oidcLogin, error) {
	sealer, err := oidc.NewSealer()
	if err != nil {
		return nil, err
	}
	now := clock.Now
	if now == nil {
		now = time.Now
	}
	rp := oidc.New(oidc.Config{
		Issuer: cfg.OIDCIssuer, ClientID: cfg.OIDCClientID, ClientSecret: cfg.OIDCClientSecret,
		RedirectURL: cfg.PublicURL + oidcCallbackPath, Scopes: cfg.OIDCScopes, Logger: logger, Clock: clock,
	})
	return &oidcLogin{rp: rp, sealer: sealer, now: now, consumed: map[string]time.Time{}}, nil
}

// consume redeems a transaction once. A stolen cookie replayed with its
// callback URL before it expires is refused even if the IdP reissues codes.
func (l *oidcLogin) consume(txn oidc.Txn) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	for state, expiresAt := range l.consumed {
		if !now.Before(expiresAt) {
			delete(l.consumed, state)
		}
	}
	if _, used := l.consumed[txn.State]; used {
		return false
	}
	l.consumed[txn.State] = txn.ExpiresAt
	return true
}

func oidcTxnCookieName(state string) string { return oidcTxnCookiePrefix + state[:8] }

func (s *Server) oidcTxnCookie(name, value string, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name: name, Value: value, Path: oidcCallbackPath, MaxAge: maxAge,
		HttpOnly: true, Secure: s.secureCookies(), SameSite: http.SameSiteLaxMode,
	}
}

func (s *Server) handleOIDCLogin(w http.ResponseWriter, r *http.Request) {
	if s.oidc == nil {
		http.NotFound(w, r)
		return
	}
	invite := r.URL.Query().Get("invite")
	if len(invite) > maxInviteTokenBytes {
		invite = ""
	}
	txn := oidc.Txn{
		State: oidc.RandomToken(), Nonce: oidc.RandomToken(), Verifier: oauth2.GenerateVerifier(),
		ReturnTo: oidc.SanitizeReturnTo(r.URL.Query().Get("return_to")), InviteToken: invite,
		ExpiresAt: s.oidc.now().Add(oidcTxnTTL),
	}
	target, err := s.oidc.rp.AuthCodeURL(txn)
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "identity provider unavailable", "code": "idp_unavailable"})
		return
	}
	name := oidcTxnCookieName(txn.State)
	sealed, err := s.oidc.sealer.Seal(name, txn)
	if err != nil {
		s.logger.Error("sealing oidc login transaction", "err", err)
		writeError(w, http.StatusInternalServerError, "internal server error")
		return
	}
	http.SetCookie(w, s.oidcTxnCookie(name, sealed, int(oidcTxnTTL.Seconds())))
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, target, http.StatusFound)
}

// handleOIDCCallback finishes a sign-in. Every rejection is logged with its
// cause and answered with a bare error code; IdP-supplied text is never echoed.
func (s *Server) handleOIDCCallback(w http.ResponseWriter, r *http.Request) {
	if s.oidc == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	txn, err := s.redeemOIDCTxn(w, r)
	if err != nil {
		s.rejectOIDC(w, r, "expired", err)
		return
	}
	query := r.URL.Query()
	if providerError := query.Get("error"); providerError != "" {
		s.rejectOIDC(w, r, "idp_error", fmt.Errorf("provider returned %q: %q", providerError, query.Get("error_description")))
		return
	}
	if subtle.ConstantTimeCompare([]byte(query.Get("state")), []byte(txn.State)) != 1 {
		s.rejectOIDC(w, r, "state_mismatch", errors.New("callback state differs from the transaction state"))
		return
	}
	if query.Has("iss") && query.Get("iss") != s.oidc.rp.Issuer() {
		s.rejectOIDC(w, r, "idp_error", errors.New("RFC 9207 iss parameter names another issuer"))
		return
	}
	claims, err := s.oidc.rp.Authenticate(r.Context(), query.Get("code"), txn)
	switch {
	case errors.Is(err, oidc.ErrUnavailable):
		s.rejectOIDC(w, r, "idp_unavailable", err)
		return
	case errors.Is(err, oidc.ErrExchange):
		s.rejectOIDC(w, r, "exchange_failed", err)
		return
	case err != nil:
		s.rejectOIDC(w, r, "invalid_token", err)
		return
	}
	user, err := s.signInOIDCUser(claims, txn.InviteToken)
	switch {
	case errors.Is(err, identity.ErrNotInvited):
		s.rejectOIDC(w, r, "not_invited", err)
		return
	case errors.Is(err, identity.ErrUserDisabled):
		s.rejectOIDC(w, r, "disabled", err)
		return
	case err != nil:
		s.rejectOIDC(w, r, "server_error", err)
		return
	}
	s.revokePresentedSessions(r)
	token, err := s.sessions.Create(r.Context(), user.ID)
	if err != nil {
		s.rejectOIDC(w, r, "server_error", err)
		return
	}
	inviteError := ""
	if txn.InviteToken != "" {
		invite, err := s.identities.ClaimInvite(identity.InviteClaim{Token: txn.InviteToken, UserID: user.ID}, s.now())
		if err != nil {
			switch {
			case errors.Is(err, identity.ErrInviteNotFound):
				inviteError = "not_found"
			case errors.Is(err, identity.ErrInviteGone):
				inviteError = "expired"
			case errors.Is(err, identity.ErrInviteEmailMismatch):
				inviteError = "email_mismatch"
			default:
				inviteError = "failed"
			}
			s.logger.Warn("oidc invite redemption failed", "code", inviteError, "user", user.ID)
		} else {
			if invite.TargetKind == identity.InviteKindTeam {
				s.projectLifecycle.TeamMembersChanged(invite.TargetID)
			} else {
				s.projectLifecycle.MembersChanged(invite.TargetID)
			}
		}
	}
	s.setSessionCookie(w, token)
	s.logger.Info("oidc sign-in", "user", user.ID, "remote", clientIP(r))
	writeOIDCRedirectPage(w, txn.ReturnTo, inviteError)
}

// redeemOIDCTxn finds the transaction cookie named by the state prefix,
// clears it whatever happens next, and opens it exactly once.
func (s *Server) redeemOIDCTxn(w http.ResponseWriter, r *http.Request) (oidc.Txn, error) {
	state := r.URL.Query().Get("state")
	if len(state) < 8 {
		return oidc.Txn{}, errors.New("state missing or shorter than the cookie prefix")
	}
	name := oidcTxnCookieName(state)
	cookie, err := r.Cookie(name)
	if err != nil {
		return oidc.Txn{}, errors.New("no login transaction cookie")
	}
	http.SetCookie(w, s.oidcTxnCookie(name, "", -1))
	txn, err := s.oidc.sealer.Open(name, cookie.Value, s.oidc.now())
	if err != nil {
		return oidc.Txn{}, err
	}
	if !s.oidc.consume(txn) {
		return oidc.Txn{}, errors.New("login transaction already redeemed")
	}
	return txn, nil
}

func (s *Server) rejectOIDC(w http.ResponseWriter, r *http.Request, code string, cause error) {
	s.logger.Warn("oidc sign-in rejected", "code", code, "remote", clientIP(r), "err", cause)
	http.Redirect(w, r, "/login?error="+code, http.StatusSeeOther)
}

func (s *Server) signInOIDCUser(claims oidc.Claims, inviteToken string) (identity.User, error) {
	adminEmail := claims.EmailVerified && claims.Email != "" && slices.ContainsFunc(s.cfg.AdminEmails, func(email string) bool {
		return strings.ToLower(strings.TrimSpace(email)) == strings.ToLower(strings.TrimSpace(claims.Email))
	})
	admitByInvite := s.identities.InviteAllowsAdmission(identity.InviteAdmission{
		Email: claims.Email, EmailVerified: claims.EmailVerified, Token: inviteToken,
	}, s.now())
	return s.identities.SignIn(identity.SignIn{
		Issuer: s.oidc.rp.Issuer(), Subject: claims.Subject, Email: claims.Email, EmailVerified: claims.EmailVerified,
		DisplayName: claims.DisplayName, Admin: adminEmail,
		Admit: s.cfg.Registration == config.RegistrationOpen || adminEmail || admitByInvite, Now: s.oidc.now(),
	})
}

// revokePresentedSessions ends any session the browser already holds so a
// planted cookie cannot survive into the new sign-in (session fixation).
func (s *Server) revokePresentedSessions(r *http.Request) {
	for _, name := range []string{auth.SecureCookieName, auth.CookieName} {
		if cookie, err := r.Cookie(name); err == nil {
			s.sessions.Revoke(cookie.Value)
		}
	}
}

// writeOIDCRedirectPage navigates to returnTo from a same-origin document: a
// redirect chain that began at the IdP is cross-site, so the browser would
// withhold the new SameSite=Strict session cookie from a plain 303.
func writeOIDCRedirectPage(w http.ResponseWriter, returnTo, inviteError string) {
	if inviteError != "" {
		path, fragment, hasFragment := strings.Cut(returnTo, "#")
		separator := "?"
		if strings.Contains(path, "?") {
			separator = "&"
		}
		returnTo = path + separator + "invite_error=" + url.QueryEscape(inviteError)
		if hasFragment {
			returnTo += "#" + fragment
		}
	}
	target := html.EscapeString(returnTo)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprintf(w, `<!doctype html><meta charset="utf-8"><meta http-equiv="refresh" content="0;url=%s"><title>Signing in</title><a href="%s">Continue</a>`+"\n", target, target)
}
