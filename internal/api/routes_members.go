package api

import (
	"errors"
	"net/http"

	"github.com/DevNewbie1826/omo-webchat/internal/auth"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
)

type memberBody struct {
	UserID string `json:"userId"`
	Email  string `json:"email"`
	Role   string `json:"role"`
	KeepAs string `json:"keepAs"`
}

func (s *Server) memberRoutes() []route {
	return []route{
		{method: http.MethodGet, pattern: "/api/workspaces/{wsId}/members", policy: projectPolicy(identity.RoleFollower), handler: s.handleListProjectMembers},
		{method: http.MethodPost, pattern: "/api/workspaces/{wsId}/members", policy: projectPolicy(identity.RoleOwner), handler: s.handleAddProjectMember},
		{method: http.MethodPatch, pattern: "/api/workspaces/{wsId}/members/{principal}", policy: projectPolicy(identity.RoleOwner), handler: s.handleSetProjectMemberRole},
		{method: http.MethodDelete, pattern: "/api/workspaces/{wsId}/members/me", policy: authenticatedPolicy, handler: s.handleLeaveProject},
		{method: http.MethodDelete, pattern: "/api/workspaces/{wsId}/members/{principal}", policy: projectPolicy(identity.RoleOwner), handler: s.handleRemoveProjectMember},
		{method: http.MethodPost, pattern: "/api/workspaces/{wsId}/owner", policy: projectPolicy(identity.RoleOwner), handler: s.handleTransferProjectOwner},
		{method: http.MethodPatch, pattern: "/api/workspaces/{wsId}/settings", policy: projectPolicy(identity.RoleOwner), handler: s.handleProjectSettings},
	}
}

func (s *Server) handleListProjectMembers(w http.ResponseWriter, r *http.Request) {
	if s.identities == nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	writeJSON(w, http.StatusOK, s.identities.ProjectMembers(r.PathValue("wsId")))
}

func (s *Server) handleAddProjectMember(w http.ResponseWriter, r *http.Request) {
	var body memberBody
	if err := decodeJSON(r, &body); err != nil || (body.UserID == "") == (body.Email == "") {
		s.writeMemberError(w, identity.ErrInvalid)
		return
	}
	role, ok := parseMemberRole(body.Role)
	if !ok || role == identity.RoleNone || role == identity.RoleOwner {
		s.writeMemberError(w, identity.ErrInvalid)
		return
	}
	principal := ""
	if body.UserID != "" {
		principal = "user:" + body.UserID
	}
	member, err := s.mutateProjectMember(r, identity.ProjectMutation{
		Kind: identity.AddProjectMember, Principal: principal, Email: body.Email, Role: role,
	})
	if err != nil {
		s.writeMemberError(w, err)
		return
	}
	s.projectLifecycle.MembersChanged(r.PathValue("wsId"))
	writeJSON(w, http.StatusCreated, map[string]string{"principal": member, "role": role.String()})
}

func (s *Server) handleSetProjectMemberRole(w http.ResponseWriter, r *http.Request) {
	var body memberBody
	if err := decodeJSON(r, &body); err != nil {
		s.writeMemberError(w, identity.ErrInvalid)
		return
	}
	role, ok := parseMemberRole(body.Role)
	if !ok {
		s.writeMemberError(w, identity.ErrInvalid)
		return
	}
	principal := r.PathValue("principal")
	member, err := s.mutateProjectMember(r, identity.ProjectMutation{
		Kind: identity.SetProjectMemberRole, Principal: principal, Role: role,
	})
	if err != nil {
		s.writeMemberError(w, err)
		return
	}
	s.projectLifecycle.MembersChanged(r.PathValue("wsId"))
	writeJSON(w, http.StatusOK, map[string]string{"principal": member, "role": role.String()})
}

func (s *Server) handleRemoveProjectMember(w http.ResponseWriter, r *http.Request) {
	_, err := s.mutateProjectMember(r, identity.ProjectMutation{
		Kind: identity.RemoveProjectMember, Principal: r.PathValue("principal"),
	})
	if err != nil {
		s.writeMemberError(w, err)
		return
	}
	s.projectLifecycle.MembersChanged(r.PathValue("wsId"))
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleLeaveProject(w http.ResponseWriter, r *http.Request) {
	_, err := s.mutateProjectMember(r, identity.ProjectMutation{Kind: identity.LeaveProject})
	if err != nil {
		s.writeMemberError(w, err)
		return
	}
	s.projectLifecycle.MembersChanged(r.PathValue("wsId"))
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleTransferProjectOwner(w http.ResponseWriter, r *http.Request) {
	var body memberBody
	if err := decodeJSON(r, &body); err != nil || body.UserID == "" {
		s.writeMemberError(w, identity.ErrInvalid)
		return
	}
	keepAs, ok := parseMemberRole(body.KeepAs)
	if !ok || keepAs == identity.RoleOwner {
		s.writeMemberError(w, identity.ErrInvalid)
		return
	}
	member, err := s.mutateProjectMember(r, identity.ProjectMutation{
		Kind: identity.TransferProjectOwner, Principal: "user:" + body.UserID, KeepAs: keepAs,
	})
	if err != nil {
		s.writeMemberError(w, err)
		return
	}
	s.projectLifecycle.MembersChanged(r.PathValue("wsId"))
	writeJSON(w, http.StatusOK, map[string]string{"owner": member})
}

func (s *Server) handleProjectSettings(w http.ResponseWriter, r *http.Request) {
	var body struct {
		FollowersCanReadFiles *bool `json:"followersCanReadFiles"`
	}
	if err := decodeJSON(r, &body); err != nil || body.FollowersCanReadFiles == nil {
		s.writeMemberError(w, identity.ErrInvalid)
		return
	}
	_, err := s.mutateProjectMember(r, identity.ProjectMutation{
		Kind: identity.SetProjectSettings, FollowersCanReadFiles: *body.FollowersCanReadFiles,
	})
	if err != nil {
		s.writeMemberError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"followersCanReadFiles": *body.FollowersCanReadFiles})
}

func (s *Server) mutateProjectMember(r *http.Request, mutation identity.ProjectMutation) (string, error) {
	if s.identities == nil {
		return "", identity.ErrNotFound
	}
	principal, _ := auth.PrincipalFrom(r.Context())
	mutation.ActorID = principal.UserID
	mutation.ProjectID = r.PathValue("wsId")
	member, err := s.identities.MutateProject(mutation)
	return member, err
}

func parseMemberRole(value string) (identity.Role, bool) {
	switch value {
	case "none":
		return identity.RoleNone, true
	case "follower":
		return identity.RoleFollower, true
	case "editor":
		return identity.RoleEditor, true
	case "owner":
		return identity.RoleOwner, true
	default:
		return identity.RoleNone, false
	}
}

func (s *Server) writeMemberError(w http.ResponseWriter, err error) {
	var teamAccess *identity.AccessViaTeamError
	switch {
	case errors.Is(err, identity.ErrForbidden):
		writeForbidden(w)
	case errors.Is(err, identity.ErrLastOwner):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "last owner", "code": "last_owner"})
	case errors.As(err, &teamAccess):
		writeJSON(w, http.StatusConflict, map[string]any{"error": "access via team", "code": "access_via_team", "teams": teamAccess.Teams})
	case errors.Is(err, identity.ErrNotFound):
		writeError(w, http.StatusNotFound, "not found")
	case errors.Is(err, identity.ErrAlreadyMember):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "already a direct member", "code": "already_member"})
	case errors.Is(err, identity.ErrInvalid):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid member request", "code": "malformed_input"})
	default:
		s.logger.Error("project member operation failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal server error"})
	}
}
