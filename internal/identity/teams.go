package identity

import (
	"errors"
	"sort"
)

var (
	ErrTeamNotFound   = errors.New("identity: team not found")
	ErrTeamAlreadySet = errors.New("identity: user already belongs to team")
	ErrTeamLastOwner  = errors.New("identity: team must retain an owner")
)

type TeamMutationKind uint8

const (
	AddTeamMember TeamMutationKind = iota + 1
	SetTeamMemberRole
	RemoveTeamMember
	LeaveTeam
)

type TeamMutation struct {
	Kind       TeamMutationKind
	ActorID    string
	TeamID     string
	UserID     string
	Role       TeamRole
	TransferTo string
}

// MutateTeam checks authority, membership roles, and ownership transfer under
// one identity lock so concurrent manager changes cannot authorize stale work.
func (s *Store) MutateTeam(mutation TeamMutation) error {
	if mutation.ActorID == "" || mutation.TeamID == "" {
		return ErrInvalid
	}
	change := Change{Kind: "team"}
	return s.put(&change, func(state *diskState) error {
		team, ok := state.Teams[mutation.TeamID]
		if !ok {
			return ErrTeamNotFound
		}
		priorTeam := cloneTeam(team)
		actor, ok := state.Users[mutation.ActorID]
		if !ok || actor.Disabled {
			return ErrTeamNotFound
		}
		manager := canManageTeam(*state, actor.ID, team)
		if mutation.Kind == LeaveTeam {
			return mutateTeamLeave(state, &team, mutation, &change)
		}
		if !manager {
			return ErrForbidden
		}
		switch mutation.Kind {
		case AddTeamMember:
			if mutation.UserID == "" || (mutation.Role != TeamMember && mutation.Role != TeamManager) ||
				mutation.UserID == team.OwnerID {
				return ErrInvalid
			}
			user, exists := state.Users[mutation.UserID]
			if !exists || user.Disabled {
				return ErrTeamNotFound
			}
			if _, exists := team.Members[mutation.UserID]; exists {
				return ErrTeamAlreadySet
			}
			if team.Members == nil {
				team.Members = make(map[string]TeamRole)
			}
			team.Members[mutation.UserID] = mutation.Role
		case SetTeamMemberRole:
			if mutation.UserID == "" || (mutation.Role != TeamMember && mutation.Role != TeamManager) ||
				mutation.UserID == team.OwnerID {
				return ErrInvalid
			}
			if _, exists := team.Members[mutation.UserID]; !exists {
				return ErrTeamNotFound
			}
			user := state.Users[mutation.UserID]
			if user.Disabled {
				return ErrTeamNotFound
			}
			team.Members[mutation.UserID] = mutation.Role
		case RemoveTeamMember:
			if mutation.UserID == "" || mutation.UserID == team.OwnerID {
				return ErrInvalid
			}
			if _, exists := team.Members[mutation.UserID]; !exists {
				return ErrTeamNotFound
			}
			delete(team.Members, mutation.UserID)
		default:
			return ErrInvalid
		}
		state.Teams[team.ID] = team
		change.UserIDs = changedTeamUsers(priorTeam, team)
		change.ProjectIDs = grantedTeamProjects(*state, team.ID)
		return nil
	})
}

func mutateTeamLeave(state *diskState, team *Team, mutation TeamMutation, change *Change) error {
	priorTeam := cloneTeam(*team)
	if mutation.ActorID == team.OwnerID {
		if mutation.TransferTo == "" || mutation.TransferTo == mutation.ActorID {
			return ErrTeamLastOwner
		}
		if _, exists := team.Members[mutation.TransferTo]; !exists {
			return ErrTeamLastOwner
		}
		target := state.Users[mutation.TransferTo]
		if target.ID == "" || target.Disabled {
			return ErrTeamNotFound
		}
		team.OwnerID = mutation.TransferTo
		delete(team.Members, mutation.TransferTo)
	} else if _, ok := team.Members[mutation.ActorID]; !ok {
		return ErrTeamNotFound
	}
	delete(team.Members, mutation.ActorID)
	state.Teams[team.ID] = *team
	change.UserIDs = changedTeamUsers(priorTeam, *team)
	change.ProjectIDs = grantedTeamProjects(*state, team.ID)
	return nil
}

func changedTeamUsers(before, after Team) []string {
	users := make(map[string]struct{})
	for _, userID := range teamUserIDs(before) {
		users[userID] = struct{}{}
	}
	for _, userID := range teamUserIDs(after) {
		users[userID] = struct{}{}
	}
	ids := make([]string, 0, len(users))
	for userID := range users {
		ids = append(ids, userID)
	}
	sort.Strings(ids)
	return ids
}

func teamOwnerOrAdmin(state diskState, actorID string, team Team) bool {
	actor, ok := state.Users[actorID]
	return ok && !actor.Disabled && (actor.Admin || actor.ID == team.OwnerID)
}

func canManageTeam(state diskState, actorID string, team Team) bool {
	actor, ok := state.Users[actorID]
	return ok && !actor.Disabled &&
		(actor.Admin || actor.ID == team.OwnerID || team.Members[actorID] == TeamManager)
}

func grantedTeamProjects(state diskState, teamID string) []string {
	projects := make([]string, 0)
	for _, grant := range state.Grants {
		if grant.Principal == "team:"+teamID {
			projects = append(projects, grant.ProjectID)
		}
	}
	sort.Strings(projects)
	return projects
}
