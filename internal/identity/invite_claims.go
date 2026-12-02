package identity

import (
	"crypto/subtle"
	"errors"
	"time"
)

// ErrInviteNotFound marks an unknown invite ID or token.
var ErrInviteNotFound = errors.New("identity: invite not found")

// ClaimInvite accepts a pending email invitation or redeems a one-time link.
func (s *Store) ClaimInvite(claim InviteClaim, now time.Time) (Invite, error) {
	if (claim.ID == "") == (claim.Token == "") || claim.UserID == "" {
		return Invite{}, ErrInvalid
	}
	var hash [32]byte
	if claim.Token != "" {
		var valid bool
		hash, valid = inviteTokenHash(claim.Token)
		if !valid {
			return Invite{}, ErrInviteNotFound
		}
	}
	var claimed Invite
	change := Change{Kind: "grant"}
	err := s.put(&change, func(state *diskState) error {
		user, ok := state.Users[claim.UserID]
		if !ok || user.Disabled {
			return ErrForbidden
		}
		if claim.ID != "" {
			claimed, ok = state.Invites[claim.ID]
		} else {
			ok = false
			for _, invite := range state.Invites {
				if subtle.ConstantTimeCompare(hash[:], invite.TokenHash[:]) == 1 {
					claimed, ok = invite, true
					break
				}
			}
		}
		if !ok {
			return ErrInviteNotFound
		}
		if claimed.Status != InvitePending || !now.Before(claimed.ExpiresAt) {
			return ErrInviteGone
		}
		switch claimed.TargetKind {
		case InviteKindProject:
			if projectRole(*state, claimed.InvitedBy, claimed.TargetID) < RoleOwner {
				return ErrForbidden
			}
		case InviteKindTeam:
			team, exists := state.Teams[claimed.TargetID]
			if !exists {
				return ErrTeamNotFound
			}
			inviter := state.Users[claimed.InvitedBy]
			if inviter.Disabled || (!inviter.Admin && team.OwnerID != inviter.ID && team.Members[inviter.ID] != TeamManager) {
				return ErrForbidden
			}
		default:
			return ErrInvalid
		}
		if claimed.Email != "" && (!user.EmailVerified || normalizeEmail(user.Email) != claimed.Email) {
			return ErrInviteEmailMismatch
		}
		if claim.ID != "" && (claimed.Email == "" || !user.EmailVerified) {
			return ErrInviteEmailMismatch
		}
		if claimed.Role != RoleFollower && claimed.Role != RoleEditor {
			return ErrInvalid
		}
		switch claimed.TargetKind {
		case InviteKindProject:
			key := grantKey(claimed.TargetID, "user:"+user.ID)
			grant := state.Grants[key]
			if grant.Role < claimed.Role {
				grant = Grant{ProjectID: claimed.TargetID, Principal: "user:" + user.ID, Role: claimed.Role}
				state.Grants[key] = grant
			}
			change.ProjectIDs = []string{claimed.TargetID}
			change.UserIDs = []string{user.ID}
		case InviteKindTeam:
			team := state.Teams[claimed.TargetID]
			wanted := TeamMember
			if claimed.Role == RoleEditor {
				wanted = TeamManager
			}
			if wanted == TeamManager || team.Members[user.ID] == "" {
				if team.Members == nil {
					team.Members = make(map[string]TeamRole)
				}
				team.Members[user.ID] = wanted
				state.Teams[team.ID] = team
			}
			change.ProjectIDs = grantedTeamProjects(*state, team.ID)
			change.UserIDs = teamUserIDs(team)
		}
		claimed.Status = InviteAccepted
		state.Invites[claimed.ID] = claimed
		return nil
	})
	if err != nil {
		return Invite{}, err
	}
	return claimed, nil
}

// DeclineInvite closes a pending invitation addressed to the user's verified email.
func (s *Store) DeclineInvite(inviteID, userID string, now time.Time) error {
	if inviteID == "" || userID == "" {
		return ErrInvalid
	}
	change := Change{Kind: "invite"}
	return s.put(&change, func(state *diskState) error {
		user, ok := state.Users[userID]
		if !ok || user.Disabled {
			return ErrForbidden
		}
		invite, ok := state.Invites[inviteID]
		if !ok {
			return ErrInviteNotFound
		}
		if invite.Status != InvitePending || !now.Before(invite.ExpiresAt) {
			return ErrInviteGone
		}
		if invite.Email == "" || !user.EmailVerified || normalizeEmail(user.Email) != invite.Email {
			return ErrInviteEmailMismatch
		}
		invite.Status = InviteDeclined
		state.Invites[inviteID] = invite
		if invite.TargetKind == InviteKindTeam {
			team := state.Teams[invite.TargetID]
			change.ProjectIDs = grantedTeamProjects(*state, team.ID)
			change.UserIDs = teamUserIDs(team)
		} else {
			change.ProjectIDs = []string{invite.TargetID}
			change.UserIDs = []string{user.ID}
		}
		return nil
	})
}

// RevokeInvite closes a pending project or team invitation.
func (s *Store) RevokeInvite(target InviteTarget, now time.Time) error {
	if target.ActorID == "" || (target.Kind != InviteKindProject && target.Kind != InviteKindTeam) || target.ID == "" || target.InviteID == "" {
		return ErrInvalid
	}
	change := Change{Kind: "invite"}
	return s.put(&change, func(state *diskState) error {
		actor, ok := state.Users[target.ActorID]
		if !ok || actor.Disabled {
			return ErrForbidden
		}
		switch target.Kind {
		case InviteKindProject:
			if projectRole(*state, target.ActorID, target.ID) < RoleOwner {
				return ErrForbidden
			}
			change.ProjectIDs = []string{target.ID}
		case InviteKindTeam:
			team, exists := state.Teams[target.ID]
			if !exists {
				return ErrTeamNotFound
			}
			if !actor.Admin && team.OwnerID != actor.ID && team.Members[actor.ID] != TeamManager {
				return ErrForbidden
			}
			change.ProjectIDs = grantedTeamProjects(*state, team.ID)
			change.UserIDs = teamUserIDs(team)
		}
		invite, ok := state.Invites[target.InviteID]
		if !ok || invite.TargetKind != target.Kind || invite.TargetID != target.ID {
			return ErrInviteNotFound
		}
		if invite.Status != InvitePending || !now.Before(invite.ExpiresAt) {
			return ErrInviteGone
		}
		invite.Status = InviteRevoked
		state.Invites[target.InviteID] = invite
		return nil
	})
}
