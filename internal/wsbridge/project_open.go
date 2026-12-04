package wsbridge

import "context"

func (c *connection) prepareProjectOpen(ctx context.Context, projectID, chatID string) bool {
	if c.bridge.cfg.PrepareProjectOpen == nil {
		return true
	}
	err := c.bridge.cfg.PrepareProjectOpen(ctx, ProjectOpenRequest{
		ProjectID: projectID, ChatID: chatID, UserID: c.principal.UserID,
	})
	if err == nil {
		return true
	}
	c.bridge.cfg.Logger.Warn("preparing project access for chat", "chat_id", chatID, "error", err)
	code, message := chatPreparationError(err)
	c.sendError(code, message, "", "")
	return false
}
