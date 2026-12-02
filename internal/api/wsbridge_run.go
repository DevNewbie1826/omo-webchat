package api

import (
	"net/http"

	"github.com/DevNewbie1826/omo-webchat/internal/auth"
	"github.com/DevNewbie1826/omo-webchat/internal/config"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/wsbridge"
)

func newRunWebSocketBridge(apiServer func() *Server, identities *identity.Store, cfg wsbridge.Config) *wsbridge.Handler {
	cfg.Principal = func(r *http.Request) (auth.Principal, bool) { return auth.PrincipalFrom(r.Context()) }
	cfg.Authorize = func(userID, wsID string) identity.Role { return apiServer().wsRole(userID, wsID) }
	if identities != nil {
		cfg.PromptAuthor = func(userID, projectID string) (identity.User, int, bool) {
			return apiServer().authorizer.PromptAuthor(userID, projectID)
		}
		cfg.Identity = identities
		cfg.UserActive = func(userID string) bool {
			_, ok := apiServer().resolvePrincipal(userID)
			return ok
		}
	}
	return wsbridge.New(cfg)
}

// closeRevokedSockets closes a revoked session token's sockets with 4401 in
// sso-dev and multi-user modes. Password-only logout keeps today's behavior:
// sockets opened before the logout stay connected.
func closeRevokedSockets(cfg *config.Config, sessions *auth.SessionStore, bridge *wsbridge.Handler) {
	if cfg.OIDCIssuer == "" && !cfg.MultiUser {
		return
	}
	sessions.OnRevoke(func(tokens []string, _ string) { bridge.CloseTokens(tokens) })
}
