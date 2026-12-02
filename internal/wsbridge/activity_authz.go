package wsbridge

import (
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/session"
)

func (c *connection) activityVisible(summary session.Summary) bool {
	if c.bridge.cfg.Store == nil {
		return false
	}
	workspaceID := ""
	if chat, err := c.bridge.cfg.Store.GetChat(summary.ChatID); err == nil {
		workspaceID = chat.WorkspaceID
	}
	if workspaceID == "" {
		return c.principal.Admin && c.role("") >= identity.RoleFollower
	}
	return c.role(workspaceID) >= identity.RoleFollower
}
