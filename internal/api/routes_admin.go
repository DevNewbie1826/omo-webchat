package api

import "net/http"

func (s *Server) adminRoutes() []route {
	if s.identities == nil {
		return nil
	}
	return []route{
		{method: http.MethodGet, pattern: "/api/admin/users", policy: adminPolicy, handler: s.handleAdminListUsers},
		{method: http.MethodPatch, pattern: "/api/admin/users/{id}", policy: adminPolicy, handler: s.handleAdminPatchUser},
		{method: http.MethodDelete, pattern: "/api/admin/users/{id}", policy: adminPolicy, handler: s.handleAdminDeleteUser},
	}
}
