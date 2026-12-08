package api

import (
	"net/http"

	"github.com/DevNewbie1826/omo-webchat/internal/identity"
)

// The --root picker pair (browse, mkdir) serves every signed-in user; every
// other global file route is admin-only.
func (s *Server) fsRoutes() []route {
	return []route{
		{method: http.MethodGet, pattern: "/api/fs/browse", policy: pickerPolicy(), handler: s.handleBrowse},
		{method: http.MethodPost, pattern: "/api/fs/mkdir", policy: pickerPolicy(), handler: s.handleMakeDir},
		{method: http.MethodGet, pattern: "/api/fs/list", policy: adminPolicy, handler: s.handleList},
		{method: http.MethodGet, pattern: "/api/fs/download", policy: adminPolicy, handler: s.handleDownload},
		{method: http.MethodGet, pattern: "/api/fs/read", policy: adminPolicy, handler: s.handleReadFile},
		{method: http.MethodGet, pattern: "/api/fs/search", policy: adminPolicy, handler: s.handleSearch},
		{method: http.MethodPost, pattern: "/api/fs/write", policy: adminPolicy, handler: s.handleWriteFile},
		{method: http.MethodGet, pattern: "/api/workspaces/{wsId}/fs/browse", policy: projectFilesReadPolicy(), handler: s.handleProjectBrowse},
		{method: http.MethodGet, pattern: "/api/workspaces/{wsId}/fs/list", policy: projectFilesReadPolicy(), handler: s.handleProjectList},
		{method: http.MethodGet, pattern: "/api/workspaces/{wsId}/fs/download", policy: projectFilesReadPolicy(), handler: s.handleProjectDownload},
		{method: http.MethodGet, pattern: "/api/workspaces/{wsId}/fs/read", policy: projectFilesReadPolicy(), handler: s.handleProjectReadFile},
		{method: http.MethodGet, pattern: "/api/workspaces/{wsId}/fs/search", policy: projectFilesReadPolicy(), handler: s.handleProjectSearch},
		{method: http.MethodPost, pattern: "/api/workspaces/{wsId}/fs/write", policy: projectPolicy(identity.RoleEditor), handler: s.handleProjectWriteFile},
		{method: http.MethodPost, pattern: "/api/workspaces/{wsId}/fs/mkdir", policy: projectPolicy(identity.RoleEditor), handler: s.handleProjectMakeDir},
	}
}
