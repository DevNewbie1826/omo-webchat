package identity

import "errors"

var ErrTeamGrantExists = errors.New("identity: team already has a project grant")

type TeamGrantMutationKind uint8

const (
	AddTeamGrant TeamGrantMutationKind = iota + 1
	SetTeamGrantRole
	RemoveTeamGrant
)

type TeamGrantMutation struct {
	Kind      TeamGrantMutationKind
	ActorID   string
	ProjectID string
	TeamID    string
	Role      Role
}

// MutateTeamGrant rechecks project ownership for every change and requires
// team membership when creating a grant, unless the caller is an admin.
func (s *Store) MutateTeamGrant(mutation TeamGrantMutation) error {
	if mutation.ActorID == "" || mutation.ProjectID == "" || mutation.TeamID == "" {
		return ErrInvalid
	}
	principal := "team:" + mutation.TeamID
	change := Change{ProjectIDs: []string{mutation.ProjectID}, Kind: "grant"}
	return s.put(&change, func(state *diskState) error {
		actor, ok := state.Users[mutation.ActorID]
		if !ok || actor.Disabled || projectRole(*state, mutation.ActorID, mutation.ProjectID) < RoleOwner {
			return ErrForbidden
		}
		team, ok := state.Teams[mutation.TeamID]
		if !ok {
			return ErrTeamNotFound
		}
		if mutation.Kind == AddTeamGrant && !actor.Admin && team.OwnerID != actor.ID && !teamHasMember(team, actor.ID) {
			return ErrForbidden
		}
		key := grantKey(mutation.ProjectID, principal)
		switch mutation.Kind {
		case AddTeamGrant:
			if mutation.Role != RoleFollower && mutation.Role != RoleEditor {
				return ErrInvalid
			}
			if _, exists := state.Grants[key]; exists {
				return ErrTeamGrantExists
			}
			state.Grants[key] = Grant{ProjectID: mutation.ProjectID, Principal: principal, Role: mutation.Role}
		case SetTeamGrantRole:
			if mutation.Role != RoleFollower && mutation.Role != RoleEditor {
				return ErrInvalid
			}
			grant, exists := state.Grants[key]
			if !exists {
				return ErrTeamNotFound
			}
			grant.Role = mutation.Role
			state.Grants[key] = grant
		case RemoveTeamGrant:
			if _, exists := state.Grants[key]; !exists {
				return ErrTeamNotFound
			}
			delete(state.Grants, key)
		default:
			return ErrInvalid
		}
		change.UserIDs = teamUserIDs(team)
		return nil
	})
}
