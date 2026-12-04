package api

import (
	"errors"
	"fmt"
	"path/filepath"

	"github.com/DevNewbie1826/omo-webchat/internal/cursorstore"
	"github.com/DevNewbie1826/omo-webchat/internal/engines"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/omorpc"
)

func (s *Server) agentDirForChat(chat cursorstore.Chat) (string, error) {
	if s.cfg.MultiUser && s.enginePool != nil {
		return s.enginePool.AgentDirFor(chat)
	}
	fallback := ""
	if !s.cfg.MultiUser {
		fallback = omorpc.CodingAgentDir()
	}
	return (engines.AgentDirResolver{MultiUser: s.cfg.MultiUser, Fallback: fallback, UserAgentDir: func(userID string) (string, error) {
		if s.identities == nil {
			return "", errors.New("identity store is unavailable")
		}
		account, ok := s.identities.Account(userID)
		if !ok || !account.Provisioned || account.Locked {
			return "", fmt.Errorf("engine account for %q is unavailable", userID)
		}
		return filepath.Join(account.Home, ".omo", "agent"), nil
	}}).AgentDirFor(chat)
}

func (s *Server) agentDirForUser(userID string) (string, error) {
	return s.agentDirForChat(cursorstore.Chat{CreatedBy: userID})
}

func (s *Server) workspaceHistoryAgentDirs(projectID string) ([]string, error) {
	if !s.cfg.MultiUser {
		agentDir, err := s.agentDirForChat(cursorstore.Chat{})
		if err != nil {
			return nil, err
		}
		return []string{agentDir}, nil
	}
	if s.identities == nil || s.authorizer == nil {
		return nil, errors.New("project identity resolver is unavailable")
	}
	dirs := make([]string, 0)
	for _, user := range s.identities.Users() {
		role := s.authorizer.ProjectRole(user.ID, projectID)
		if role != identity.RoleOwner && role != identity.RoleEditor {
			continue
		}
		account, ok := s.identities.Account(user.ID)
		if !ok || !account.Provisioned || account.Locked {
			continue
		}
		agentDir, err := s.agentDirForChat(cursorstore.Chat{CreatedBy: user.ID})
		if err != nil {
			return nil, err
		}
		dirs = append(dirs, agentDir)
	}
	return dirs, nil
}
