//go:build unix || darwin || linux

package api

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/engines"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

func TestUserEnginePoolPublishesEngineStartAndStop(t *testing.T) {
	f := newUserEngineFixture(t, 1)
	f.addUserChat(t, "alice")
	launcher := newFakeEngineLauncher(t)
	type change struct {
		userID string
		engine *engines.Engine
	}
	changes := make(chan change, 2)
	deps := f.deps
	deps.engineChanged = func(userID string, engine *engines.Engine) {
		changes <- change{userID: userID, engine: engine}
	}
	pool, stop := deps.startPool(t.Context(), f.cfg, launcher)
	t.Cleanup(stop)
	launcher.openGate()

	if _, err := pool.Get(t.Context(), "alice"); err != nil {
		t.Fatal(err)
	}
	started := receiveWithin(t, changes, "engine start notification")
	if started.userID != "alice" || started.engine == nil {
		t.Fatalf("engine start notification = %+v", started)
	}
	if err := pool.Stop(t.Context(), "alice"); err != nil {
		t.Fatal(err)
	}
	stopped := receiveWithin(t, changes, "engine stop notification")
	if stopped.userID != "alice" || stopped.engine != nil {
		t.Fatalf("engine stop notification = %+v", stopped)
	}
}

func TestUserEnginesLockedAccountFailsPromptlyWithoutLosingCapacity(t *testing.T) {
	f := newUserEngineFixture(t, 1)
	aliceChat := f.addUserChat(t, "alice")
	bobChat := f.addUserChat(t, "bob")
	if _, err := f.accounts.Provision(context.Background(), "alice"); err != nil {
		t.Fatal(err)
	}
	// An enabled user whose OS account stayed locked: provisioning reserves
	// the existing account, which notifies identity subscribers on the
	// provisioning goroutine.
	if _, err := f.identities.SetAccountLocked("alice", true); err != nil {
		t.Fatal(err)
	}
	spawnRefused := errors.New("spawn refused")
	f.supervisor.Fail(privproto.OpSpawnEngine, spawnRefused)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	engineFor, _, stop := startUserEngines(ctx, f.cfg, f.deps)
	t.Cleanup(stop)

	if err := resolveWithin(t, engineFor, aliceChat); !errors.Is(err, engines.ErrOwnerDisabled) {
		t.Fatalf("engine for a locked account = %v, want ErrOwnerDisabled", err)
	}
	// With the only slot free again, bob's start reaches the supervisor
	// instead of failing for capacity.
	if err := resolveWithin(t, engineFor, bobChat); errors.Is(err, engines.ErrCapacity) || !errors.Is(err, spawnRefused) {
		t.Fatalf("engine for bob after alice's refusal = %v, want the supervisor spawn error", err)
	}
}

func TestUserEnginesStopAnEngineWhoseOwnerIsLockedDuringItsFirstStart(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name string
		lock func(*userEngineFixture) error
	}{
		{"account disabled", func(f *userEngineFixture) error { return f.accounts.Disable(ctx, "alice", "") }},
		{"account deleted", func(f *userEngineFixture) error { return f.accounts.Delete(ctx, "alice", "") }},
		{"user disabled", func(f *userEngineFixture) error {
			return f.identities.PutUser(identity.User{ID: "alice", Disabled: true})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newUserEngineFixture(t, 1)
			f.addUserChat(t, "alice")
			f.addUserChat(t, "bob")
			launcher := newFakeEngineLauncher(t)
			pool, stop := f.deps.startPool(ctx, f.cfg, launcher)
			t.Cleanup(stop)

			got := make(chan error, 1)
			go func() {
				_, err := pool.Get(ctx, "alice")
				got <- err
			}()
			receiveWithin(t, launcher.entered, "alice's first engine start")
			if err := tc.lock(f); err != nil {
				t.Fatal(err)
			}
			launcher.openGate()

			if err := receiveWithin(t, got, "alice's first Get"); !errors.Is(err, engines.ErrOwnerDisabled) {
				t.Fatalf("first Get after %s = %v, want ErrOwnerDisabled", tc.name, err)
			}
			if user := receiveWithin(t, launcher.stopped, "stopping alice's started engine"); user != "alice" {
				t.Fatalf("stopped the engine of %q, want alice", user)
			}
			// Pool.Stop waits for the lifecycle's in-flight stop, so the
			// engine is retired once it returns.
			if err := pool.Stop(ctx, "alice"); err != nil {
				t.Fatal(err)
			}
			if got := launcher.stoppedUsers(); !slices.Equal(got, []string{"alice"}) {
				t.Fatalf("stopped engines = %v, want alice exactly once", got)
			}
			if _, err := pool.Get(ctx, "alice"); !errors.Is(err, engines.ErrOwnerDisabled) {
				t.Fatalf("Get after %s = %v, want ErrOwnerDisabled", tc.name, err)
			}
			if _, err := pool.Get(ctx, "bob"); err != nil {
				t.Fatalf("Get for bob in the slot alice's engine held = %v", err)
			}
		})
	}
}
