package identity

import (
	"sort"
	"strings"
)

type Authorizer struct {
	store         *Store
	projectExists func(string) bool
}

func NewAuthorizer(store *Store, projectExists func(string) bool) *Authorizer {
	return &Authorizer{store: store, projectExists: projectExists}
}

func (a *Authorizer) ProjectRole(userID, projectID string) Role {
	if a.store == nil || a.projectExists == nil || !a.projectExists(projectID) {
		return RoleNone
	}
	return projectRole(a.store.snapshot(), userID, projectID)
}

// PromptAuthor returns a sender profile and effective member count from one
// identity snapshot so a concurrent grant change cannot split the decision.
func (a *Authorizer) PromptAuthor(userID, projectID string) (User, int, bool) {
	if a.store == nil {
		return User{}, 0, false
	}
	state := a.store.snapshot()
	user, ok := state.Users[userID]
	return user, projectMemberCount(state, projectID), ok
}

// ProjectMemberCount counts enabled users with an effective role from a
// direct or team grant. Admin status alone does not add a project member.
func (a *Authorizer) ProjectMemberCount(projectID string) int {
	if a.store == nil {
		return 0
	}
	return projectMemberCount(a.store.snapshot(), projectID)
}

// ProjectParticipants returns enabled users with an effective role in
// projectID from one identity snapshot.
func (a *Authorizer) ProjectParticipants(projectID string) []User {
	if a.store == nil || a.projectExists == nil || !a.projectExists(projectID) {
		return nil
	}
	state := a.store.snapshot()
	participants := make([]User, 0, len(state.Users))
	for _, user := range state.Users {
		if projectRole(state, user.ID, projectID) != RoleNone {
			participants = append(participants, user)
		}
	}
	sort.Slice(participants, func(i, j int) bool {
		return participants[i].ID < participants[j].ID
	})
	return participants
}

func projectMemberCount(state diskState, projectID string) int {
	members := make(map[string]struct{})
	for _, grant := range state.Grants {
		if grant.ProjectID != projectID {
			continue
		}
		kind, id, _ := strings.Cut(grant.Principal, ":")
		switch kind {
		case "user":
			members[id] = struct{}{}
		case "team":
			team, ok := state.Teams[id]
			if !ok {
				continue
			}
			members[team.OwnerID] = struct{}{}
			for userID := range team.Members {
				members[userID] = struct{}{}
			}
		}
	}
	count := 0
	for userID := range members {
		if projectRole(state, userID, projectID) != RoleNone {
			count++
		}
	}
	return count
}

func (a *Authorizer) VisibleProjects(userID string) map[string]Role {
	if a.store == nil || a.projectExists == nil {
		return map[string]Role{}
	}
	state := a.store.snapshot()
	user, ok := state.Users[userID]
	if !ok || user.Disabled {
		return map[string]Role{}
	}
	if user.Admin {
		visible := make(map[string]Role, len(state.Projects))
		for projectID := range state.Projects {
			if a.projectExists(projectID) {
				visible[projectID] = RoleOwner
			}
		}
		for _, grant := range state.Grants {
			if _, seen := visible[grant.ProjectID]; !seen && a.projectExists(grant.ProjectID) {
				visible[grant.ProjectID] = RoleOwner
			}
		}
		return visible
	}

	projects := make(map[string]struct{}, len(state.Projects)+len(state.Grants))
	for projectID := range state.Projects {
		projects[projectID] = struct{}{}
	}
	for _, grant := range state.Grants {
		projects[grant.ProjectID] = struct{}{}
	}
	visible := make(map[string]Role)
	for projectID := range projects {
		if !a.projectExists(projectID) {
			continue
		}
		if role := projectRole(state, userID, projectID); role != RoleNone {
			visible[projectID] = role
		}
	}
	return visible
}

func projectRole(state diskState, userID, projectID string) Role {
	user, ok := state.Users[userID]
	if !ok || user.Disabled {
		return RoleNone
	}
	if user.Admin {
		return RoleOwner
	}

	role := RoleNone
	for _, grant := range state.Grants {
		if grant.ProjectID != projectID {
			continue
		}
		if grant.Principal == "user:"+userID {
			role = maxRole(role, grant.Role)
			continue
		}
		kind, teamID, ok := strings.Cut(grant.Principal, ":")
		if !ok || kind != "team" {
			continue
		}
		team, exists := state.Teams[teamID]
		if !exists || (team.OwnerID != userID && !teamHasMember(team, userID)) {
			continue
		}
		teamRole := grant.Role
		if teamRole > RoleEditor {
			teamRole = RoleEditor
		}
		role = maxRole(role, teamRole)
	}
	return role
}

func maxRole(left, right Role) Role {
	if right > left {
		return right
	}
	return left
}

func teamHasMember(team Team, userID string) bool {
	_, ok := team.Members[userID]
	return ok
}
