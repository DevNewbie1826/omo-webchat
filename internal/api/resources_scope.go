package api

import (
	"context"

	"github.com/DevNewbie1826/omo-webchat/internal/accounts"
	"github.com/DevNewbie1826/omo-webchat/internal/auth"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
)

func (s *Server) authorizeResourceScope(principal auth.Principal, request accounts.ResourceRequest, readOnly bool) bool {
	switch request.Scope {
	case accounts.ScopeUser:
		return true
	case accounts.ScopeGlobal:
		return readOnly || principal.Admin
	case accounts.ScopeTeam:
		for _, team := range s.identities.TeamsFor(principal.UserID) {
			if team.ID != request.ScopeID {
				continue
			}
			if team.OwnerID == principal.UserID {
				return true
			}
			role, member := team.Members[principal.UserID]
			return member && (readOnly || role == identity.TeamManager)
		}
	}
	return false
}

func (s *Server) recomposeAllUserSettings(ctx context.Context) error {
	if s.resources == nil {
		return nil
	}
	users, err := s.resources.RecomposeAll(ctx)
	if err != nil {
		return err
	}
	for _, userID := range users {
		if s.resourceRestarter == nil {
			continue
		}
		if _, _, err := s.resourceRestarter.RequestRestart(ctx, userID); err != nil {
			return err
		}
	}
	return nil
}
