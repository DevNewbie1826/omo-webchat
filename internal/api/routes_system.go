package api

import (
	"net/http"
)

func (s *Server) systemRoutes() []route {
	return []route{
		{method: http.MethodGet, pattern: "/api/system/stats", policy: adminPolicy, handler: s.handleSystemStats},
		{method: http.MethodPost, pattern: "/api/system/update", policy: adminPolicy, handler: s.handleSystemUpdate},
		{method: http.MethodPost, pattern: "/api/system/engine/restart", policy: adminPolicy, handler: s.handleSystemEngineRestart},
		{method: http.MethodGet, pattern: "/api/system/engine/restart/{jobId}", policy: adminPolicy, handler: s.handleGetRestartJob},
	}
}
