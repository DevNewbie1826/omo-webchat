package accounts

import (
	"context"
	"fmt"
	"slices"

	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

func (l *ProjectLifecycle) TeamMembersChanged(teamID string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.syncTeam(l.cfg.Context, teamID, false); err != nil {
		l.cfg.Manager.logger.Error("synchronizing team group members", "team_id", teamID, "err", err)
	}
}

func (l *ProjectLifecycle) syncTeam(ctx context.Context, teamID string, startup bool) error {
	team, ok := l.cfg.Manager.identities.Team(teamID)
	if !ok {
		return nil
	}
	group, err := l.cfg.Manager.EnsureTeamGroup(ctx, teamID)
	if err != nil {
		return err
	}
	userIDs := make([]string, 0, len(team.Members)+1)
	userIDs = append(userIDs, team.OwnerID)
	for userID := range team.Members {
		userIDs = append(userIDs, userID)
	}
	usernames := make([]string, 0, len(userIDs))
	current := make(map[string]struct{}, len(userIDs))
	for _, userID := range userIDs {
		if userID == "local" {
			continue
		}
		user, ok := l.cfg.Manager.identities.User(userID)
		if !ok || user.Disabled {
			continue
		}
		account, err := l.cfg.Manager.Provision(ctx, userID)
		if err != nil {
			return fmt.Errorf("provision team member %s: %w", userID, err)
		}
		if err := l.cfg.Manager.ensureAccountACLs(ctx, account); err != nil {
			return err
		}
		usernames = append(usernames, account.Username)
		current[userID] = struct{}{}
	}
	slices.Sort(usernames)
	if err := l.cfg.Manager.supervisor.SetGroupMembers(ctx, privproto.SetGroupMembersArgs{
		Group: group.Name, Usernames: usernames,
	}); err != nil {
		return provisioningError("set team group members "+teamID, err)
	}
	projectIDs := l.cfg.Manager.identities.TeamProjectIDs(teamID)
	lostProjectAccess := make(map[string]struct{})
	for _, projectID := range projectIDs {
		effective := l.cfg.Manager.identities.ProjectEditorUsers(projectID)
		for userID := range l.members[projectID] {
			if !slices.Contains(effective, userID) {
				lostProjectAccess[userID] = struct{}{}
			}
		}
	}
	for _, projectID := range projectIDs {
		l.syncProjectFromCurrent(ctx, projectID)
	}
	prior := l.teamMembers[teamID]
	for userID := range prior {
		if _, retained := current[userID]; retained {
			continue
		}
		_, projectRestarted := lostProjectAccess[userID]
		if !startup && !projectRestarted && l.cfg.RestartLost != nil {
			if err := l.cfg.RestartLost(ctx, userID); err != nil {
				return fmt.Errorf("restart engine after team access loss for %s: %w", userID, err)
			}
		}
	}
	if !startup {
		for userID := range current {
			if _, existed := prior[userID]; existed {
				continue
			}
			for _, projectID := range projectIDs {
				if !slices.Contains(l.cfg.Manager.identities.ProjectEditorUsers(projectID), userID) {
					continue
				}
				if l.pending[projectID] == nil {
					l.pending[projectID] = make(map[string]struct{})
				}
				l.pending[projectID][userID] = struct{}{}
			}
		}
	}
	l.teamMembers[teamID] = current
	return nil
}
