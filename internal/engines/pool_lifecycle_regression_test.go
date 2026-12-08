package engines

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/identity"
)

func TestEngineIdleRetainsEnginesUntilScheduleIsCancelled(t *testing.T) {
	h := newPoolHarness(t, 2)
	scheduled := true
	h.pool.cfg.SchedulesActive = func(context.Context, identity.Account) (bool, error) { return scheduled, nil }
	engine := h.get(t, "alice")
	h.clock.advance(31 * time.Minute)

	h.pool.SweepIdle(context.Background())
	if got := h.launcher.stopped(); len(got) != 0 || retired(engine) {
		t.Fatalf("scheduled engine was stopped: stops=%v retired=%v", got, retired(engine))
	}

	scheduled = false
	h.setActive("alice", true)
	h.pool.SweepIdle(context.Background())
	if got := h.launcher.stopped(); len(got) != 0 || retired(engine) {
		t.Fatalf("engine with other active work was stopped: stops=%v retired=%v", got, retired(engine))
	}

	h.setActive("alice", false)
	h.pool.SweepIdle(context.Background())
	if got := h.launcher.stopped(); len(got) != 1 || got[0] != "omo-u-alice" || !retired(engine) {
		t.Fatalf("cancelled and idle engine was not stopped: stops=%v retired=%v", got, retired(engine))
	}
}

func TestEngineIdleRetainsEnginesWhenScheduleStateIsUnknown(t *testing.T) {
	h := newPoolHarness(t, 1)
	h.pool.cfg.SchedulesActive = nil
	engine := h.get(t, "alice")
	h.clock.advance(31 * time.Minute)

	h.pool.SweepIdle(context.Background())

	if got := h.launcher.stopped(); len(got) != 0 || retired(engine) {
		t.Fatalf("engine with unknown schedule state was stopped: stops=%v retired=%v", got, retired(engine))
	}
	if _, err := h.pool.Get(context.Background(), "bob"); !errors.Is(err, ErrCapacity) {
		t.Fatalf("Get with an unknown-schedule engine at capacity = %v, want ErrCapacity", err)
	}
	if got := h.launcher.stopped(); len(got) != 0 || retired(engine) {
		t.Fatalf("capacity eviction stopped an engine with unknown schedule state: stops=%v retired=%v", got, retired(engine))
	}
}

func TestResourceRestartPendingAppliesWhenEngineBecomesIdle(t *testing.T) {
	h := newPoolHarness(t, 1)
	engine := h.get(t, "alice")
	h.setActive("alice", true)

	pending, running, err := h.pool.RequestRestart(context.Background(), "alice")
	if err != nil || !pending || !running {
		t.Fatalf("RequestRestart = pending %v, running %v, err %v; want pending running engine", pending, running, err)
	}
	if retired(engine) {
		t.Fatal("busy engine was restarted before becoming idle")
	}

	h.setActive("alice", false)
	h.pool.SweepIdle(context.Background())
	if !retired(engine) {
		t.Fatal("idle engine was not restarted for its pending resource update")
	}
	restarted, err := h.pool.Get(context.Background(), "alice")
	if err != nil {
		t.Fatalf("Get after pending restart: %v", err)
	}
	if restarted == engine {
		t.Fatal("Get returned the retired engine")
	}
}

func TestEnginePoolDisableDuringFirstGetStopsWithoutReturningEngine(t *testing.T) {
	h := newPoolHarness(t, 2)
	gate := make(chan struct{})
	h.launcher.gate = gate
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(gate) }) }
	defer release()

	type getResult struct {
		engine *Engine
		err    error
	}
	got := make(chan getResult, 1)
	go func() {
		engine, err := h.pool.Get(context.Background(), "alice")
		got <- getResult{engine: engine, err: err}
	}()
	select {
	case <-h.launcher.entered:
	case <-time.After(testTimeout):
		t.Fatal("first Get did not enter engine start")
	}

	h.pool.Disable("alice")
	stopped := make(chan error, 1)
	go func() { stopped <- h.pool.Stop(context.Background(), "alice") }()
	release()

	select {
	case result := <-got:
		if result.engine != nil || !errors.Is(result.err, ErrOwnerDisabled) {
			t.Fatalf("Get after disable began returned engine=%p err=%v, want no engine and ErrOwnerDisabled", result.engine, result.err)
		}
	case <-time.After(testTimeout):
		t.Fatal("first Get did not finish")
	}
	select {
	case err := <-stopped:
		if err != nil {
			t.Fatalf("Stop after disable: %v", err)
		}
	case <-time.After(testTimeout):
		t.Fatal("Stop did not wait for the in-flight Get and stop its engine")
	}
	if got := h.launcher.stopped(); len(got) != 1 || got[0] != "omo-u-alice" {
		t.Fatalf("stopped engines = %v, want alice exactly once", got)
	}
	if _, err := h.pool.Get(context.Background(), "alice"); !errors.Is(err, ErrOwnerDisabled) {
		t.Fatalf("Get after disable = %v, want ErrOwnerDisabled", err)
	}
}

func TestEnginePoolDisableAfterGetStopsPublishedEngine(t *testing.T) {
	h := newPoolHarness(t, 2)
	engine := h.get(t, "alice")

	h.pool.Disable("alice")
	if err := h.pool.Stop(context.Background(), "alice"); err != nil {
		t.Fatalf("Stop after Get: %v", err)
	}

	if !retired(engine) {
		t.Fatal("Stop returned while the engine remained usable")
	}
	if _, err := h.pool.Get(context.Background(), "alice"); !errors.Is(err, ErrOwnerDisabled) {
		t.Fatalf("Get after disable = %v, want ErrOwnerDisabled", err)
	}
}
