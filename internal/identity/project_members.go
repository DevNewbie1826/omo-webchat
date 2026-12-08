package identity

import (
	"errors"
	"fmt"
	"sort"
	"strings"
)

var (
	ErrForbidden     = errors.New("identity: project owner role required")
	ErrLastOwner     = errors.New("identity: project must retain an enabled direct owner")
	ErrNotFound      = errors.New("identity: project member not found")
	ErrAlreadyMember = errors.New("identity: user already has a direct project grant")
	ErrAccessViaTeam = errors.New("identity: access is inherited from a team")
)

type ProjectMutationKind uint8

const (
	AddProjectMember ProjectMutationKind = iota + 1
	SetProjectMemberRole
	RemoveProjectMember
	LeaveProject
	TransferProjectOwner
	SetProjectSettings
)

type ProjectMutation struct {
	Kind                  ProjectMutationKind
	ActorID               string
	ProjectID             string
	Principal             string
	Email                 string
	Role                  Role
	KeepAs                Role
	FollowersCanReadFiles bool
}

type AccessViaTeamError struct {
	Teams []string
}

func (e *AccessViaTeamError) Error() string {
	return fmt.Sprintf("%s: %s", ErrAccessViaTeam, strings.Join(e.Teams, ", "))
}

func (e *AccessViaTeamError) Is(target error) bool {
	return target == ErrAccessViaTeam
}

// MutateProject rechecks the actor's current role and changes project metadata
// while holding the identity lock. Store subscribers are notified after unlock.
func (s *Store) MutateProject(mutation ProjectMutation) (string, error) {
	if mutation.ActorID == "" || mutation.ProjectID == "" {
		return "", ErrInvalid
	}
	var principal string
	change := Change{ProjectIDs: []string{mutation.ProjectID}, Kind: "grant"}
	err := s.put(&change, func(state *diskState) error {
		actor, ok := state.Users[mutation.ActorID]
		if !ok || actor.Disabled {
			return ErrForbidden
		}
		actorRole := projectRole(*state, mutation.ActorID, mutation.ProjectID)
		if mutation.Kind == LeaveProject && actorRole == RoleNone {
			return ErrNotFound
		}
		if mutation.Kind != LeaveProject && actorRole < RoleOwner {
			return ErrForbidden
		}
		switch mutation.Kind {
		case AddProjectMember:
			principal = memberPrincipal(*state, mutation)
			if principal == "" {
				return ErrNotFound
			}
			if _, exists := state.Grants[grantKey(mutation.ProjectID, principal)]; exists {
				return ErrAlreadyMember
			}
			if mutation.Role != RoleFollower && mutation.Role != RoleEditor {
				return ErrInvalid
			}
			change.UserIDs = principalUserIDs(principal)
			state.Grants[grantKey(mutation.ProjectID, principal)] = Grant{
				ProjectID: mutation.ProjectID, Principal: principal, Role: mutation.Role,
			}
		case SetProjectMemberRole:
			if !validMemberRole(mutation.Role) || !validPrincipal(mutation.Principal) {
				return ErrInvalid
			}
			if strings.HasPrefix(mutation.Principal, "team:") && mutation.Role == RoleOwner {
				return ErrInvalid
			}
			grant, ok := state.Grants[grantKey(mutation.ProjectID, mutation.Principal)]
			if !ok {
				return ErrNotFound
			}
			principal = mutation.Principal
			change.UserIDs = principalUserIDs(principal)
			if mutation.Role == RoleNone {
				delete(state.Grants, grantKey(mutation.ProjectID, principal))
			} else {
				grant.Role = mutation.Role
				state.Grants[grantKey(mutation.ProjectID, principal)] = grant
			}
		case RemoveProjectMember:
			if !validPrincipal(mutation.Principal) {
				return ErrInvalid
			}
			key := grantKey(mutation.ProjectID, mutation.Principal)
			if _, ok := state.Grants[key]; !ok {
				return ErrNotFound
			}
			principal = mutation.Principal
			change.UserIDs = principalUserIDs(principal)
			delete(state.Grants, key)
		case LeaveProject:
			principal = "user:" + mutation.ActorID
			key := grantKey(mutation.ProjectID, principal)
			if _, ok := state.Grants[key]; ok {
				change.UserIDs = []string{mutation.ActorID}
				delete(state.Grants, key)
			} else {
				teams := inheritedProjectTeams(*state, mutation.ActorID, mutation.ProjectID)
				if len(teams) > 0 {
					return &AccessViaTeamError{Teams: teams}
				}
				return ErrNotFound
			}
		case TransferProjectOwner:
			if mutation.Principal == "" || mutation.Principal == "user:"+mutation.ActorID ||
				(mutation.KeepAs != RoleNone && mutation.KeepAs != RoleFollower && mutation.KeepAs != RoleEditor) {
				return ErrInvalid
			}
			targetID := strings.TrimPrefix(mutation.Principal, "user:")
			target, ok := state.Users[targetID]
			if !ok || target.Disabled {
				return ErrNotFound
			}
			oldPrincipal := "user:" + mutation.ActorID
			oldGrant, ok := state.Grants[grantKey(mutation.ProjectID, oldPrincipal)]
			if (!ok || oldGrant.Role != RoleOwner) && !actor.Admin {
				return ErrForbidden
			}
			principal = "user:" + targetID
			change.UserIDs = []string{targetID}
			state.Grants[grantKey(mutation.ProjectID, principal)] = Grant{
				ProjectID: mutation.ProjectID, Principal: principal, Role: RoleOwner,
			}
			if ok && oldGrant.Role == RoleOwner {
				change.UserIDs = append(change.UserIDs, mutation.ActorID)
				if mutation.KeepAs == RoleNone {
					delete(state.Grants, grantKey(mutation.ProjectID, oldPrincipal))
				} else {
					oldGrant.Role = mutation.KeepAs
					state.Grants[grantKey(mutation.ProjectID, oldPrincipal)] = oldGrant
				}
			}
		case SetProjectSettings:
			settings := state.Projects[mutation.ProjectID]
			settings.ProjectID = mutation.ProjectID
			settings.FollowersCanReadFiles = mutation.FollowersCanReadFiles
			state.Projects[mutation.ProjectID] = settings
		default:
			return ErrInvalid
		}
		if enabledDirectOwners(*state, mutation.ProjectID) == 0 {
			return ErrLastOwner
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return principal, nil
}

func memberPrincipal(state diskState, mutation ProjectMutation) string {
	if mutation.Principal != "" {
		userID := strings.TrimPrefix(mutation.Principal, "user:")
		user, ok := state.Users[userID]
		if strings.HasPrefix(mutation.Principal, "user:") && ok && !user.Disabled {
			return "user:" + userID
		}
		return ""
	}
	principal := ""
	for id, user := range state.Users {
		if normalizeEmail(user.Email) == normalizeEmail(mutation.Email) && user.EmailVerified && !user.Disabled {
			if principal != "" {
				return ""
			}
			principal = "user:" + id
		}
	}
	return principal
}

func validMemberRole(role Role) bool {
	return role == RoleNone || role == RoleFollower || role == RoleEditor || role == RoleOwner
}

func enabledDirectOwners(state diskState, projectID string) int {
	count := 0
	for _, grant := range state.Grants {
		if grant.ProjectID != projectID || grant.Role != RoleOwner || !strings.HasPrefix(grant.Principal, "user:") {
			continue
		}
		user := state.Users[strings.TrimPrefix(grant.Principal, "user:")]
		if !user.Disabled {
			count++
		}
	}
	return count
}

func inheritedProjectTeams(state diskState, userID, projectID string) []string {
	names := make([]string, 0)
	for _, grant := range state.Grants {
		if grant.ProjectID != projectID || !strings.HasPrefix(grant.Principal, "team:") {
			continue
		}
		team := state.Teams[strings.TrimPrefix(grant.Principal, "team:")]
		if team.OwnerID == userID {
			names = append(names, team.Name)
			continue
		}
		if _, ok := team.Members[userID]; ok {
			names = append(names, team.Name)
		}
	}
	sort.Strings(names)
	return names
}
