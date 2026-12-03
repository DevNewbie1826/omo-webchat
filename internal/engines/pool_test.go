package engines

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/accounts"
	"github.com/DevNewbie1826/omo-webchat/internal/cursorstore"
	"github.com/DevNewbie1826/omo-webchat/internal/omorpc"
)

func TestEnginePoolRoutingStartsOneEnginePerUserUnderConcurrentGet(t *testing.T) {
	h := newPoolHarness(t, 4)
	h.launcher.gate = make(chan struct{})
	waiting := make(chan string, 16)
	h.pool.onWait = func(userID string) { waiting <- userID }

	const callers = 8
	results := make(chan *Engine, callers)
	failures := make(chan error, callers)
	for range callers {
		go func() {
			engine, err := h.pool.Get(context.Background(), "alice")
			if err != nil {
				failures <- err
				return
			}
			results <- engine
		}()
	}
	<-h.launcher.entered
	for range callers - 1 {
		select {
		case <-waiting:
		case <-time.After(testTimeout):
			t.Fatal("concurrent Get never joined the in-flight start")
		}
	}
	close(h.launcher.gate)

	var first *Engine
	for range callers {
		select {
		case engine := <-results:
			if first == nil {
				first = engine
			}
			if engine != first {
				t.Fatal("concurrent Get returned different engines")
			}
		case err := <-failures:
			t.Fatal(err)
		case <-time.After(testTimeout):
			t.Fatal("Get never returned")
		}
	}
	if spawns := h.launcher.spawns["omo-u-alice"]; spawns != 1 {
		t.Fatalf("spawns = %d, want 1", spawns)
	}
}

func TestEngineCapacityStopsLeastRecentlyUsedIdleEngine(t *testing.T) {
	h := newPoolHarness(t, 2)
	alice := h.get(t, "alice")
	bob := h.get(t, "bob")
	h.get(t, "alice")

	carol := h.get(t, "carol")
	if got := h.launcher.stopped(); len(got) != 1 || got[0] != "omo-u-bob" {
		t.Fatalf("stopped = %v, want the least recently used idle engine (bob)", got)
	}
	if !retired(bob) || retired(alice) || retired(carol) {
		t.Fatalf("retired alice/bob/carol = %v/%v/%v, want false/true/false", retired(alice), retired(bob), retired(carol))
	}
}

func TestEngineCapacityReturnsErrCapacityWhenEveryEngineIsBusy(t *testing.T) {
	h := newPoolHarness(t, 2)
	h.get(t, "alice")
	h.get(t, "bob")
	h.setActive("alice", true)
	h.setActive("bob", true)

	if _, err := h.pool.Get(context.Background(), "carol"); !errors.Is(err, ErrCapacity) {
		t.Fatalf("Get(carol) = %v, want ErrCapacity", err)
	}
	if got := h.launcher.stopped(); len(got) != 0 {
		t.Fatalf("a busy engine was stopped: %v", got)
	}
	h.setActive("bob", false)
	h.get(t, "carol")
	if got := h.launcher.stopped(); len(got) != 1 || got[0] != "omo-u-bob" {
		t.Fatalf("stopped = %v, want bob once it went idle", got)
	}
}

func TestEngineCapacityNeverStopsAnEngineHeldByAnAcquire(t *testing.T) {
	h := newPoolHarness(t, 1)
	resolve := h.pool.SessionEngines(func(string) (cursorstore.Chat, error) {
		return cursorstore.Chat{ID: "chat", CreatedBy: "alice"}, nil
	})
	held, err := resolve(context.Background(), "chat")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.pool.Get(context.Background(), "bob"); !errors.Is(err, ErrCapacity) {
		t.Fatalf("Get(bob) while alice's engine is held = %v, want ErrCapacity", err)
	}
	held.Release()
	held.Release()
	h.get(t, "bob")
	if got := h.launcher.stopped(); len(got) != 1 || got[0] != "omo-u-alice" {
		t.Fatalf("stopped = %v, want alice after the hold was released", got)
	}
}

func TestEngineIdleSweepStopsOnlyEnginesIdlePastTheTimeout(t *testing.T) {
	h := newPoolHarness(t, 4)
	busy := h.get(t, "busy")
	idle := h.get(t, "idle")
	h.setActive("busy", true)
	h.clock.advance(29 * time.Minute)
	recent := h.get(t, "recent")
	h.clock.advance(2 * time.Minute)

	h.pool.SweepIdle(context.Background())
	if got := h.launcher.stopped(); len(got) != 1 || got[0] != "omo-u-idle" {
		t.Fatalf("stopped = %v, want only the idle engine", got)
	}
	if retired(busy) || !retired(idle) || retired(recent) {
		t.Fatalf("retired busy/idle/recent = %v/%v/%v", retired(busy), retired(idle), retired(recent))
	}
	if again := h.get(t, "idle"); again == idle || retired(again) {
		t.Fatal("Get after an idle stop must start a fresh engine")
	}
}

func TestEnginePoolRoutingResolvesTheChatOwnersEngine(t *testing.T) {
	h := newPoolHarness(t, 4)
	h.accounts.failures["disabled"] = accounts.ErrDisabled
	h.accounts.failures["broken"] = fmt.Errorf("%w: ensure user", accounts.ErrProvisioning)
	h.accounts.failures["full"] = fmt.Errorf("%w: range", accounts.ErrCapacity)
	chats := map[string]cursorstore.Chat{
		"created":   {CreatedBy: "alice"},
		"taken":     {CreatedBy: "alice", EngineOwner: "bob"},
		"legacy":    {},
		"disabled":  {CreatedBy: "disabled"},
		"broken":    {CreatedBy: "broken"},
		"full":      {CreatedBy: "full"},
		"localuser": {CreatedBy: "local"},
	}
	resolve := h.pool.SessionEngines(func(id string) (cursorstore.Chat, error) { return chats[id], nil })

	for chatID, owner := range map[string]string{"created": "alice", "taken": "bob"} {
		engine, err := resolve(context.Background(), chatID)
		if err != nil {
			t.Fatalf("%s: %v", chatID, err)
		}
		want, err := h.pool.Get(context.Background(), owner)
		if err != nil || engine.Client != want.Client {
			t.Fatalf("%s ran on the wrong engine (owner %s): %v", chatID, owner, err)
		}
		engine.Release()
	}
	for chatID, want := range map[string]error{
		"legacy": ErrOwnerRequired, "localuser": ErrOwnerRequired, "disabled": ErrOwnerDisabled,
		"broken": ErrProvisioning, "full": ErrCapacity,
	} {
		if _, err := resolve(context.Background(), chatID); !errors.Is(err, want) {
			t.Fatalf("%s: error %v, want %v", chatID, err, want)
		}
	}
}

func TestEnginePoolRoutingRestartReplacesOnlyThatUsersEngine(t *testing.T) {
	h := newPoolHarness(t, 4)
	alice := h.get(t, "alice")
	bob := h.get(t, "bob")

	if err := h.pool.Restart(context.Background(), "alice"); err != nil {
		t.Fatal(err)
	}
	restarted := h.get(t, "alice")
	if !retired(alice) || restarted == alice || restarted.Client == alice.Client {
		t.Fatal("Restart must retire the old engine and publish the restarted one")
	}
	if retired(bob) || h.get(t, "bob") != bob {
		t.Fatal("restarting alice disturbed bob's engine")
	}
	if err := h.pool.Restart(context.Background(), "carol"); err != nil {
		t.Fatalf("Restart of a user without an engine: %v", err)
	}
}

func TestEnginePoolRoutingReplacesAnEngineLostToItsProvider(t *testing.T) {
	h := newPoolHarness(t, 4)
	alice := h.get(t, "alice")
	lost := make(chan struct{})
	alice.Client.SetEpochChangeObserver(func(_, next omorpc.EpochToken) {
		if next == (omorpc.EpochToken{}) {
			close(lost)
		}
	})
	h.launcher.daemon("omo-u-alice").Stop()
	select {
	case <-lost:
	case <-time.After(testTimeout):
		t.Fatal("alice's engine connection never dropped")
	}
	h.launcher.forget("omo-u-alice")
	h.launcher.daemon("omo-u-alice").Restart()

	replacement := h.get(t, "alice")
	if replacement == alice || !retired(alice) {
		t.Fatal("Get must replace an engine whose provider was lost")
	}
	if spawns := h.launcher.spawns["omo-u-alice"]; spawns != 2 {
		t.Fatalf("spawns = %d, want 2", spawns)
	}
}

func TestEngineIdleStopRetiresTheEngineForLockedUsers(t *testing.T) {
	h := newPoolHarness(t, 4)
	alice := h.get(t, "alice")
	if err := h.pool.Stop(context.Background(), "alice"); err != nil {
		t.Fatal(err)
	}
	if !retired(alice) {
		t.Fatal("Stop must retire the engine")
	}
	if err := h.pool.Stop(context.Background(), "alice"); err != nil {
		t.Fatalf("second Stop: %v", err)
	}
}
