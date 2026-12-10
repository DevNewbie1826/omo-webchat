package identity

import (
	"fmt"
	"sort"
	"strings"
)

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

func (s *Store) ProjectEditorUsers(projectID string) []string {
	state := s.snapshot()
	users := make([]string, 0)
	for userID := range state.Users {
		if projectRole(state, userID, projectID) >= RoleEditor {
			users = append(users, userID)
		}
	}
	sort.Strings(users)
	return users
}

func (s *Store) TeamProjectIDs(teamID string) []string {
	state := s.snapshot()
	projects := make([]string, 0)
	for _, grant := range state.Grants {
		if grant.Principal == "team:"+teamID {
			projects = append(projects, grant.ProjectID)
		}
	}
	sort.Strings(projects)
	return projects
}

func (s *Store) SetProjectProvisioning(projectID string, provisioning ProjectProvisioningState, message string) error {
	if projectID == "" || !validUTF8(projectID, message) ||
		(provisioning != ProjectProvisioning && provisioning != ProjectProvisioningReady && provisioning != ProjectProvisioningFailed) {
		return fmt.Errorf("%w: invalid project provisioning state", ErrInvalid)
	}
	change := Change{ProjectIDs: []string{projectID}, Kind: "project"}
	return s.put(&change, func(state *diskState) error {
		settings := state.Projects[projectID]
		settings.ProjectID = projectID
		settings.Provisioning = provisioning
		settings.ProvisioningError = message
		state.Projects[projectID] = settings
		return nil
	})
}

// SetProjectPendingClone records clone, or clears it when clone is zero.
func (s *Store) SetProjectPendingClone(projectID string, clone ProjectClone) error {
	if projectID == "" || !validUTF8(projectID, clone.URL, clone.UserID) || (clone.URL == "") != (clone.UserID == "") {
		return fmt.Errorf("%w: invalid project clone", ErrInvalid)
	}
	change := Change{ProjectIDs: []string{projectID}, Kind: "project"}
	return s.put(&change, func(state *diskState) error {
		settings := state.Projects[projectID]
		settings.ProjectID = projectID
		settings.PendingClone = clone
		state.Projects[projectID] = settings
		return nil
	})
}
