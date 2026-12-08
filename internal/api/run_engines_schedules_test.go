//go:build unix || darwin || linux

package api

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/engines"
	"github.com/DevNewbie1826/omo-webchat/internal/omorpc"
	"github.com/DevNewbie1826/omo-webchat/internal/privhelper"
	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

// scheduleSupervisor answers list-dir-as from one directory tree laid out
// under every account's home, as the supervisor's dropped-uid worker would:
// a path outside the requesting account's home or a missing directory is an
// error, never an empty listing.
type scheduleSupervisor struct {
	*privhelper.Fake
	homes string
	tree  map[string][]privproto.DirEntry
	err   error
}

func (s *scheduleSupervisor) ListDirAs(_ context.Context, args privproto.ListDirAsArgs) (privproto.ListDirResult, error) {
	if s.err != nil {
		return privproto.ListDirResult{}, s.err
	}
	rel, err := filepath.Rel(filepath.Join(s.homes, args.Username), args.Path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
		return privproto.ListDirResult{}, fmt.Errorf("%w: %s is outside the home of %s", privhelper.ErrRejected, args.Path, args.Username)
	}
	entries, ok := s.tree[rel]
	if !ok {
		return privproto.ListDirResult{}, fmt.Errorf("%w: %s does not exist", privhelper.ErrFailed, args.Path)
	}
	return privproto.ListDirResult{Entries: entries}, nil
}

func listedDir(name string) privproto.DirEntry { return privproto.DirEntry{Name: name, Type: "dir"} }
func listedFile(name string) privproto.DirEntry {
	return privproto.DirEntry{Name: name, Type: "file", Size: 1}
}

func TestUserEnginePoolProbesSchedulesThroughTheSupervisor(t *testing.T) {
	const agentDir, scheduleDir = ".omo/agent", ".omo/agent/schedule"
	withSchedules := func(pending, firing []privproto.DirEntry) map[string][]privproto.DirEntry {
		return map[string][]privproto.DirEntry{
			agentDir:                   {listedDir("schedule"), listedFile("settings.json")},
			scheduleDir:                {listedDir("cancelled"), listedDir("failed"), listedDir("firing"), listedDir("pending")},
			scheduleDir + "/pending":   pending,
			scheduleDir + "/firing":    firing,
			scheduleDir + "/cancelled": {listedFile("sch_old")},
			scheduleDir + "/failed":    {listedFile("sch_old@1.json")},
		}
	}
	ctx := context.Background()
	for _, tc := range []struct {
		name      string
		tree      map[string][]privproto.DirEntry
		listErr   error
		active    bool
		stoppable bool
	}{
		{name: "pending job keeps the engine", tree: withSchedules([]privproto.DirEntry{listedFile("sch_a.json")}, nil)},
		{name: "firing occurrence keeps the engine", tree: withSchedules(nil, []privproto.DirEntry{listedFile("sch_a@1~42.json")})},
		{name: "cancelled jobs leave the engine stoppable", tree: withSchedules(nil, nil), stoppable: true},
		{name: "no schedule directory leaves the engine stoppable", tree: map[string][]privproto.DirEntry{agentDir: {listedFile("settings.json")}}, stoppable: true},
		{name: "other work keeps an engine without schedules", tree: withSchedules(nil, nil), active: true},
		{name: "listing failure keeps the engine", tree: withSchedules(nil, nil), listErr: privhelper.ErrUnavailable},
		{name: "unexpected schedule entry keeps the engine", tree: map[string][]privproto.DirEntry{
			agentDir: {listedDir("schedule")}, scheduleDir: {{Name: "pending", Type: "symlink"}},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newUserEngineFixture(t, 1)
			// With a zero idle timeout every unused engine is past it, so the
			// sweep's decision rests on the busy predicates alone.
			f.cfg.EngineIdle = 0
			f.addUserChat(t, "alice")
			f.addUserChat(t, "bob")
			f.deps.supervisor = &scheduleSupervisor{Fake: f.supervisor, homes: f.cfg.HomesDir, tree: tc.tree, err: tc.listErr}
			f.deps.active = func(*omorpc.Client) bool { return tc.active }
			launcher := newFakeEngineLauncher(t)
			launcher.openGate()
			pool, stop := f.deps.startPool(ctx, f.cfg, launcher)
			t.Cleanup(stop)
			if _, err := pool.Get(ctx, "alice"); err != nil {
				t.Fatal(err)
			}

			_, err := pool.Get(ctx, "bob")
			wantStops := []string{}
			if tc.stoppable {
				wantStops = []string{"alice"}
				if err != nil {
					t.Fatalf("Get for bob with alice's engine stoppable = %v, want alice evicted", err)
				}
			} else if !errors.Is(err, engines.ErrCapacity) {
				t.Fatalf("Get for bob with alice's engine busy = %v, want ErrCapacity", err)
			}
			if got := launcher.stoppedUsers(); !slices.Equal(got, wantStops) {
				t.Fatalf("stopped engines after capacity eviction = %v, want %v", got, wantStops)
			}

			pool.SweepIdle(ctx)
			if tc.stoppable {
				wantStops = []string{"alice", "bob"}
			}
			if got := launcher.stoppedUsers(); !slices.Equal(got, wantStops) {
				t.Fatalf("stopped engines after the idle sweep = %v, want %v", got, wantStops)
			}
		})
	}
}
