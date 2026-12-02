package identity

import (
	"crypto/subtle"
	"errors"
	"fmt"
	"net/mail"
	"sort"
	"strings"
	"time"
)

var (
	// ErrInviteGone marks an expired, revoked, or already claimed invitation.
	ErrInviteGone = errors.New("identity: invite expired, revoked, or already used")
	// ErrInviteEmailMismatch marks an invitation that does not match the user's verified email.
	ErrInviteEmailMismatch = errors.New("identity: invite does not match a verified email")
	// ErrInviteLimit marks a target that already has the maximum pending invitations.
	ErrInviteLimit = errors.New("identity: pending invite limit reached")
)

const (
	defaultInviteDays = 7
	maxPendingInvites = 100
)

// MaxInviteDays is the longest invitation lifetime accepted by the store.
const MaxInviteDays = 30

// InviteRequest describes an invitation creation request.
type InviteRequest struct {
	TargetKind    InviteTargetKind
	TargetID      string
	InvitedBy     string
	Role          Role
	Email         string
	Link          bool
	ExpiresInDays int
}

// InviteAdmission describes the verified profile and optional token used for registration.
type InviteAdmission struct {
	Email         string
	EmailVerified bool
	Token         string
}

// InviteTarget identifies the actor and resource invitation to revoke.
type InviteTarget struct {
	ActorID  string
	Kind     InviteTargetKind
	ID       string
	InviteID string
}

// InviteClaim selects one invitation by ID or token for the specified user.
type InviteClaim struct {
	ID     string
	Token  string
	UserID string
}

// CreateInvite stores an invitation and returns its plaintext link token once.
func (s *Store) CreateInvite(request InviteRequest, now time.Time) (Invite, string, error) {
	request.Email = normalizeEmail(request.Email)
	address, emailErr := mail.ParseAddress(request.Email)
	if (request.TargetKind != InviteKindProject && request.TargetKind != InviteKindTeam) ||
		request.TargetID == "" || request.InvitedBy == "" ||
		(request.Role != RoleFollower && request.Role != RoleEditor) ||
		(request.Email == "" && !request.Link) ||
		(request.Email != "" && (emailErr != nil || address.Address != request.Email)) ||
		request.ExpiresInDays < 0 || request.ExpiresInDays > MaxInviteDays {
		return Invite{}, "", ErrInvalid
	}
	days := request.ExpiresInDays
	if days == 0 {
		days = defaultInviteDays
	}
	id, err := NewInviteID()
	if err != nil {
		return Invite{}, "", fmt.Errorf("create invite ID: %w", err)
	}
	token := ""
	var hash [32]byte
	if request.Link {
		token, hash, err = newInviteToken()
		if err != nil {
			return Invite{}, "", fmt.Errorf("create invite token: %w", err)
		}
	}
	invite := Invite{
		ID: id, TargetKind: request.TargetKind, TargetID: request.TargetID, Role: request.Role,
		Email: request.Email, TokenHash: hash, InvitedBy: request.InvitedBy, CreatedAt: now,
		ExpiresAt: now.Add(time.Duration(days) * 24 * time.Hour), Status: InvitePending,
	}
	change := Change{Kind: "invite"}
	if err := s.put(&change, func(state *diskState) error {
		actor, ok := state.Users[request.InvitedBy]
		if !ok || actor.Disabled {
			return ErrForbidden
		}
		switch request.TargetKind {
		case InviteKindProject:
			if projectRole(*state, request.InvitedBy, request.TargetID) < RoleOwner {
				return ErrForbidden
			}
			change.ProjectIDs = []string{request.TargetID}
		case InviteKindTeam:
			team, exists := state.Teams[request.TargetID]
			if !exists {
				return ErrTeamNotFound
			}
			if !actor.Admin && team.OwnerID != actor.ID && team.Members[actor.ID] != TeamManager {
				return ErrForbidden
			}
			change.UserIDs = teamUserIDs(team)
			change.ProjectIDs = grantedTeamProjects(*state, team.ID)
		}
		pending := 0
		for _, current := range state.Invites {
			if current.TargetKind == request.TargetKind && current.TargetID == request.TargetID &&
				current.Status == InvitePending && now.Before(current.ExpiresAt) {
				pending++
			}
		}
		if pending >= maxPendingInvites {
			return ErrInviteLimit
		}
		state.Invites[invite.ID] = invite
		return nil
	}); err != nil {
		return Invite{}, "", err
	}
	return invite, token, nil
}

// InvitesForTarget returns pending, unexpired invitations for one target.
func (s *Store) InvitesForTarget(kind InviteTargetKind, targetID string, now time.Time) []Invite {
	state := s.snapshot()
	invites := make([]Invite, 0)
	for _, invite := range state.Invites {
		if invite.TargetKind == kind && invite.TargetID == targetID &&
			invite.Status == InvitePending && now.Before(invite.ExpiresAt) {
			invites = append(invites, invite)
		}
	}
	sortInvites(invites)
	return invites
}

// TeamInvitesFor returns pending invitations to a team for its managers.
func (s *Store) TeamInvitesFor(teamID, actorID string, now time.Time) ([]Invite, error) {
	state := s.snapshot()
	team, ok := state.Teams[teamID]
	if !ok {
		return nil, ErrTeamNotFound
	}
	actor, ok := state.Users[actorID]
	if !ok || actor.Disabled {
		return nil, ErrTeamNotFound
	}
	if !actor.Admin && team.OwnerID != actor.ID && team.Members[actor.ID] != TeamManager {
		return nil, ErrForbidden
	}
	invites := make([]Invite, 0)
	for _, invite := range state.Invites {
		if invite.TargetKind == InviteKindTeam && invite.TargetID == teamID &&
			invite.Status == InvitePending && now.Before(invite.ExpiresAt) {
			invites = append(invites, invite)
		}
	}
	sortInvites(invites)
	return invites, nil
}

// InvitesForEmail returns pending invitations only for the user's verified email.
func (s *Store) InvitesForEmail(email string, verified bool, now time.Time) []Invite {
	email = normalizeEmail(email)
	if !verified || email == "" {
		return []Invite{}
	}
	state := s.snapshot()
	invites := make([]Invite, 0)
	for _, invite := range state.Invites {
		if invite.Status == InvitePending && invite.Email == email && now.Before(invite.ExpiresAt) {
			invites = append(invites, invite)
		}
	}
	sortInvites(invites)
	return invites
}

// InviteAllowsAdmission reports whether a pending invite matches the profile or token.
func (s *Store) InviteAllowsAdmission(admission InviteAdmission, now time.Time) bool {
	email := normalizeEmail(admission.Email)
	s.mu.Lock()
	defer s.mu.Unlock()
	if admission.Token != "" {
		hash, valid := inviteTokenHash(admission.Token)
		if valid {
			for _, invite := range s.data.Invites {
				if subtle.ConstantTimeCompare(hash[:], invite.TokenHash[:]) == 1 &&
					invite.Status == InvitePending && now.Before(invite.ExpiresAt) &&
					(invite.Email == "" || (admission.EmailVerified && invite.Email == email)) &&
					inviteTargetActive(s.data, invite) {
					return true
				}
			}
		}
	}
	if !admission.EmailVerified || email == "" {
		return false
	}
	for _, invite := range s.data.Invites {
		if invite.Status == InvitePending && invite.Email == email && now.Before(invite.ExpiresAt) &&
			inviteTargetActive(s.data, invite) {
			return true
		}
	}
	return false
}

func inviteTargetActive(state diskState, invite Invite) bool {
	inviter, ok := state.Users[invite.InvitedBy]
	if !ok || inviter.Disabled {
		return false
	}
	switch invite.TargetKind {
	case InviteKindProject:
		return projectRole(state, inviter.ID, invite.TargetID) >= RoleOwner
	case InviteKindTeam:
		team, exists := state.Teams[invite.TargetID]
		return exists && (inviter.Admin || team.OwnerID == inviter.ID || team.Members[inviter.ID] == TeamManager)
	default:
		return false
	}
}

func normalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

func sortInvites(invites []Invite) {
	sort.Slice(invites, func(left, right int) bool {
		if invites[left].CreatedAt.Equal(invites[right].CreatedAt) {
			return invites[left].ID < invites[right].ID
		}
		return invites[left].CreatedAt.Before(invites[right].CreatedAt)
	})
}
