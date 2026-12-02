package wsbridge

import (
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/sendqueue"
)

func (h *Handler) beginPromptDispatch(chatID string) (sendqueue.Item, bool, error) {
	chat, err := h.cfg.Store.GetChat(chatID)
	if err != nil {
		return sendqueue.Item{}, false, err
	}
	item, ok, err := h.cfg.SendQueue.BeginDispatch(chatID)
	if err != nil || !ok {
		return item, ok, err
	}
	if item.DispatchState == sendqueue.DispatchAttempted {
		if item.DispatchText != "" {
			item.Text = item.DispatchText
		}
		return item, true, nil
	}
	user := identity.User{}
	memberCount := 0
	if promptAuthor := h.cfg.PromptAuthor; promptAuthor != nil {
		if currentUser, currentMemberCount, found := promptAuthor(item.AuthorID, chat.WorkspaceID); found {
			user = currentUser
			memberCount = currentMemberCount
		}
	}
	item.Text = promptEnvelope(item.Text, user, memberCount)
	return item, true, nil
}
