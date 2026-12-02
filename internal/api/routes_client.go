package api

import (
	"net/http"
)

func (s *Server) clientRoutes() []route {
	return []route{
		{method: http.MethodGet, pattern: "/api/providers", policy: authenticatedPolicy, handler: s.handleListProviders},
		{method: http.MethodGet, pattern: "/api/sessions/live", policy: authenticatedPolicy, handler: s.handleListLiveSessions},
		{method: http.MethodGet, pattern: "/api/v2/ws", policy: authenticatedPolicy, handler: func(w http.ResponseWriter, r *http.Request) { s.bridge.ServeHTTP(w, r) }},
		{method: http.MethodGet, pattern: "/api/layout", policy: authenticatedPolicy, handler: s.handleGetLayout},
		{method: http.MethodPut, pattern: "/api/layout", policy: authenticatedPolicy, handler: s.handleSetLayout},
	}
}
