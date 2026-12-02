package api

import (
	"net/http"
)

func (s *Server) authRoutes() []route {
	return []route{
		{method: http.MethodPost, pattern: "/api/login", policy: publicPolicy, handler: s.handleLogin},
		{method: http.MethodGet, pattern: "/api/auth/methods", policy: publicPolicy, handler: s.handleAuthMethods},
		{method: http.MethodGet, pattern: "/api/auth/oidc/login", policy: publicPolicy, handler: s.handleOIDCLogin},
		{method: http.MethodGet, pattern: oidcCallbackPath, policy: publicPolicy, handler: s.handleOIDCCallback},
		{method: http.MethodPost, pattern: "/api/logout", policy: authenticatedPolicy, handler: s.handleLogout},
		{method: http.MethodGet, pattern: "/api/auth/check", policy: authenticatedPolicy, handler: s.handleAuthCheck},
	}
}
