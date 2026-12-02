package wsbridge

import (
	"github.com/DevNewbie1826/omo-webchat/internal/session"
	"github.com/DevNewbie1826/omo-webchat/internal/wscontract"
)

func (h *Handler) queueFrame(chatID string, sess *session.Session) wscontract.QueueFrame {
	frame := wscontract.QueueFrame{Type: "queue", SessionID: chatID, Items: []wscontract.QueueItem{}, Engine: wscontract.QueueEngine{Ordered: []wscontract.QueueEngineOrderedItem{}}}
	if h.cfg.SendQueue != nil {
		snapshot := h.cfg.SendQueue.Snapshot(chatID)
		frame.Revision = snapshot.Revision
		frame.Items = make([]wscontract.QueueItem, len(snapshot.Items))
		for i, item := range snapshot.Items {
			frame.Items[i] = wscontract.QueueItem{ID: item.ID, Text: item.Text, HasImage: item.HasImage, CreatedAt: item.CreatedAt}
			if item.AuthorID != "" {
				authorID := item.AuthorID
				frame.Items[i].AuthorID = &authorID
			}
			if item.RequestID != "" {
				requestID := item.RequestID
				frame.Items[i].RequestID = &requestID
			}
		}
	}
	if sess != nil {
		engine := sess.EngineQueueSnapshot()
		frame.Engine.PendingMessageCount = int64(engine.PendingMessageCount)
		frame.Engine.Ordered = make([]wscontract.QueueEngineOrderedItem, len(engine.Ordered))
		for i, item := range engine.Ordered {
			mode := item.Mode
			if mode == "follow_up" {
				mode = "followUp"
			}
			frame.Engine.Ordered[i] = wscontract.QueueEngineOrderedItem{Text: item.Text, Mode: mode}
		}
	}
	return frame
}
