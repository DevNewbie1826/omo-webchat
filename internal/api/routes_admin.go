package api

import "net/http"

func (s *Server) adminRoutes() []route {
	var routes []route
	if s.identities != nil {
		routes = append(routes,
			route{method: http.MethodGet, pattern: "/api/admin/users", policy: adminPolicy, handler: s.handleAdminListUsers},
			route{method: http.MethodPatch, pattern: "/api/admin/users/{id}", policy: adminPolicy, handler: s.handleAdminPatchUser},
			route{method: http.MethodDelete, pattern: "/api/admin/users/{id}", policy: adminPolicy, handler: s.handleAdminDeleteUser},
		)
		if s.cfg != nil && s.cfg.MultiUser {
			routes = append(routes, route{
				method: http.MethodGet, pattern: "/api/admin/legacy-import",
				policy: adminPolicy, handler: s.handleGetLegacyImportReport,
			})
		}
	}
	if s.sharedCredentials != nil && s.identities != nil {
		routes = append(routes,
			route{method: http.MethodGet, pattern: "/api/admin/shared-credentials/{provider}", policy: adminPolicy, handler: s.handleGetSharedCredential},
			route{method: http.MethodPut, pattern: "/api/admin/shared-credentials/{provider}", policy: adminPolicy, handler: s.handlePutSharedCredential},
			route{method: http.MethodDelete, pattern: "/api/admin/shared-credentials/{provider}", policy: adminPolicy, handler: s.handleDeleteSharedCredential},
		)
	}
	return routes
}
