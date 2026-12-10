package api

import (
	"errors"
	"io"
	"net/http"

	"github.com/DevNewbie1826/omo-webchat/internal/auth"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
)

type teamNameBody struct {
	Name string `json:"name"`
}

type teamMemberBody struct {
	Role       string `json:"role"`
	TransferTo string `json:"transferTo"`
}

func (s *Server) handleListTeams(w http.ResponseWriter, r *http.Request) {
	principal, _ := auth.PrincipalFrom(r.Context())
	writeJSON(w, http.StatusOK, s.identities.TeamsFor(principal.UserID))
}

func (s *Server) handleCreateTeam(w http.ResponseWriter, r *http.Request) {
	var body teamNameBody
	if err := decodeJSON(r, &body); err != nil {
		s.writeTeamError(w, identity.ErrInvalid)
		return
	}
	principal, _ := auth.PrincipalFrom(r.Context())
	team, err := s.identities.CreateTeam(principal.UserID, body.Name)
	if err != nil {
		s.writeTeamError(w, err)
		return
	}
	s.projectLifecycle.TeamMembersChanged(team.ID)
	if err := s.recomposeAllUserSettings(r.Context()); err != nil {
		s.writeResourceError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, team)
}

func (s *Server) handleRenameTeam(w http.ResponseWriter, r *http.Request) {
	var body teamNameBody
	if err := decodeJSON(r, &body); err != nil {
		s.writeTeamError(w, identity.ErrInvalid)
		return
	}
	principal, _ := auth.PrincipalFrom(r.Context())
	name, err := s.identities.RenameTeam(principal.UserID, r.PathValue("teamId"), body.Name)
	if err != nil {
		s.writeTeamError(w, err)
		return
	}
	s.projectLifecycle.TeamMembersChanged(r.PathValue("teamId"))
	if err := s.recomposeAllUserSettings(r.Context()); err != nil {
		s.writeResourceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"id": r.PathValue("teamId"), "name": name})
}

func (s *Server) handleDeleteTeam(w http.ResponseWriter, r *http.Request) {
	principal, _ := auth.PrincipalFrom(r.Context())
	teamID := r.PathValue("teamId")
	if err := s.identities.DeleteTeam(principal.UserID, teamID); err != nil {
		s.writeTeamError(w, err)
		return
	}
	s.projectLifecycle.TeamMembersChanged(teamID)
	if err := s.recomposeAllUserSettings(r.Context()); err != nil {
		s.writeResourceError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleListTeamMembers(w http.ResponseWriter, r *http.Request) {
	principal, _ := auth.PrincipalFrom(r.Context())
	members, err := s.identities.TeamMembers(r.PathValue("teamId"), principal.UserID)
	if err != nil {
		s.writeTeamError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, members)
}

func (s *Server) handleAddTeamMember(w http.ResponseWriter, r *http.Request) {
	var body teamMemberBody
	if err := decodeJSON(r, &body); err != nil {
		s.writeTeamError(w, identity.ErrInvalid)
		return
	}
	role, ok := parseTeamRole(body.Role)
	if !ok {
		s.writeTeamError(w, identity.ErrInvalid)
		return
	}
	if err := s.mutateTeam(r, identity.TeamMutation{
		Kind: identity.AddTeamMember, UserID: r.PathValue("userId"), Role: role,
	}); err != nil {
		s.writeTeamError(w, err)
		return
	}
	s.projectLifecycle.TeamMembersChanged(r.PathValue("teamId"))
	if err := s.recomposeAllUserSettings(r.Context()); err != nil {
		s.writeResourceError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"userId": r.PathValue("userId"), "role": string(role)})
}

func (s *Server) handleSetTeamMemberRole(w http.ResponseWriter, r *http.Request) {
	var body teamMemberBody
	if err := decodeJSON(r, &body); err != nil {
		s.writeTeamError(w, identity.ErrInvalid)
		return
	}
	role, ok := parseTeamRole(body.Role)
	if !ok {
		s.writeTeamError(w, identity.ErrInvalid)
		return
	}
	if err := s.mutateTeam(r, identity.TeamMutation{
		Kind: identity.SetTeamMemberRole, UserID: r.PathValue("userId"), Role: role,
	}); err != nil {
		s.writeTeamError(w, err)
		return
	}
	s.projectLifecycle.TeamMembersChanged(r.PathValue("teamId"))
	if err := s.recomposeAllUserSettings(r.Context()); err != nil {
		s.writeResourceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"userId": r.PathValue("userId"), "role": string(role)})
}

func (s *Server) handleRemoveTeamMember(w http.ResponseWriter, r *http.Request) {
	if err := s.mutateTeam(r, identity.TeamMutation{
		Kind: identity.RemoveTeamMember, UserID: r.PathValue("userId"),
	}); err != nil {
		s.writeTeamError(w, err)
		return
	}
	s.projectLifecycle.TeamMembersChanged(r.PathValue("teamId"))
	if err := s.recomposeAllUserSettings(r.Context()); err != nil {
		s.writeResourceError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleLeaveTeam(w http.ResponseWriter, r *http.Request) {
	var body teamMemberBody
	if err := decodeJSON(r, &body); err != nil && !errors.Is(err, io.EOF) {
		s.writeTeamError(w, identity.ErrInvalid)
		return
	}
	if err := s.mutateTeam(r, identity.TeamMutation{
		Kind: identity.LeaveTeam, TransferTo: body.TransferTo,
	}); err != nil {
		s.writeTeamError(w, err)
		return
	}
	s.projectLifecycle.TeamMembersChanged(r.PathValue("teamId"))
	if err := s.recomposeAllUserSettings(r.Context()); err != nil {
		s.writeResourceError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) mutateTeam(r *http.Request, mutation identity.TeamMutation) error {
	principal, _ := auth.PrincipalFrom(r.Context())
	mutation.ActorID = principal.UserID
	mutation.TeamID = r.PathValue("teamId")
	return s.identities.MutateTeam(mutation)
}

func parseTeamRole(value string) (identity.TeamRole, bool) {
	switch value {
	case string(identity.TeamMember):
		return identity.TeamMember, true
	case string(identity.TeamManager):
		return identity.TeamManager, true
	default:
		return "", false
	}
}

func (s *Server) writeTeamError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, identity.ErrForbidden):
		writeForbidden(w)
	case errors.Is(err, identity.ErrTeamNotFound), errors.Is(err, identity.ErrNotFound):
		writeError(w, http.StatusNotFound, "not found")
	case errors.Is(err, identity.ErrLastOwner), errors.Is(err, identity.ErrTeamLastOwner):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "last owner", "code": "last_owner"})
	case errors.Is(err, identity.ErrTeamAlreadySet):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "already a team member", "code": "already_member"})
	case errors.Is(err, identity.ErrTeamGrantExists):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "team already has project access", "code": "already_granted"})
	case errors.Is(err, identity.ErrInvalid):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid team request", "code": "malformed_input"})
	default:
		s.logger.Error("team operation failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal server error"})
	}
}
