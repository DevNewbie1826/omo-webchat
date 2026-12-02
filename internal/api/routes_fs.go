package api

import (
	"net/http"
)

// Global file routes are admin-only.
func (s *Server) fsRoutes() []route {
	return []route{
		{method: http.MethodGet, pattern: "/api/fs/browse", policy: adminPolicy, handler: s.handleBrowse},
		{method: http.MethodPost, pattern: "/api/fs/mkdir", policy: adminPolicy, handler: s.handleMakeDir},
		{method: http.MethodGet, pattern: "/api/fs/list", policy: adminPolicy, handler: s.handleList},
		{method: http.MethodGet, pattern: "/api/fs/download", policy: adminPolicy, handler: s.handleDownload},
		{method: http.MethodGet, pattern: "/api/fs/read", policy: adminPolicy, handler: s.handleReadFile},
		{method: http.MethodGet, pattern: "/api/fs/search", policy: adminPolicy, handler: s.handleSearch},
		{method: http.MethodPost, pattern: "/api/fs/write", policy: adminPolicy, handler: s.handleWriteFile},
	}
}
