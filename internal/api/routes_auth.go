package api

import (
	"net/http"
)

func (s *Server) authRoutes() []route {
	return []route{
		{method: http.MethodPost, pattern: "/api/login", policy: publicPolicy, handler: s.handleLogin},
		{method: http.MethodPost, pattern: "/api/logout", policy: authenticatedPolicy, handler: s.handleLogout},
		{method: http.MethodGet, pattern: "/api/auth/check", policy: authenticatedPolicy, handler: s.handleAuthCheck},
	}
}
