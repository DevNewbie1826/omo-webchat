package engines

import (
	"context"
	"testing"
)

func TestRestartIfIdle_waitsUntilUserEngineBecomesIdle(t *testing.T) {
	h := newPoolHarness(t, 2)
	active := h.get(t, "alice")
	h.setActive("alice", true)

	restarted, err := h.pool.RestartIfIdle(context.Background(), "alice")
	if err != nil || restarted {
		t.Fatalf("restart while busy = %v, %v; want false, nil", restarted, err)
	}
	current, ok := h.pool.Engine("alice")
	if !ok || current != active || h.launcher.spawns[active.account.Username] != 1 {
		t.Fatalf("engine after busy check = %p, %v; spawns = %d", current, ok, h.launcher.spawns[active.account.Username])
	}

	h.setActive("alice", false)
	restarted, err = h.pool.RestartIfIdle(context.Background(), "alice")
	if err != nil || !restarted {
		t.Fatalf("restart after idle = %v, %v; want true, nil", restarted, err)
	}
	current, ok = h.pool.Engine("alice")
	if !ok || current == active || !retired(active) || h.launcher.spawns[active.account.Username] != 2 {
		t.Fatalf("engine after idle restart = %p, %v; old retired %v; spawns %d", current, ok, retired(active), h.launcher.spawns[active.account.Username])
	}
}
