package identity

import (
	"encoding/json"
	"sort"
	"strings"
)

func principalUserIDs(principal string) []string {
	kind, id, _ := strings.Cut(principal, ":")
	if kind == "user" {
		return []string{id}
	}
	return nil
}

func teamUserIDs(team Team) []string {
	ids := make([]string, 0, len(team.Members)+1)
	ids = append(ids, team.OwnerID)
	for userID := range team.Members {
		ids = append(ids, userID)
	}
	sort.Strings(ids)
	unique := ids[:0]
	for _, id := range ids {
		if len(unique) == 0 || unique[len(unique)-1] != id {
			unique = append(unique, id)
		}
	}
	return unique
}

func cloneTeam(team Team) Team {
	if team.Members != nil {
		members := make(map[string]TeamRole, len(team.Members))
		for id, role := range team.Members {
			members[id] = role
		}
		team.Members = members
	}
	return team
}

func cloneState(state diskState) diskState {
	copyState := emptyState()
	copyState.Version = state.Version
	for id, user := range state.Users {
		copyState.Users[id] = user
	}
	for key, identity := range state.Identities {
		copyState.Identities[key] = identity
	}
	for id, team := range state.Teams {
		copyState.Teams[id] = cloneTeam(team)
	}
	for key, grant := range state.Grants {
		copyState.Grants[key] = grant
	}
	for id, invite := range state.Invites {
		copyState.Invites[id] = invite
	}
	for id, project := range state.Projects {
		copyState.Projects[id] = project
	}
	for id, layout := range state.Layouts {
		copyState.Layouts[id] = append(json.RawMessage(nil), layout...)
	}
	for id, account := range state.Accounts {
		copyState.Accounts[id] = account
	}
	for id, group := range state.Groups {
		copyState.Groups[id] = group
	}
	copyState.NextID = state.NextID
	return copyState
}

func cloneChange(change Change) Change {
	change.ProjectIDs = append([]string(nil), change.ProjectIDs...)
	change.UserIDs = append([]string(nil), change.UserIDs...)
	return change
}
