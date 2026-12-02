package api

import (
	"net/http"
	"strings"

	"github.com/DevNewbie1826/omo-webchat/internal/auth"
)

type loginRequest struct {
	Password string `json:"password"`
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if s.cfg != nil && !s.cfg.PasswordLoginAllowed(r.RemoteAddr) {
		http.NotFound(w, r)
		return
	}
	ip := clientIP(r)

	var req loginRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	authenticated, banned := s.sessions.Authenticate(ip, req.Password)
	if banned {
		writeError(w, http.StatusTooManyRequests, "too many failed attempts, try again later")
		return
	}
	if !authenticated {
		writeError(w, http.StatusUnauthorized, "invalid password")
		return
	}

	token, err := s.sessions.Create(r.Context(), "local")
	if err != nil {
		s.logger.Error("creating session token", "err", err)
		writeError(w, http.StatusInternalServerError, "internal server error")
		return
	}
	s.setSessionCookie(w, token)
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// handleLogout revokes the presented session and clears its cookie. With SSO
// it also returns the provider's end-session URL for the browser to visit.
func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	s.revokePresentedSessions(r)
	for _, name := range []string{auth.SecureCookieName, auth.CookieName} {
		if _, err := r.Cookie(name); err == nil || name == s.sessionCookieName() {
			http.SetCookie(w, s.sessionCookie(name, "", -1))
		}
	}
	body := map[string]string{"status": "ok"}
	if s.oidc != nil {
		if redirect, ok := s.oidc.rp.EndSessionURL(s.cfg.PublicURL + "/login"); ok {
			body["redirect"] = redirect
		}
	}
	writeJSON(w, http.StatusOK, body)
}

// secureCookies reports whether the deployment is served over https, which
// earns cookies the Secure attribute and the session cookie its __Host- name.
func (s *Server) secureCookies() bool {
	return s.cfg != nil && strings.HasPrefix(s.cfg.PublicURL, "https://")
}

func (s *Server) sessionCookieName() string {
	if s.secureCookies() {
		return auth.SecureCookieName
	}
	return auth.CookieName
}

func (s *Server) sessionCookie(name, value string, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name: name, Value: value, Path: "/", MaxAge: maxAge, HttpOnly: true,
		Secure: s.secureCookies() || name == auth.SecureCookieName, SameSite: http.SameSiteStrictMode,
	}
}

func (s *Server) setSessionCookie(w http.ResponseWriter, token string) {
	http.SetCookie(w, s.sessionCookie(s.sessionCookieName(), token, int(auth.SessionTTL.Seconds())))
}

// handleAuthCheck only runs behind the auth middleware, so reaching it means
// the session is valid.
func (s *Server) handleAuthCheck(w http.ResponseWriter, r *http.Request) {
	principal, _ := auth.PrincipalFrom(r.Context())
	displayName := "Local admin"
	if s.identities != nil {
		if user, ok := s.identities.User(principal.UserID); ok && user.DisplayName != "" {
			displayName = user.DisplayName
		}
	}
	mode := "password"
	passwordLogin := true
	if s.cfg != nil {
		passwordLogin = s.cfg.PasswordLoginAllowed(r.RemoteAddr)
		switch {
		case s.cfg.MultiUser:
			mode = "multi-user"
		case s.cfg.OIDCIssuer != "":
			mode = "sso-dev"
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "ok", "userId": principal.UserID, "displayName": displayName,
		"admin": principal.Admin, "mode": mode, "passwordLogin": passwordLogin,
	})
}

func (s *Server) handleAuthMethods(w http.ResponseWriter, r *http.Request) {
	oidcEnabled := false
	passwordEnabled := true
	if s.cfg != nil {
		oidcEnabled = s.cfg.OIDCIssuer != ""
		passwordEnabled = s.cfg.PasswordLoginAllowed(r.RemoteAddr)
	}
	writeJSON(w, http.StatusOK, map[string]bool{
		"oidc": oidcEnabled, "password": passwordEnabled,
	})
}
