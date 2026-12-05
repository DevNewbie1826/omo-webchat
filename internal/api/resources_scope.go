package api

import (
	"context"

	"github.com/DevNewbie1826/omo-webchat/internal/accounts"
	"github.com/DevNewbie1826/omo-webchat/internal/auth"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
)

func (s *Server) authorizeResourceScope(principal auth.Principal, request accounts.ResourceRequest) bool {
	switch request.Scope {
	case accounts.ScopeUser:
		return true
	case accounts.ScopeGlobal:
		return principal.Admin
	case accounts.ScopeTeam:
		for _, team := range s.identities.TeamsFor(principal.UserID) {
			if team.ID == request.ScopeID {
				return team.OwnerID == principal.UserID || team.Members[principal.UserID] == identity.TeamManager
			}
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
