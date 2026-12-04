package identity

import (
	"errors"
	"fmt"
	"sort"
	"strings"
)

var (
	// ErrLastAdmin refuses any change that would leave no enabled admin.
	ErrLastAdmin = errors.New("identity: cannot remove the last enabled admin")
	// ErrProtectedUser refuses deleting the bootstrap local admin.
	ErrProtectedUser = errors.New("identity: this user cannot be deleted")
	// ErrLastProjectOwner marks projects that would lose their last enabled
	// direct owner; the error carries their IDs.
	ErrLastProjectOwner = errors.New("identity: user is the last enabled owner of a project")
)

// LastProjectOwnerError lists the projects a deletion would orphan.
type LastProjectOwnerError struct {
	ProjectIDs []string
}

func (e *LastProjectOwnerError) Error() string {
	return fmt.Sprintf("%s: %s", ErrLastProjectOwner, strings.Join(e.ProjectIDs, ", "))
}

func (e *LastProjectOwnerError) Is(target error) bool { return target == ErrLastProjectOwner }

// AdminUserPatch changes an existing user's admin or disabled flag. A nil
// field is left alone; disabling is checked against the last enabled admin so
// the deployment always keeps one way in.
type AdminUserPatch struct {
	ActorID  string
	UserID   string
	Admin    *bool
	Disabled *bool
}

// AdminUserDeletion removes a user's access. TransferTo maps a project the
// user owns to the user who becomes its owner; Orphan drops the remaining
// owner grants instead of refusing the deletion.
type AdminUserDeletion struct {
	ActorID    string
	UserID     string
	TransferTo map[string]string
	Orphan     bool
}

// AdminDeletion reports the records an admin deletion touched. The user is
// kept as a disabled "former member" so attribution still resolves.
type AdminDeletion struct {
	User       User
	ProjectIDs []string
	TeamIDs    []string
}

// AdminUpdateUser changes admin/disabled flags under one identity lock, so a
// concurrent change cannot strip the deployment's last enabled admin.
func (s *Store) AdminUpdateUser(patch AdminUserPatch) (User, error) {
	if patch.ActorID == "" || patch.UserID == "" || (patch.Admin == nil && patch.Disabled == nil) {
		return User{}, ErrInvalid
	}
	change := Change{UserIDs: []string{patch.UserID}, Kind: "user"}
	var updated User
	err := s.put(&change, func(state *diskState) error {
		if !callerIsAdmin(*state, patch.ActorID) {
			return ErrForbidden
		}
		user, ok := state.Users[patch.UserID]
		if !ok {
			return ErrNotFound
		}
		admin, disabled := user.Admin, user.Disabled
		if patch.Admin != nil {
			admin = *patch.Admin
		}
		if patch.Disabled != nil {
			disabled = *patch.Disabled
		}
		if user.Admin && !user.Disabled && (!admin || disabled) && enabledAdminCount(*state) == 1 {
			return ErrLastAdmin
		}
		user.Admin, user.Disabled = admin, disabled
		state.Users[user.ID] = user
		updated = user
		return nil
	})
	if err != nil {
		return User{}, err
	}
	return updated, nil
}

// AdminDeleteUser removes a user's grants, team memberships, and pending
// sent invites in one write, then leaves the user record disabled.
func (s *Store) AdminDeleteUser(deletion AdminUserDeletion) (AdminDeletion, error) {
	if deletion.ActorID == "" || deletion.UserID == "" {
		return AdminDeletion{}, ErrInvalid
	}
	change := Change{UserIDs: []string{deletion.UserID}, Kind: "user"}
	var result AdminDeletion
	err := s.put(&change, func(state *diskState) error {
		if !callerIsAdmin(*state, deletion.ActorID) {
			return ErrForbidden
		}
		user, ok := state.Users[deletion.UserID]
		if !ok {
			return ErrNotFound
		}
		if user.ID == "local" {
			return ErrProtectedUser
		}
		if user.Admin && !user.Disabled && enabledAdminCount(*state) == 1 {
			return ErrLastAdmin
		}
		manager, err := teamOwnerSuccessor(*state, deletion.ActorID, user.ID)
		if err != nil {
			return err
		}
		transfers, err := validatedTransfers(*state, user.ID, deletion.TransferTo)
		if err != nil {
			return err
		}
		if blocked := lastOwnedProjects(*state, user.ID, transfers, deletion.Orphan); len(blocked) > 0 {
			return &LastProjectOwnerError{ProjectIDs: blocked}
		}

		projects := make(map[string]struct{})
		for projectID, targetID := range transfers {
			principal := "user:" + targetID
			state.Grants[grantKey(projectID, principal)] = Grant{ProjectID: projectID, Principal: principal, Role: RoleOwner}
			projects[projectID] = struct{}{}
			delete(state.Grants, grantKey(projectID, "user:"+user.ID))
		}
		for key, grant := range state.Grants {
			if grant.Principal != "user:"+user.ID {
				continue
			}
			projects[grant.ProjectID] = struct{}{}
			delete(state.Grants, key)
		}

		var teamIDs []string
		for teamID, team := range state.Teams {
			touched := false
			if team.OwnerID == user.ID {
				team.OwnerID = manager
				if team.Members == nil {
					team.Members = make(map[string]TeamRole)
				}
				team.Members[manager] = TeamManager
				touched = true
			}
			if _, member := team.Members[user.ID]; member {
				delete(team.Members, user.ID)
				touched = true
			}
			if !touched {
				continue
			}
			state.Teams[teamID] = team
			teamIDs = append(teamIDs, teamID)
			for _, grant := range state.Grants {
				if grant.Principal == "team:"+teamID {
					projects[grant.ProjectID] = struct{}{}
				}
			}
		}
		sort.Strings(teamIDs)

		for id, invite := range state.Invites {
			if invite.InvitedBy == user.ID && invite.Status == InvitePending {
				invite.Status = InviteRevoked
				state.Invites[id] = invite
			}
		}

		user.Disabled = true
		state.Users[user.ID] = user
		result = AdminDeletion{User: user, ProjectIDs: sortedSet(projects), TeamIDs: teamIDs}
		change.ProjectIDs = result.ProjectIDs
		if manager != deletion.ActorID {
			change.UserIDs = append(change.UserIDs, manager)
		}
		return nil
	})
	if err != nil {
		return AdminDeletion{}, err
	}
	return result, nil
}

// Users returns every stored user in ID order, including disabled former
// members, so an admin list stays complete after a deletion.
func (s *Store) Users() []User {
	s.mu.Lock()
	defer s.mu.Unlock()
	users := make([]User, 0, len(s.data.Users))
	for _, user := range s.data.Users {
		users = append(users, user)
	}
	sort.Slice(users, func(i, j int) bool { return users[i].ID < users[j].ID })
	return users
}

func callerIsAdmin(state diskState, actorID string) bool {
	actor, ok := state.Users[actorID]
	return ok && !actor.Disabled && actor.Admin
}

func enabledAdminCount(state diskState) int {
	count := 0
	for _, user := range state.Users {
		if user.Admin && !user.Disabled {
			count++
		}
	}
	return count
}

// teamOwnerSuccessor names the admin who takes over the deleted user's teams:
// the acting admin, or for a self-deletion the first other enabled admin.
func teamOwnerSuccessor(state diskState, actorID, userID string) (string, error) {
	if actorID != userID {
		return actorID, nil
	}
	candidates := make([]string, 0)
	for id, user := range state.Users {
		if id != userID && user.Admin && !user.Disabled {
			candidates = append(candidates, id)
		}
	}
	if len(candidates) == 0 {
		return "", ErrLastAdmin
	}
	sort.Strings(candidates)
	return candidates[0], nil
}

// validatedTransfers keeps only well-formed ownership handovers: the project
// must be one the deleted user owns, and the successor must be an enabled
// other user.
func validatedTransfers(state diskState, userID string, requested map[string]string) (map[string]string, error) {
	transfers := make(map[string]string, len(requested))
	for projectID, targetID := range requested {
		grant, ok := state.Grants[grantKey(projectID, "user:"+userID)]
		if projectID == "" || !ok || grant.Role != RoleOwner {
			return nil, fmt.Errorf("%w: %q is not a project the user owns", ErrInvalid, projectID)
		}
		target, ok := state.Users[targetID]
		if !ok || target.Disabled || target.ID == userID {
			return nil, fmt.Errorf("%w: transfer target %q is not an enabled user", ErrInvalid, targetID)
		}
		transfers[projectID] = targetID
	}
	return transfers, nil
}

// lastOwnedProjects lists the projects the deletion would leave without an
// enabled direct owner and the request does not cover.
func lastOwnedProjects(state diskState, userID string, transfers map[string]string, orphan bool) []string {
	if orphan {
		return nil
	}
	blocked := make([]string, 0)
	for _, grant := range state.Grants {
		if grant.Principal != "user:"+userID || grant.Role != RoleOwner {
			continue
		}
		if enabledDirectOwners(state, grant.ProjectID) > 1 {
			continue
		}
		if _, covered := transfers[grant.ProjectID]; covered {
			continue
		}
		blocked = append(blocked, grant.ProjectID)
	}
	sort.Strings(blocked)
	return blocked
}

func sortedSet(values map[string]struct{}) []string {
	out := make([]string, 0, len(values))
	for value := range values {
		out = append(out, value)
	}
	sort.Strings(out)
	return out
}
