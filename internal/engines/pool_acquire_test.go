package engines

import (
	"context"
	"testing"
	"time"
)

func TestEnginePoolAcquireHoldsAnEngineUntilReleased(t *testing.T) {
	h := newPoolHarness(t, 1)
	engine, release, err := h.pool.Acquire(context.Background(), "alice")
	if err != nil {
		t.Fatal(err)
	}
	h.clock.advance(31 * time.Minute)

	h.pool.SweepIdle(context.Background())
	if stopped := h.launcher.stopped(); len(stopped) != 0 || retired(engine) {
		t.Fatalf("engine while acquired: stopped=%v retired=%v, want held", stopped, retired(engine))
	}

	release()
	release()
	h.clock.advance(31 * time.Minute)
	h.pool.SweepIdle(context.Background())
	if stopped := h.launcher.stopped(); len(stopped) != 1 || stopped[0] != "omo-u-alice" || !retired(engine) {
		t.Fatalf("engine after release: stopped=%v retired=%v, want one idle stop", stopped, retired(engine))
	}
}
