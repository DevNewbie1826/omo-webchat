package session

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/omorpc"
	"github.com/DevNewbie1826/omo-webchat/internal/omorpc/omorpctest"
)

// engineRoutingHarness stands in for two users' engines (A and B) beside the
// server's legacy engine. Chats whose ID starts with "a" belong to A.
type engineRoutingHarness struct {
	legacy, a, b    *omorpctest.Daemon
	clientA         *omorpc.Client
	clientB         *omorpc.Client
	retiredA        chan struct{}
	manager         *Manager
	resolved        atomic.Int32
	released        atomic.Int32
	resolveFailures map[string]error
}

func newEngineRoutingHarness(t *testing.T) *engineRoutingHarness {
	t.Helper()
	h := &engineRoutingHarness{legacy: newDaemon(t), a: newDaemon(t), b: newDaemon(t), resolveFailures: map[string]error{}, retiredA: make(chan struct{})}
	h.clientA, h.clientB = dial(t, h.a), dial(t, h.b)
	h.manager = NewManager(Config{
		Client:        dial(t, h.legacy),
		Store:         newMemStore(),
		QueueSize:     64,
		RetryAttempts: 3,
		RetryBackoff:  5 * time.Millisecond,
		EngineFor: func(_ context.Context, chatID string) (Engine, error) {
			if err := h.resolveFailures[chatID]; err != nil {
				return Engine{}, err
			}
			h.resolved.Add(1)
			engine := Engine{Client: h.clientB, Release: func() { h.released.Add(1) }}
			if chatID[0] == 'a' {
				engine.Client, engine.Done = h.clientA, h.retiredA
			}
			return engine, nil
		},
	})
	t.Cleanup(func() { _ = h.manager.CloseAll(context.Background()) })
	return h
}

func promptCount(d *omorpctest.Daemon) int { return d.RequestCount(omorpc.CmdPrompt) }

func messageText(t *testing.T, r *recorder) string {
	t.Helper()
	_, frame := r.await(t, FrameMessage)
	payload, _ := frame.Data.(map[string]any)
	message, _ := payload["message"].(map[string]any)
	text, ok := message["content"].(string)
	if !ok {
		t.Fatalf("message frame = %#v", frame.Data)
	}
	return text
}

func scriptedReply(text string) []map[string]any {
	return []map[string]any{
		{"type": omorpctest.EventAgentStart},
		{"type": omorpctest.EventMessage, "message": map[string]any{"role": "assistant", "content": text}},
		{"type": omorpctest.EventAgentSettled, "reason": "end_turn"},
	}
}

func TestEnginePoolRoutingRunsEachChatOnItsOwnersEngine(t *testing.T) {
	h := newEngineRoutingHarness(t)
	h.a.SetDefaultPromptScript(scriptedReply("from A")...)
	h.b.SetDefaultPromptScript(scriptedReply("from B")...)

	recA, recB := newRecorder(64), newRecorder(64)
	sessA, _, _ := acquire(t, h.manager, testChat{id: "a-chat", cwd: t.TempDir()}, recA)
	sessB, _, _ := acquire(t, h.manager, testChat{id: "b-chat", cwd: t.TempDir()}, recB)

	if h.a.OpenCount() != 1 || h.b.OpenCount() != 1 || h.legacy.OpenCount() != 0 {
		t.Fatalf("opens A/B/legacy = %d/%d/%d, want 1/1/0", h.a.OpenCount(), h.b.OpenCount(), h.legacy.OpenCount())
	}
	// Each engine mints its own epoch-local handles, so both chats share one.
	if sessA.RoutingID() != sessB.RoutingID() {
		t.Fatalf("routing ids %q and %q: the collision case is not exercised", sessA.RoutingID(), sessB.RoutingID())
	}
	if h.resolved.Load() != 2 || h.released.Load() != 2 {
		t.Fatalf("resolved/released = %d/%d, want 2/2", h.resolved.Load(), h.released.Load())
	}

	mustOK(t, sessA.SendPrompt(context.Background(), "hello A", nil))
	if got := messageText(t, recA); got != "from A" {
		t.Fatalf("A's chat received %q", got)
	}
	recA.await(t, FrameRunDone)

	mustOK(t, sessB.SendPrompt(context.Background(), "hello B", nil))
	if got := messageText(t, recB); got != "from B" {
		t.Fatalf("B's chat received %q", got)
	}
	recB.await(t, FrameRunDone)

	for _, frame := range recA.drain() {
		if frame.Kind == FrameMessage {
			t.Fatalf("B's reply reached A's chat: %#v", frame.Data)
		}
	}

	// A second socket (B's browser) joins A's chat: its prompt still runs on A.
	recShared := newRecorder(64)
	shared, _, detach := acquire(t, h.manager, testChat{id: "a-chat", cwd: sessA.cwd}, recShared)
	defer detach()
	if shared != sessA {
		t.Fatal("joining A's chat must reuse A's live session")
	}
	mustOK(t, shared.SendPrompt(context.Background(), "B writes in A's chat", nil))
	if got := messageText(t, recShared); got != "from A" {
		t.Fatalf("shared chat received %q", got)
	}
	recShared.await(t, FrameRunDone)
	if promptCount(h.a) != 2 || promptCount(h.b) != 1 || promptCount(h.legacy) != 0 {
		t.Fatalf("prompts A/B/legacy = %d/%d/%d, want 2/1/0", promptCount(h.a), promptCount(h.b), promptCount(h.legacy))
	}
}

func TestEnginePoolRoutingProviderLossStaysWithItsEngine(t *testing.T) {
	h := newEngineRoutingHarness(t)
	h.a.SetDefaultPromptScript(map[string]any{"type": omorpctest.EventAgentStart})
	h.b.SetDefaultPromptScript(scriptedReply("still here")...)

	recA, recB := newRecorder(256), newRecorder(256)
	sessA, _, _ := acquire(t, h.manager, testChat{id: "a-chat", cwd: t.TempDir()}, recA)
	sessB, _, _ := acquire(t, h.manager, testChat{id: "b-chat", cwd: t.TempDir()}, recB)
	mustOK(t, sessA.SendPrompt(context.Background(), "long run", nil))
	recA.await(t, FrameRunStarted)

	h.a.Stop()
	recA.awaitError(t, "provider_disconnected")

	mustOK(t, sessB.SendPrompt(context.Background(), "keep going", nil))
	if got := messageText(t, recB); got != "still here" {
		t.Fatalf("B's chat received %q", got)
	}
	recB.await(t, FrameRunDone)
	for _, frame := range recB.drain() {
		if frame.Kind == FrameError {
			t.Fatalf("A's provider loss reached B's chat: %#v", frame.Data)
		}
	}
	if sessB.Resumable() {
		t.Fatal("B's session must stay live")
	}
}

func TestEnginePoolRoutingRetiredEngineDisconnectsOnlyItsChats(t *testing.T) {
	h := newEngineRoutingHarness(t)
	h.b.SetDefaultPromptScript(scriptedReply("still here")...)
	recA, recB := newRecorder(64), newRecorder(64)
	acquire(t, h.manager, testChat{id: "a-chat", cwd: t.TempDir()}, recA)
	sessB, _, _ := acquire(t, h.manager, testChat{id: "b-chat", cwd: t.TempDir()}, recB)

	close(h.retiredA)
	recA.awaitError(t, "provider_disconnected")
	mustOK(t, sessB.SendPrompt(context.Background(), "keep going", nil))
	if got := messageText(t, recB); got != "still here" {
		t.Fatalf("B's chat received %q", got)
	}
	for _, frame := range recB.drain() {
		if frame.Kind == FrameError {
			t.Fatalf("retiring A's engine reached B's chat: %#v", frame.Data)
		}
	}
}

func TestEnginePoolRoutingSurfacesResolverFailure(t *testing.T) {
	h := newEngineRoutingHarness(t)
	capacity := errors.New("every engine is busy")
	h.resolveFailures["a-chat"] = capacity

	_, _, _, err := h.manager.Acquire(context.Background(), testChat{id: "a-chat", cwd: t.TempDir()}, newRecorder(8))
	if !errors.Is(err, capacity) {
		t.Fatalf("Acquire error = %v, want the resolver's error", err)
	}
	if h.a.OpenCount() != 0 || h.legacy.OpenCount() != 0 {
		t.Fatalf("opens A/legacy = %d/%d after a failed resolution", h.a.OpenCount(), h.legacy.OpenCount())
	}
}

func TestEngineIdleCountsAttachedChatsRunningTurnsTasksAndBacklog(t *testing.T) {
	h := newEngineRoutingHarness(t)
	h.a.SetDefaultPromptScript(map[string]any{"type": omorpctest.EventAgentStart})
	noBacklog := func(string) bool { return false }

	rec := newRecorder(64)
	sess, _, detach := acquire(t, h.manager, testChat{id: "a-chat", cwd: t.TempDir()}, rec)
	if !h.manager.EngineActive(h.clientA, noBacklog) {
		t.Fatal("an attached chat must keep its engine active")
	}
	if h.manager.EngineActive(h.clientB, noBacklog) {
		t.Fatal("an engine without chats must be idle")
	}
	detach()
	if h.manager.EngineActive(h.clientA, noBacklog) {
		t.Fatal("a detached idle chat must not keep its engine active")
	}
	if !h.manager.EngineActive(h.clientA, func(chatID string) bool { return chatID == "a-chat" }) {
		t.Fatal("queued sends for a chat on the engine must keep it active")
	}

	h.a.EmitSession(sess.SessionFile(), map[string]any{
		"type": "extension_event", "name": "omo.task.updated",
		"data": map[string]any{"tasks": []any{map[string]any{"task_id": "child-1", "status": "running"}}},
	})
	awaitEngineActive(t, h.manager, h.clientA, noBacklog)
	h.a.EmitSession(sess.SessionFile(), map[string]any{
		"type": "extension_event", "name": "omo.task.updated",
		"data": map[string]any{"tasks": []any{map[string]any{"task_id": "child-1", "status": "completed"}}},
	})
	awaitEngineIdle(t, h.manager, h.clientA, noBacklog)

	rec2 := newRecorder(64)
	sess2, _, detach2 := acquire(t, h.manager, testChat{id: "a-chat", cwd: sess.cwd}, rec2)
	mustOK(t, sess2.SendPrompt(context.Background(), "long run", nil))
	rec2.await(t, FrameRunStarted)
	detach2()
	if !h.manager.EngineActive(h.clientA, noBacklog) {
		t.Fatal("a running turn must keep its engine active without subscribers")
	}
}

// awaitEngineActive waits for an engine event to land; ingestion is
// asynchronous, so the change is observed through the activity feed.
func awaitEngineActive(t *testing.T, m *Manager, client *omorpc.Client, backlog func(string) bool) {
	t.Helper()
	awaitEngineState(t, m, client, backlog, true)
}

func awaitEngineIdle(t *testing.T, m *Manager, client *omorpc.Client, backlog func(string) bool) {
	t.Helper()
	awaitEngineState(t, m, client, backlog, false)
}

func awaitEngineState(t *testing.T, m *Manager, client *omorpc.Client, backlog func(string) bool, want bool) {
	t.Helper()
	changed := make(chan struct{}, 1)
	_, unsubscribe := m.SubscribeActivity(true, nil, func(Summary) bool { return true }, func(Summary, bool) {
		select {
		case changed <- struct{}{}:
		default:
		}
	})
	defer unsubscribe()
	deadline := time.After(testTimeout)
	for m.EngineActive(client, backlog) != want {
		select {
		case <-changed:
		case <-deadline:
			t.Fatalf("engine active never became %v", want)
		}
	}
}
