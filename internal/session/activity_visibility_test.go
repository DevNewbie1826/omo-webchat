package session

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"
)

func allVisible(Summary) bool { return true }

func TestActivityVisibilityPredicateFiltersSnapshotAndUpdates(t *testing.T) {
	mgr := NewManager(Config{})
	t.Cleanup(func() { _ = mgr.CloseAll(context.Background()) })
	publishOverviewForTest(mgr, Summary{ChatID: "visible", Title: "v0"})
	publishOverviewForTest(mgr, Summary{ChatID: "hidden", Title: "h0"})
	visible := func(s Summary) bool { return s.ChatID == "visible" }

	for _, tc := range []struct {
		name    string
		allLive bool
		ids     []string
	}{
		{name: "all_live", allLive: true},
		{name: "explicit", ids: []string{"hidden", "visible"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			updates := make(chan Summary, 8)
			initial, stop := mgr.SubscribeActivity(tc.allLive, tc.ids, visible, func(s Summary, _ bool) { updates <- s })
			defer stop()
			if len(initial) != 1 || initial[0].ChatID != "visible" {
				t.Fatalf("initial snapshot = %+v, want only the visible chat", initial)
			}
			// The hidden update is published first: an unfiltered subscriber
			// would receive it before the visible one.
			publishOverviewForTest(mgr, Summary{ChatID: "hidden", Title: "h-" + tc.name})
			publishOverviewForTest(mgr, Summary{ChatID: "visible", Title: "v-" + tc.name})
			if got := awaitOverview(t, updates); got.ChatID != "visible" || got.Title != "v-"+tc.name {
				t.Fatalf("first delivered update = %+v, want the visible chat", got)
			}
		})
	}

	t.Run("nil predicate shows nothing", func(t *testing.T) {
		initial, stop := mgr.SubscribeActivity(true, nil, nil, func(Summary, bool) {})
		stop()
		if len(initial) != 0 {
			t.Fatalf("nil predicate initial snapshot = %+v, want none", initial)
		}
	})
}

// A filtered-out update can be the one that carries the hand-off overflow
// flag; the loss must still reach the subscriber on its next visible update.
func TestActivityVisibilityKeepsOverflowCarriedByHiddenUpdate(t *testing.T) {
	mgr := NewManager(Config{})
	t.Cleanup(func() { _ = mgr.CloseAll(context.Background()) })
	started := make(chan struct{})
	release := make(chan struct{})
	drained := make(chan struct{})
	lastHidden := fmt.Sprint("hidden-", overviewSubscriberQueue)
	visible := func(s Summary) bool {
		if s.Title == lastHidden {
			close(drained)
		}
		return s.ChatID == "visible"
	}
	delivered := make(chan bool, 4)
	var once sync.Once
	_, unsubscribe := mgr.SubscribeActivity(true, nil, visible, func(_ Summary, overflow bool) {
		once.Do(func() {
			close(started)
			<-release
		})
		delivered <- overflow
	})
	defer unsubscribe()

	publishOverviewForTest(mgr, Summary{ChatID: "visible", Title: "blocking"})
	select {
	case <-started:
	case <-time.After(testTimeout):
		t.Fatal("activity subscriber did not block")
	}
	// One more hidden update than the queue holds: the last one carries the
	// overflow flag and is itself filtered out.
	for i := 0; i <= overviewSubscriberQueue; i++ {
		publishOverviewForTest(mgr, Summary{ChatID: "hidden", Title: fmt.Sprint("hidden-", i)})
	}
	close(release)
	select {
	case overflow := <-delivered:
		if overflow {
			t.Fatal("blocking update reported overflow")
		}
	case <-time.After(testTimeout):
		t.Fatal("blocking update was not delivered after release")
	}
	select {
	case <-drained:
	case <-time.After(testTimeout):
		t.Fatal("hidden updates were not drained")
	}
	publishOverviewForTest(mgr, Summary{ChatID: "visible", Title: "after"})
	select {
	case overflow := <-delivered:
		if !overflow {
			t.Fatal("overflow carried by a hidden update was lost")
		}
	case <-time.After(testTimeout):
		t.Fatal("visible update after overflow was not delivered")
	}
}
