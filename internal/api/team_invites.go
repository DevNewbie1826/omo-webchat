package api

import (
	"net/http"
	"strings"

	"github.com/DevNewbie1826/omo-webchat/internal/auth"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
)

func (s *Server) handleCreateTeamInvite(w http.ResponseWriter, r *http.Request) {
	var body createInviteBody
	if err := decodeJSON(r, &body); err != nil || body.Link == nil ||
		(body.ExpiresInDays != nil && (*body.ExpiresInDays < 1 || *body.ExpiresInDays > identity.MaxInviteDays)) {
		s.writeInviteError(w, identity.ErrInvalid)
		return
	}
	role, ok := parseTeamRole(body.Role)
	if !ok {
		s.writeInviteError(w, identity.ErrInvalid)
		return
	}
	inviteRole := identity.RoleFollower
	if role == identity.TeamManager {
		inviteRole = identity.RoleEditor
	}
	principal, _ := auth.PrincipalFrom(r.Context())
	days := 0
	if body.ExpiresInDays != nil {
		days = *body.ExpiresInDays
	}
	invite, token, err := s.identities.CreateInvite(identity.InviteRequest{
		TargetKind: identity.InviteKindTeam, TargetID: r.PathValue("teamId"), InvitedBy: principal.UserID,
		Role: inviteRole, Email: body.Email, Link: *body.Link, ExpiresInDays: days,
	}, s.now())
	if err != nil {
		s.writeInviteError(w, err)
		return
	}
	response := viewInvite(invite)
	if token != "" {
		response.Link = strings.TrimRight(s.cfg.PublicURL, "/") + "/invite/" + token
	}
	writeJSON(w, http.StatusCreated, response)
}

func (s *Server) handleListTeamInvites(w http.ResponseWriter, r *http.Request) {
	principal, _ := auth.PrincipalFrom(r.Context())
	invites, err := s.identities.TeamInvitesFor(r.PathValue("teamId"), principal.UserID, s.now())
	if err != nil {
		s.writeInviteError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, inviteViews(invites))
}

func (s *Server) handleRevokeTeamInvite(w http.ResponseWriter, r *http.Request) {
	principal, _ := auth.PrincipalFrom(r.Context())
	err := s.identities.RevokeInvite(identity.InviteTarget{
		ActorID: principal.UserID, Kind: identity.InviteKindTeam, ID: r.PathValue("teamId"), InviteID: r.PathValue("id"),
	}, s.now())
	if err != nil {
		s.writeInviteError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
