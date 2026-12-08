package api

import (
	"net/http"

	"github.com/DevNewbie1826/omo-webchat/internal/identity"
)

func (s *Server) inviteRoutes() []route {
	if s.identities == nil {
		return nil
	}
	return []route{
		{method: http.MethodPost, pattern: "/api/workspaces/{wsId}/invites", policy: projectPolicy(identity.RoleOwner), handler: s.handleCreateProjectInvite},
		{method: http.MethodGet, pattern: "/api/workspaces/{wsId}/invites", policy: projectPolicy(identity.RoleOwner), handler: s.handleListProjectInvites},
		{method: http.MethodDelete, pattern: "/api/workspaces/{wsId}/invites/{id}", policy: projectPolicy(identity.RoleOwner), handler: s.handleRevokeProjectInvite},
		{method: http.MethodGet, pattern: "/api/invites", policy: authenticatedPolicy, handler: s.handleListMyInvites},
		{method: http.MethodPost, pattern: "/api/invites/{id}/accept", policy: authenticatedPolicy, handler: s.handleAcceptInvite},
		{method: http.MethodPost, pattern: "/api/invites/{id}/decline", policy: authenticatedPolicy, handler: s.handleDeclineInvite},
		{method: http.MethodPost, pattern: "/api/invites/redeem", policy: authenticatedPolicy, handler: s.handleRedeemInvite},
	}
}
