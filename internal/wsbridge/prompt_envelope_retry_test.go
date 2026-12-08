package wsbridge

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/omorpc"
	"github.com/DevNewbie1826/omo-webchat/internal/omorpc/omorpctest"
	"github.com/DevNewbie1826/omo-webchat/internal/sendqueue"
)

func runChatFlight(t *testing.T, h *inPlaceBridgeHarness, chatID string, run func()) {
	t.Helper()
	done := make(chan struct{})
	h.manager.EnqueueChat(chatID, func() {
		run()
		close(done)
	})
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for chat flight for %s", chatID)
	}
}

func TestReservedPromptDispatchReentrySendsOneEnvelope(t *testing.T) {
	h := newInPlaceBridgeHarness(t, "prompt-reserved-reentry")
	configurePromptIdentity(t, h, "B", true)
	queue := configureSendQueue(t, h)
	conn, frames := h.connect(t)
	writeClient(t, conn, map[string]any{"type": "chat.create", "wsId": "ws-1", "chatId": "prompt-reserved-reentry"})
	frames.next(t, "ready")
	runChatFlight(t, h, "prompt-reserved-reentry", func() {})
	if _, _, err := queue.Append("prompt-reserved-reentry", sendqueue.Item{
		Text: "queued text", RequestID: "reserved-reentry", AuthorID: "u-b",
	}); err != nil {
		t.Fatal(err)
	}

	first, ok, err := h.bridge.beginPromptDispatch("prompt-reserved-reentry")
	if err != nil || !ok {
		t.Fatalf("first begin = (%+v, %v, %v)", first, ok, err)
	}
	sess, ok := h.manager.Get("prompt-reserved-reentry")
	if !ok {
		t.Fatal("attached session disappeared")
	}
	h.daemon.SetPromptScript(h.path,
		map[string]any{"type": omorpctest.EventAgentStart},
		map[string]any{"type": omorpctest.EventAgentSettled, "reason": "end_turn"},
	)
	runChatFlight(t, h, "prompt-reserved-reentry", func() {
		h.bridge.flushHead("prompt-reserved-reentry", sess)
	})
	if !h.daemon.AwaitRequestCount(omorpc.CmdPrompt, 1, 5*time.Second) {
		t.Fatal("reserved prompt did not reach the engine")
	}
	frames.nextMatching(t, "ack", 5*time.Second, func(frame map[string]any) bool {
		return frame["requestId"] == "reserved-reentry" && frame["phase"] == "completed"
	})
	if got := h.daemon.LastRequest(omorpc.CmdPrompt)["message"]; got != "⟦from:B|u-b⟧\nqueued text" {
		t.Fatalf("reserved retry text = %q, want exactly one sender envelope", got)
	}
}

func TestReservedPromptDispatchRestartSendsOneEnvelope(t *testing.T) {
	h := newInPlaceBridgeHarness(t, "prompt-reserved-restart")
	configurePromptIdentity(t, h, "B", true)
	path := filepath.Join(t.TempDir(), "queue-v1.json")
	queue, err := sendqueue.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	h.bridge.cfg.SendQueue = queue
	conn, frames := h.connect(t)
	writeClient(t, conn, map[string]any{"type": "chat.create", "wsId": "ws-1", "chatId": "prompt-reserved-restart"})
	frames.next(t, "ready")
	if _, _, err := queue.Append("prompt-reserved-restart", sendqueue.Item{
		Text: "queued text", RequestID: "reserved-restart", AuthorID: "u-b",
	}); err != nil {
		t.Fatal(err)
	}
	reserved, ok, err := queue.BeginDispatch("prompt-reserved-restart")
	if err != nil || !ok {
		t.Fatalf("reserve before restart = (%v, %v)", ok, err)
	}
	if _, err := queue.SetDispatchText(
		"prompt-reserved-restart",
		reserved.DeliveryID,
		"⟦from:B|u-b⟧\nqueued text",
	); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := h.bridge.beginPromptDispatch("prompt-reserved-restart"); err != nil || !ok {
		t.Fatalf("prepare reserved prompt before restart = (%v, %v)", ok, err)
	}

	restartedQueue, err := sendqueue.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	restarted := restartInPlaceBridge(t, h, restartedQueue)
	configurePromptIdentity(t, restarted, "B", true)
	restarted.daemon.SetPromptScript(restarted.path,
		map[string]any{"type": omorpctest.EventAgentStart},
		map[string]any{"type": omorpctest.EventAgentSettled, "reason": "end_turn"},
	)
	restartConn, restartFrames := restarted.connect(t)
	writeClient(t, restartConn, map[string]any{"type": "chat.create", "wsId": "ws-1", "chatId": "prompt-reserved-restart"})
	restartFrames.next(t, "ready")
	if !h.daemon.AwaitRequestCount(omorpc.CmdPrompt, 1, 5*time.Second) {
		t.Fatal("recovered reserved prompt did not reach the engine")
	}
	if got := h.daemon.LastRequest(omorpc.CmdPrompt)["message"]; got != "⟦from:B|u-b⟧\nqueued text" {
		t.Fatalf("recovered prompt text = %q, want exactly one sender envelope", got)
	}
}

func TestFlushHeadRetriesParkedReservationWithOneEnvelope(t *testing.T) {
	h := newInPlaceBridgeHarness(t, "prompt-parked-reservation")
	configurePromptIdentity(t, h, "B", true)
	queue := configureSendQueue(t, h)
	conn, frames := h.connect(t)
	writeClient(t, conn, map[string]any{"type": "chat.create", "wsId": "ws-1", "chatId": "prompt-parked-reservation"})
	frames.next(t, "ready")
	runChatFlight(t, h, "prompt-parked-reservation", func() {})
	if _, _, err := queue.Append("prompt-parked-reservation", sendqueue.Item{
		Text: "queued text", RequestID: "parked-reservation", AuthorID: "u-b",
	}); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := queue.BeginDispatch("prompt-parked-reservation"); err != nil || !ok {
		t.Fatalf("reserve queued prompt = (%v, %v)", ok, err)
	}
	sess, ok := h.manager.Get("prompt-parked-reservation")
	if !ok {
		t.Fatal("attached session disappeared")
	}
	cancelledContext, cancel := context.WithCancel(t.Context())
	cancel()
	h.bridge.cfg.Context = cancelledContext
	runChatFlight(t, h, "prompt-parked-reservation", func() {
		h.bridge.flushHead("prompt-parked-reservation", sess)
	})
	if dispatch := queue.Snapshot("prompt-parked-reservation").Dispatching; dispatch == nil ||
		dispatch.DispatchState != sendqueue.DispatchReserved || dispatch.Text != "queued text" {
		t.Fatalf("parked reservation = %+v, want reserved raw text after failed checkpoint", dispatch)
	}

	h.bridge.cfg.Context = t.Context()
	h.daemon.SetPromptScript(h.path,
		map[string]any{"type": omorpctest.EventAgentStart},
		map[string]any{"type": omorpctest.EventAgentSettled, "reason": "end_turn"},
	)
	runChatFlight(t, h, "prompt-parked-reservation", func() {
		h.bridge.flushHead("prompt-parked-reservation", sess)
	})
	if !h.daemon.AwaitRequestCount(omorpc.CmdPrompt, 1, 5*time.Second) {
		t.Fatal("retried parked prompt did not reach the engine")
	}
	frames.nextMatching(t, "ack", 5*time.Second, func(frame map[string]any) bool {
		return frame["requestId"] == "parked-reservation" && frame["phase"] == "completed"
	})
	if got := h.daemon.LastRequest(omorpc.CmdPrompt)["message"]; got != "⟦from:B|u-b⟧\nqueued text" {
		t.Fatalf("parked retry text = %q, want exactly one sender envelope", got)
	}
}
