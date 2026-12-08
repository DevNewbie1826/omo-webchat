package api

import (
	"context"

	"github.com/DevNewbie1826/omo-webchat/internal/cursorstore"
	"github.com/DevNewbie1826/omo-webchat/internal/wsbridge"
)

func (s *Server) prepareProjectChatOpen(ctx context.Context, request wsbridge.ProjectOpenRequest) error {
	if !s.projectReady(request.ProjectID) {
		return wsbridge.ErrProjectProvisioning
	}
	chat, err := s.cursors.GetChat(request.ChatID)
	if err != nil || chat.WorkspaceID != request.ProjectID {
		return cursorstore.ErrNotFound
	}
	ready, err := s.projectLifecycle.BeforeOpen(ctx, request.ProjectID, request.UserID)
	if err != nil {
		return err
	}
	if !ready {
		return wsbridge.ErrEngineRestartRequired
	}
	return nil
}
