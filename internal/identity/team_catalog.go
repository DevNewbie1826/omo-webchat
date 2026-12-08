package identity

import (
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"
)

type TeamMemberInfo struct {
	ID          string   `json:"id"`
	DisplayName string   `json:"displayName"`
	Email       string   `json:"email,omitempty"`
	Role        TeamRole `json:"role"`
}

// CreateTeam creates a team owned and managed by the authenticated user.
func (s *Store) CreateTeam(actorID, name string) (Team, error) {
	name = strings.TrimSpace(name)
	if actorID == "" || name == "" || !utf8.ValidString(name) || utf8.RuneCountInString(name) > 100 {
		return Team{}, ErrInvalid
	}
	id, err := NewTeamID()
	if err != nil {
		return Team{}, fmt.Errorf("create team ID: %w", err)
	}
	team := Team{ID: id, Name: name, OwnerID: actorID, Members: map[string]TeamRole{}}
	change := Change{UserIDs: []string{actorID}, Kind: "team"}
	if err := s.put(&change, func(state *diskState) error {
		actor, ok := state.Users[actorID]
		if !ok || actor.Disabled {
			return ErrForbidden
		}
		state.Teams[team.ID] = team
		return nil
	}); err != nil {
		return Team{}, err
	}
	return cloneTeam(team), nil
}

// TeamsFor returns all teams to admins and only joined teams to other users.
func (s *Store) TeamsFor(userID string) []Team {
	state := s.snapshot()
	user, ok := state.Users[userID]
	if !ok || user.Disabled {
		return []Team{}
	}
	teams := make([]Team, 0)
	for _, team := range state.Teams {
		if user.Admin || team.OwnerID == userID || teamHasMember(team, userID) {
			teams = append(teams, cloneTeam(team))
		}
	}
	sort.Slice(teams, func(i, j int) bool { return teams[i].ID < teams[j].ID })
	return teams
}

// TeamMembers returns team members only to team members and admins.
func (s *Store) TeamMembers(teamID, actorID string) ([]TeamMemberInfo, error) {
	state := s.snapshot()
	team, ok := state.Teams[teamID]
	if !ok {
		return nil, ErrTeamNotFound
	}
	actor, ok := state.Users[actorID]
	if !ok || actor.Disabled {
		return nil, ErrTeamNotFound
	}
	if !actor.Admin && actorID != team.OwnerID && !teamHasMember(team, actorID) {
		return nil, ErrTeamNotFound
	}
	members := make([]TeamMemberInfo, 0, len(team.Members)+1)
	owner := state.Users[team.OwnerID]
	members = append(members, TeamMemberInfo{ID: owner.ID, DisplayName: owner.DisplayName, Email: owner.Email, Role: TeamManager})
	for userID, role := range team.Members {
		user := state.Users[userID]
		if user.Disabled {
			continue
		}
		members = append(members, TeamMemberInfo{ID: user.ID, DisplayName: user.DisplayName, Email: user.Email, Role: role})
	}
	sort.Slice(members, func(i, j int) bool { return members[i].ID < members[j].ID })
	return members, nil
}

// RenameTeam and DeleteTeam both recheck owner/admin authority in the store lock.
func (s *Store) RenameTeam(actorID, teamID, name string) (string, error) {
	name = strings.TrimSpace(name)
	if actorID == "" || teamID == "" || name == "" || !utf8.ValidString(name) || utf8.RuneCountInString(name) > 100 {
		return "", ErrInvalid
	}
	change := Change{Kind: "team"}
	if err := s.put(&change, func(state *diskState) error {
		team, ok := state.Teams[teamID]
		if !ok {
			return ErrTeamNotFound
		}
		if !teamOwnerOrAdmin(*state, actorID, team) {
			return ErrForbidden
		}
		team.Name = name
		state.Teams[teamID] = team
		change.UserIDs = teamUserIDs(team)
		return nil
	}); err != nil {
		return "", err
	}
	return name, nil
}

func (s *Store) DeleteTeam(actorID, teamID string) error {
	if actorID == "" || teamID == "" {
		return ErrInvalid
	}
	change := Change{Kind: "team"}
	return s.put(&change, func(state *diskState) error {
		team, ok := state.Teams[teamID]
		if !ok {
			return ErrTeamNotFound
		}
		if !teamOwnerOrAdmin(*state, actorID, team) {
			return ErrForbidden
		}
		change.UserIDs = teamUserIDs(team)
		for key, grant := range state.Grants {
			if grant.Principal == "team:"+teamID {
				change.ProjectIDs = append(change.ProjectIDs, grant.ProjectID)
				delete(state.Grants, key)
			}
		}
		sort.Strings(change.ProjectIDs)
		for id, invite := range state.Invites {
			if invite.TargetKind == InviteKindTeam && invite.TargetID == teamID && invite.Status == InvitePending {
				invite.Status = InviteRevoked
				state.Invites[id] = invite
			}
		}
		delete(state.Teams, teamID)
		return nil
	})
}
