package wsbridge

import (
	"context"

	"github.com/DevNewbie1826/omo-webchat/internal/auth"
	"github.com/DevNewbie1826/omo-webchat/internal/wscontract"
)

// ProviderPromptAnswer carries a user's answer and the identity of the
// authenticated connection that supplied it.
type ProviderPromptAnswer struct {
	Principal auth.Principal
	RequestID string
	Value     string
}

// BroadcastProviderFrame sends a provider prompt or login result only to
// sockets authenticated as userID.
func (h *Handler) BroadcastProviderFrame(userID string, frame wscontract.ServerFrame) {
	if userID == "" {
		return
	}
	h.conns.Range(func(_, value any) bool {
		conn := value.(*connection)
		if conn.principal.UserID == userID {
			_ = conn.write(frame)
		}
		return true
	})
}

func (c *connection) answerProviderPrompt(ctx context.Context, frame *wscontract.ProviderAnswerFrame) {
	answer := c.bridge.cfg.ProviderAnswer
	if answer == nil || answer(ctx, ProviderPromptAnswer{
		Principal: c.principal,
		RequestID: frame.RequestID,
		Value:     frame.Value,
	}) != nil {
		c.sendError("forbidden", "provider answer was refused", "", frame.RequestID)
	}
}
