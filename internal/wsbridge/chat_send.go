package wsbridge

import (
	"context"
	"errors"
	"strings"

	"github.com/DevNewbie1826/omo-webchat/internal/sendqueue"
	"github.com/DevNewbie1826/omo-webchat/internal/session"
	"github.com/DevNewbie1826/omo-webchat/internal/wscontract"
)

func (c *connection) handleChatSend(ctx context.Context, workspaceID, chatID string, generation uint64, f *wscontract.ChatSendFrame) {
	op := &chatSendOperation{
		bridge: c.bridge, conn: c, workspaceID: workspaceID, chatID: chatID,
		bindingGeneration: generation, kind: string(f.Run.Kind), message: f.Run.Message, requestID: deref(f.RequestID),
	}
	authorID := c.principal.UserID
	op.message = strings.ReplaceAll(op.message, "⟦from:", "[from:")
	op.images = make([]map[string]string, len(f.Run.Images))
	for i, image := range f.Run.Images {
		op.images[i] = map[string]string{"type": "image", "data": image.Data, "mimeType": image.MimeType}
	}
	if op.kind != "prompt" && op.kind != "steer" && op.kind != "follow_up" && op.kind != "followUp" {
		c.sendError("bad_frame", "unknown run kind", "chat.send", op.requestID)
		return
	}

	release, err := c.bridge.cfg.Manager.EnterChat(ctx, op.chatID)
	if err != nil {
		if op.bindingCurrent() {
			c.sendSessionError(err, "chat.send", op.requestID)
		}
		return
	}
	// A recovery ahead of this send in the per-chat FIFO may have replaced the
	// provider route without changing the logical socket binding. Refresh the
	// route while revalidating the captured binding generation.
	sess, current := c.sessionForBinding(op.chatID, op.bindingGeneration)
	if !current {
		release()
		return
	}
	run := sess.RunSnapshot()
	backlog := c.bridge.cfg.SendQueue != nil && c.bridge.cfg.SendQueue.HasBacklog(op.chatID)
	if op.kind != "steer" && (run.Streaming || run.Compacting || backlog) && c.bridge.cfg.SendQueue != nil {
		if prior, duplicate := sess.SendOperationResult(op.requestID); duplicate {
			release()
			if prior != nil {
				c.sendSessionError(prior, "chat.send", op.requestID)
			} else {
				c.sendAck("chat.send", op.requestID)
			}
			return
		}
		_, _, err := c.bridge.cfg.SendQueue.Append(op.chatID, sendqueue.Item{
			Text: op.message, Images: op.images, RequestID: op.requestID, AuthorID: authorID,
		})
		if err != nil {
			release()
			c.sendError("persist_failed", err.Error(), "chat.send", op.requestID)
			return
		}
		release()
		c.sendAck("chat.send", op.requestID)
		c.bridge.publishQueue(op.chatID, sess)
		if backlog && !run.Streaming && !run.Compacting {
			c.bridge.scheduleIdleDrain(op.chatID, sess)
		}
		return
	}
	if promptAuthor := c.bridge.cfg.PromptAuthor; promptAuthor != nil {
		if user, memberCount, ok := promptAuthor(authorID, workspaceID); ok {
			op.message = promptEnvelope(op.message, user, memberCount)
		}
	}
	err = op.send(ctx, sess, func(completionErr error) {
		if errors.Is(completionErr, session.ErrSendOutcomeUnknown) {
			// The frame was written and the outcome was lost with the transport
			// epoch: the provider may still apply the original request, so an
			// automatic resend could duplicate the prompt. Withhold the outcome —
			// the operation stays admitted in the request-ID ledger, and an
			// explicit client replay with the same request ID deduplicates
			// against it instead of reaching the provider again.
			return
		}
		if isResumableSendError(completionErr) {
			op.enqueueRecovery(sess, true, completionErr)
			return
		}
		sess.CompleteDetachedSend(op.requestID, completionErr)
	})
	if isResumableSendError(err) {
		op.enqueueRecovery(sess, false, err)
		release()
		return
	}
	release()
	if err != nil {
		if op.bindingCurrent() {
			c.sendSessionError(err, "chat.send", op.requestID)
		}
	} else if op.requestID != "" && op.bindingCurrent() {
		c.sendAck("chat.send", op.requestID)
	}
}
