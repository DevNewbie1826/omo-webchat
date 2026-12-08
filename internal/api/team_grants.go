package api

import (
	"net/http"

	"github.com/DevNewbie1826/omo-webchat/internal/auth"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
)

type teamGrantBody struct {
	TeamID string `json:"teamId"`
	Role   string `json:"role"`
}

func (s *Server) handleAddTeamGrant(w http.ResponseWriter, r *http.Request) {
	var body teamGrantBody
	if err := decodeJSON(r, &body); err != nil {
		s.writeTeamError(w, identity.ErrInvalid)
		return
	}
	role, ok := parseProjectTeamRole(body.Role)
	if !ok {
		s.writeTeamError(w, identity.ErrInvalid)
		return
	}
	if err := s.mutateTeamGrant(r, identity.TeamGrantMutation{
		Kind: identity.AddTeamGrant, TeamID: body.TeamID, Role: role,
	}); err != nil {
		s.writeTeamError(w, err)
		return
	}
	s.projectLifecycle.MembersChanged(r.PathValue("wsId"))
	writeJSON(w, http.StatusCreated, map[string]string{"principal": "team:" + body.TeamID, "role": role.String()})
}

func (s *Server) handleSetTeamGrant(w http.ResponseWriter, r *http.Request) {
	var body teamGrantBody
	if err := decodeJSON(r, &body); err != nil {
		s.writeTeamError(w, identity.ErrInvalid)
		return
	}
	role, ok := parseProjectTeamRole(body.Role)
	if !ok {
		s.writeTeamError(w, identity.ErrInvalid)
		return
	}
	if err := s.mutateTeamGrant(r, identity.TeamGrantMutation{
		Kind: identity.SetTeamGrantRole, TeamID: r.PathValue("teamId"), Role: role,
	}); err != nil {
		s.writeTeamError(w, err)
		return
	}
	s.projectLifecycle.MembersChanged(r.PathValue("wsId"))
	writeJSON(w, http.StatusOK, map[string]string{"principal": "team:" + r.PathValue("teamId"), "role": role.String()})
}

func (s *Server) handleRemoveTeamGrant(w http.ResponseWriter, r *http.Request) {
	if err := s.mutateTeamGrant(r, identity.TeamGrantMutation{
		Kind: identity.RemoveTeamGrant, TeamID: r.PathValue("teamId"),
	}); err != nil {
		s.writeTeamError(w, err)
		return
	}
	s.projectLifecycle.MembersChanged(r.PathValue("wsId"))
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) mutateTeamGrant(r *http.Request, mutation identity.TeamGrantMutation) error {
	principal, _ := auth.PrincipalFrom(r.Context())
	mutation.ActorID = principal.UserID
	mutation.ProjectID = r.PathValue("wsId")
	return s.identities.MutateTeamGrant(mutation)
}

func parseProjectTeamRole(value string) (identity.Role, bool) {
	switch value {
	case "follower":
		return identity.RoleFollower, true
	case "editor":
		return identity.RoleEditor, true
	default:
		return identity.RoleNone, false
	}
}
