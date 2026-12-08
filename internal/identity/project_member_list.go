package identity

import (
	"sort"
	"strings"
)

type ProjectMember struct {
	Principal string `json:"principal"`
	ID        string `json:"id"`
	Name      string `json:"name"`
	Email     string `json:"email,omitempty"`
	Role      string `json:"role"`
}

// ProjectMembers returns the project's direct user and team grants.
func (s *Store) ProjectMembers(projectID string) []ProjectMember {
	state := s.snapshot()
	members := make([]ProjectMember, 0)
	for _, grant := range state.Grants {
		if grant.ProjectID != projectID {
			continue
		}
		kind, id, _ := strings.Cut(grant.Principal, ":")
		switch kind {
		case "user":
			user := state.Users[id]
			members = append(members, ProjectMember{
				Principal: grant.Principal, ID: id, Name: user.DisplayName,
				Email: user.Email, Role: grant.Role.String(),
			})
		case "team":
			team, ok := state.Teams[id]
			if !ok {
				continue
			}
			role := grant.Role
			if role > RoleEditor {
				role = RoleEditor
			}
			members = append(members, ProjectMember{
				Principal: grant.Principal, ID: id, Name: team.Name, Role: role.String(),
			})
		}
	}
	sort.Slice(members, func(i, j int) bool { return members[i].Principal < members[j].Principal })
	return members
}
