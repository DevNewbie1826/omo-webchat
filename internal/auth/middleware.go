package auth

import (
	"context"
	"encoding/json"
	"net/http"
)

// Principal is the authenticated user behind one request.
type Principal struct {
	UserID string
	Admin  bool
	Token  string
}

type principalKey struct{}

// WithPrincipal stores p in ctx for downstream handlers.
func WithPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, principalKey{}, p)
}

// PrincipalFrom returns the principal stored in ctx by Middleware.
func PrincipalFrom(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(principalKey{}).(Principal)
	return p, ok
}

// Middleware wraps an http.Handler and rejects requests without a valid session
// cookie with 401 JSON; valid tokens get their sliding TTL extended. Every
// request re-resolves the token's user through resolve so identity and role
// changes take effect immediately: an unknown or disabled user revokes the
// token. A nil resolve rejects every request. The resolved principal, including
// the token, is attached with WithPrincipal.
func (s *SessionStore) Middleware(resolve func(userID string) (Principal, bool), next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := TokenFromRequest(r)
		userID, ok := s.Validate(token)
		if !ok {
			writeUnauthorized(w)
			return
		}
		var principal Principal
		if resolve != nil {
			principal, ok = resolve(userID)
		}
		if !ok || principal.UserID != userID {
			s.Revoke(token)
			writeUnauthorized(w)
			return
		}
		principal.Token = token
		next.ServeHTTP(w, r.WithContext(WithPrincipal(r.Context(), principal)))
	})
}

// TokenFromRequest returns the session token from the __Host- cookie, falling
// back to the plain cookie, or "" when neither is present.
func TokenFromRequest(r *http.Request) string {
	for _, name := range []string{SecureCookieName, CookieName} {
		if cookie, err := r.Cookie(name); err == nil && cookie.Value != "" {
			return cookie.Value
		}
	}
	return ""
}

func writeUnauthorized(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusUnauthorized)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": "authentication required"})
}
