package identity

import "strings"

// DeleteProject removes all identity records whose target is the project.
// It is safe to call after the workspace metadata has already been removed:
// orphaned grants authorize nothing because ProjectRole checks existence.
func (s *Store) DeleteProject(projectID string) error {
	change := Change{ProjectIDs: []string{projectID}, Kind: "project_deleted"}
	return s.put(&change, func(state *diskState) error {
		for key, grant := range state.Grants {
			if grant.ProjectID != projectID {
				continue
			}
			kind, id, _ := strings.Cut(grant.Principal, ":")
			switch kind {
			case "user":
				change.UserIDs = append(change.UserIDs, id)
			case "team":
				if team, ok := state.Teams[id]; ok {
					change.UserIDs = append(change.UserIDs, teamUserIDs(team)...)
				}
			}
			delete(state.Grants, key)
		}
		for id, invite := range state.Invites {
			if invite.TargetKind == "project" && invite.TargetID == projectID {
				delete(state.Invites, id)
			}
		}
		delete(state.Projects, projectID)
		return nil
	})
}
