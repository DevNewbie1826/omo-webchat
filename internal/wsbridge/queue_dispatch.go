package wsbridge

import (
	"context"
	"errors"

	"github.com/DevNewbie1826/omo-webchat/internal/omorpc"
	"github.com/DevNewbie1826/omo-webchat/internal/sendqueue"
	"github.com/DevNewbie1826/omo-webchat/internal/session"
)

func (h *Handler) flushHead(chatID string, sess *session.Session) {
	if _, inFlight := h.dispatching.Load(chatID); inFlight {
		return
	}
	if current, ok := h.cfg.Manager.Get(chatID); ok {
		sess = current
	}
	dispatch := h.cfg.SendQueue.Snapshot(chatID).Dispatching
	if run := sess.RunSnapshot(); run.Streaming || run.Compacting {
		// Positive history may retire an attempted delivery even during its
		// run, but no new/reserved delivery may start until settlement.
		if dispatch == nil || dispatch.DispatchState != sendqueue.DispatchAttempted {
			return
		}
	}
	wasDispatching := dispatch != nil
	item, ok, err := h.beginPromptDispatch(chatID)
	if err != nil {
		h.cfg.Logger.Error("beginning send queue dispatch", "chat_id", chatID, "error", err)
		return
	}
	if !ok {
		return
	}
	h.dispatching.Store(chatID, item.DeliveryID)
	park := func(err error) {
		h.dispatching.CompareAndDelete(chatID, item.DeliveryID)
		if err != nil {
			h.cfg.Logger.Warn("reconciling send queue dispatch", "chat_id", chatID, "item_id", item.ID, "error", err)
		}
		h.publishDispatchUncertain(chatID, item)
	}
	if wasDispatching {
		switch item.DispatchState {
		case sendqueue.DispatchAttempted:
			reconcileCtx, cancel := context.WithTimeout(h.cfg.Context, h.cfg.HistoryTimeout)
			accepted, reconcileErr := sess.DurableUserMessageAfter(reconcileCtx, item.HistoryCursor, item.Text)
			cancel()
			if reconcileErr != nil {
				park(reconcileErr)
				return
			}
			if accepted {
				if _, completeErr := h.cfg.SendQueue.CompleteDispatch(chatID, item.DeliveryID); completeErr != nil {
					park(completeErr)
					return
				}
				h.dispatching.CompareAndDelete(chatID, item.DeliveryID)
				h.publishQueue(chatID, sess)
				sess.CompleteDetachedSend(item.RequestID, nil)
				h.scheduleIdleDrain(chatID, sess)
				return
			}
			// A written request can still apply on the dead epoch. Absence
			// from history is not rejection; keep its ledger admission and
			// durable dispatch parked until positive settlement evidence.
			park(nil)
			return
		case sendqueue.DispatchReserved:
			// The durable reservation proves no provider call began.
		default:
			// Records written before the reservation/attempt boundary existed
			// are ambiguous and cannot be retried automatically.
			park(nil)
			return
		}
	}
	if item.DispatchState == sendqueue.DispatchReserved {
		checkpointCtx, cancel := context.WithTimeout(h.cfg.Context, h.cfg.HistoryTimeout)
		cursor, checkpointErr := sess.DurableHistoryLeaf(checkpointCtx)
		cancel()
		if checkpointErr != nil {
			park(checkpointErr)
			return
		}
		if _, dispatchTextErr := h.cfg.SendQueue.SetDispatchText(chatID, item.DeliveryID, item.Text); dispatchTextErr != nil {
			park(dispatchTextErr)
			return
		}
		if _, markErr := h.cfg.SendQueue.MarkDispatchAttempted(chatID, item.DeliveryID, cursor); markErr != nil {
			park(markErr)
			return
		}
		item.DispatchState = sendqueue.DispatchAttempted
		item.HistoryCursor = cursor
	}
	var retryToken session.DetachedSendRetryToken
	if wasDispatching {
		if token, prepared := sess.PrepareDetachedSendRetry(item.RequestID, false); prepared {
			retryToken = token
			defer sess.RetireDetachedSendRetry(retryToken)
		}
	}
	complete := func(completionErr error) {
		if completionErr == nil {
			_, completeErr := h.cfg.SendQueue.CompleteDispatch(chatID, item.DeliveryID)
			if completeErr != nil {
				h.cfg.Logger.Error("completing send queue dispatch", "chat_id", chatID, "item_id", item.ID, "error", completeErr)
				h.publishDispatchUncertain(chatID, item)
			} else {
				h.dispatching.CompareAndDelete(chatID, item.DeliveryID)
				h.publishQueue(chatID, sess)
				h.scheduleIdleDrain(chatID, sess)
			}
			sess.CompleteDetachedSend(item.RequestID, nil)
			return
		}
		if deliveryUncertain(completionErr) {
			h.dispatching.CompareAndDelete(chatID, item.DeliveryID)
			h.publishDispatchUncertain(chatID, item)
			return
		}
		_, restoreErr := h.cfg.SendQueue.RestoreDispatch(chatID, item.DeliveryID)
		h.dispatching.CompareAndDelete(chatID, item.DeliveryID)
		if restoreErr != nil {
			h.cfg.Logger.Error("restoring rejected send queue dispatch", "chat_id", chatID, "item_id", item.ID, "error", restoreErr)
		} else {
			h.publishQueue(chatID, sess)
		}
		h.publishChatFrame(chatID, sessionErrorFrame(completionErr, "chat.send", item.RequestID, chatID))
	}
	err = sess.SendPromptDetachedWithRequestIDAndCompletion(h.cfg.Context, item.Text, item.Images, item.RequestID, complete)
	if err != nil {
		defer h.dispatching.CompareAndDelete(chatID, item.DeliveryID)
		if deliveryUncertain(err) {
			h.publishDispatchUncertain(chatID, item)
			return
		}
		if _, restoreErr := h.cfg.SendQueue.RestoreDispatch(chatID, item.DeliveryID); restoreErr != nil {
			h.cfg.Logger.Error("restoring send queue dispatch", "chat_id", chatID, "item_id", item.ID, "error", restoreErr)
		} else {
			h.publishQueue(chatID, sess)
		}
		h.publishChatFrame(chatID, sessionErrorFrame(err, "chat.send", item.RequestID, chatID))
		return
	}
	h.publishQueue(chatID, sess)
}

func deliveryUncertain(err error) bool {
	if errors.Is(err, session.ErrSendOutcomeUnknown) ||
		errors.Is(err, omorpc.ErrDisconnected) || errors.Is(err, omorpc.ErrWrittenUnanswered) {
		return true
	}
	var stable *omorpc.StableError
	return !errors.As(err, &stable) && (errors.Is(err, session.ErrSessionResumable) || errors.Is(err, session.ErrSessionClosed))
}

func (h *Handler) publishDispatchUncertain(chatID string, item sendqueue.Item) {
	h.cfg.Manager.PublishNotice(chatID, map[string]any{
		"kind":      "queue_delivery_uncertain",
		"itemId":    item.ID,
		"requestId": item.RequestID,
	})
}

func (h *Handler) publishChatFrame(chatID string, frame any) {
	h.conns.Range(func(_, value any) bool {
		conn := value.(*connection)
		_, bound, generation, current := conn.bindingSnapshot()
		if bound == chatID && current != nil {
			_ = conn.writeIfCurrent(queryBinding{chatID: bound, generation: generation, session: current}, frame)
		}
		return true
	})
}
