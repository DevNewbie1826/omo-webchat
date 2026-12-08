package api

import (
	"net/http"

	"github.com/DevNewbie1826/omo-webchat/internal/identity"
)

func (s *Server) teamRoutes() []route {
	if s.identities == nil {
		return nil
	}
	return []route{
		{method: http.MethodGet, pattern: "/api/teams", policy: authenticatedPolicy, handler: s.handleListTeams},
		{method: http.MethodPost, pattern: "/api/teams", policy: authenticatedPolicy, handler: s.handleCreateTeam},
		{method: http.MethodPatch, pattern: "/api/teams/{teamId}", policy: authenticatedPolicy, handler: s.handleRenameTeam},
		{method: http.MethodDelete, pattern: "/api/teams/{teamId}", policy: authenticatedPolicy, handler: s.handleDeleteTeam},
		{method: http.MethodGet, pattern: "/api/teams/{teamId}/members", policy: authenticatedPolicy, handler: s.handleListTeamMembers},
		{method: http.MethodPost, pattern: "/api/teams/{teamId}/members/{userId}", policy: authenticatedPolicy, handler: s.handleAddTeamMember},
		{method: http.MethodPatch, pattern: "/api/teams/{teamId}/members/{userId}", policy: authenticatedPolicy, handler: s.handleSetTeamMemberRole},
		{method: http.MethodDelete, pattern: "/api/teams/{teamId}/members/me", policy: authenticatedPolicy, handler: s.handleLeaveTeam},
		{method: http.MethodDelete, pattern: "/api/teams/{teamId}/members/{userId}", policy: authenticatedPolicy, handler: s.handleRemoveTeamMember},
		{method: http.MethodPost, pattern: "/api/teams/{teamId}/invites", policy: authenticatedPolicy, handler: s.handleCreateTeamInvite},
		{method: http.MethodGet, pattern: "/api/teams/{teamId}/invites", policy: authenticatedPolicy, handler: s.handleListTeamInvites},
		{method: http.MethodDelete, pattern: "/api/teams/{teamId}/invites/{id}", policy: authenticatedPolicy, handler: s.handleRevokeTeamInvite},
		{method: http.MethodPost, pattern: "/api/workspaces/{wsId}/teams", policy: projectPolicy(identity.RoleOwner), handler: s.handleAddTeamGrant},
		{method: http.MethodPatch, pattern: "/api/workspaces/{wsId}/teams/{teamId}", policy: projectPolicy(identity.RoleOwner), handler: s.handleSetTeamGrant},
		{method: http.MethodDelete, pattern: "/api/workspaces/{wsId}/teams/{teamId}", policy: projectPolicy(identity.RoleOwner), handler: s.handleRemoveTeamGrant},
	}
}
