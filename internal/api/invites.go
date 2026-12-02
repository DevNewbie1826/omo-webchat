package api

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/auth"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
)

type createInviteBody struct {
	Email         string `json:"email"`
	Role          string `json:"role"`
	Link          *bool  `json:"link"`
	ExpiresInDays *int   `json:"expiresInDays"`
}

type redeemInviteBody struct {
	Token string `json:"token"`
}

type inviteResponse struct {
	ID         string    `json:"id"`
	TargetKind string    `json:"targetKind"`
	TargetID   string    `json:"targetId"`
	Role       string    `json:"role"`
	Email      string    `json:"email,omitempty"`
	InvitedBy  string    `json:"invitedBy"`
	CreatedAt  time.Time `json:"createdAt"`
	ExpiresAt  time.Time `json:"expiresAt"`
	Link       string    `json:"link,omitempty"`
}

func viewInvite(invite identity.Invite) inviteResponse {
	role := invite.Role.String()
	if invite.TargetKind == identity.InviteKindTeam {
		role = teamInviteRole(invite)
	}
	return inviteResponse{
		ID: invite.ID, TargetKind: string(invite.TargetKind), TargetID: invite.TargetID,
		Role: role, Email: invite.Email, InvitedBy: invite.InvitedBy,
		CreatedAt: invite.CreatedAt, ExpiresAt: invite.ExpiresAt,
	}
}

func teamInviteRole(invite identity.Invite) string {
	switch invite.Role {
	case identity.RoleFollower:
		return string(identity.TeamMember)
	case identity.RoleEditor:
		return string(identity.TeamManager)
	default:
		return ""
	}
}

func (s *Server) handleCreateProjectInvite(w http.ResponseWriter, r *http.Request) {
	var body createInviteBody
	if err := decodeJSON(r, &body); err != nil || body.Link == nil {
		s.writeInviteError(w, identity.ErrInvalid)
		return
	}
	role, ok := parseMemberRole(body.Role)
	if !ok || (role != identity.RoleFollower && role != identity.RoleEditor) ||
		(body.ExpiresInDays != nil && (*body.ExpiresInDays < 1 || *body.ExpiresInDays > identity.MaxInviteDays)) {
		s.writeInviteError(w, identity.ErrInvalid)
		return
	}
	principal, _ := auth.PrincipalFrom(r.Context())
	days := 0
	if body.ExpiresInDays != nil {
		days = *body.ExpiresInDays
	}
	invite, token, err := s.identities.CreateInvite(identity.InviteRequest{
		TargetKind: "project", TargetID: r.PathValue("wsId"), InvitedBy: principal.UserID,
		Role: role, Email: body.Email, Link: *body.Link, ExpiresInDays: days,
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

func (s *Server) handleListProjectInvites(w http.ResponseWriter, r *http.Request) {
	invites := s.identities.InvitesForTarget("project", r.PathValue("wsId"), s.now())
	writeJSON(w, http.StatusOK, inviteViews(invites))
}

func (s *Server) handleListMyInvites(w http.ResponseWriter, r *http.Request) {
	principal, _ := auth.PrincipalFrom(r.Context())
	user, ok := s.identities.User(principal.UserID)
	if !ok || user.Disabled {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	invites := s.identities.InvitesForEmail(user.Email, user.EmailVerified, s.now())
	writeJSON(w, http.StatusOK, inviteViews(invites))
}

func inviteViews(invites []identity.Invite) []inviteResponse {
	views := make([]inviteResponse, len(invites))
	for index, invite := range invites {
		views[index] = viewInvite(invite)
	}
	return views
}

func (s *Server) handleRevokeProjectInvite(w http.ResponseWriter, r *http.Request) {
	principal, _ := auth.PrincipalFrom(r.Context())
	err := s.identities.RevokeInvite(identity.InviteTarget{
		ActorID: principal.UserID, Kind: "project", ID: r.PathValue("wsId"), InviteID: r.PathValue("id"),
	}, s.now())
	if err != nil {
		s.writeInviteError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleAcceptInvite(w http.ResponseWriter, r *http.Request) {
	principal, _ := auth.PrincipalFrom(r.Context())
	invite, err := s.identities.ClaimInvite(identity.InviteClaim{ID: r.PathValue("id"), UserID: principal.UserID}, s.now())
	if err != nil {
		s.writeInviteError(w, err)
		return
	}
	if invite.TargetKind == identity.InviteKindTeam {
		s.projectLifecycle.TeamMembersChanged(invite.TargetID)
		writeJSON(w, http.StatusOK, map[string]string{"teamId": invite.TargetID, "role": teamInviteRole(invite)})
		return
	}
	s.projectLifecycle.MembersChanged(invite.TargetID)
	writeJSON(w, http.StatusOK, map[string]string{
		"projectId": invite.TargetID, "role": s.projectRole(principal, invite.TargetID).String(),
	})
}

func (s *Server) handleDeclineInvite(w http.ResponseWriter, r *http.Request) {
	principal, _ := auth.PrincipalFrom(r.Context())
	if err := s.identities.DeclineInvite(r.PathValue("id"), principal.UserID, s.now()); err != nil {
		s.writeInviteError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleRedeemInvite(w http.ResponseWriter, r *http.Request) {
	var body redeemInviteBody
	if err := decodeJSON(r, &body); err != nil {
		s.writeInviteError(w, identity.ErrInvalid)
		return
	}
	principal, _ := auth.PrincipalFrom(r.Context())
	invite, err := s.identities.ClaimInvite(identity.InviteClaim{Token: body.Token, UserID: principal.UserID}, s.now())
	if err != nil {
		s.writeInviteError(w, err)
		return
	}
	if invite.TargetKind == identity.InviteKindTeam {
		s.projectLifecycle.TeamMembersChanged(invite.TargetID)
		writeJSON(w, http.StatusOK, map[string]string{"teamId": invite.TargetID, "role": teamInviteRole(invite)})
		return
	}
	s.projectLifecycle.MembersChanged(invite.TargetID)
	writeJSON(w, http.StatusOK, map[string]string{
		"projectId": invite.TargetID, "role": s.projectRole(principal, invite.TargetID).String(),
	})
}

func (s *Server) writeInviteError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, identity.ErrForbidden):
		writeForbidden(w)
	case errors.Is(err, identity.ErrInviteEmailMismatch):
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "invite does not match a verified email", "code": "email_mismatch"})
	case errors.Is(err, identity.ErrInviteGone):
		writeJSON(w, http.StatusGone, map[string]string{"error": "invite expired or no longer active", "code": "invite_gone"})
	case errors.Is(err, identity.ErrInviteNotFound):
		writeError(w, http.StatusNotFound, "not found")
	case errors.Is(err, identity.ErrTeamNotFound):
		writeError(w, http.StatusNotFound, "not found")
	case errors.Is(err, identity.ErrInviteLimit):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "pending invite limit reached", "code": "invite_limit"})
	case errors.Is(err, identity.ErrInvalid):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid invite request", "code": "malformed_input"})
	default:
		s.logger.Error("invite operation failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal server error"})
	}
}
