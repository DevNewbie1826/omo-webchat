//go:build unix || darwin || linux

package api

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/accounts"
	"github.com/DevNewbie1826/omo-webchat/internal/config"
	"github.com/DevNewbie1826/omo-webchat/internal/engines"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/omorpc"
	"github.com/DevNewbie1826/omo-webchat/internal/omorpc/omorpctest"
	"github.com/DevNewbie1826/omo-webchat/internal/privhelper"
)

type resourceProbeLauncher struct {
	client *omorpc.Client
}

func (l resourceProbeLauncher) Ensure(context.Context, identity.Account) (*omorpc.Client, error) {
	return l.client, nil
}

func (l resourceProbeLauncher) DialAttach(context.Context, identity.Account) (*omorpc.Client, error) {
	return l.client, nil
}

func (l resourceProbeLauncher) Restart(context.Context, identity.Account) (*omorpc.Client, error) {
	return l.client, nil
}

func (resourceProbeLauncher) Stop(context.Context, identity.Account) error { return nil }

func TestResourceCompositionNeverSendsProjectTrustRPC(t *testing.T) {
	fixture := newAuthzFixture(t)
	cfg := &config.Config{
		MultiUser: true, HomesDir: t.TempDir(), StateDir: t.TempDir(), Root: t.TempDir(),
		UIDMin: 30_000, UIDMax: 30_020,
	}
	supervisor := privhelper.NewFake()
	manager, err := accounts.New(fixture.identities, supervisor, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	account, err := manager.Provision(t.Context(), "owner")
	if err != nil {
		t.Fatal(err)
	}

	directory, err := os.MkdirTemp("/tmp", "r28-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(directory); err != nil {
			t.Errorf("remove mock-daemon directory: %v", err)
		}
	})
	daemon := omorpctest.NewAt(filepath.Join(directory, "engine"), filepath.Join(directory, "s"))
	if err := daemon.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(daemon.Stop)
	client, err := omorpc.DialWithConfig(t.Context(), daemon.SocketPath(), omorpc.Config{EventBuffer: 32})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })

	pool := engines.NewPool(engines.Config{
		Accounts: manager, Launcher: resourceProbeLauncher{client: client}, MaxEngines: 1,
		Active:          func(string, *omorpc.Client) bool { return false },
		SchedulesActive: func(context.Context, identity.Account) (bool, error) { return false, nil },
	})
	t.Cleanup(pool.Close)
	if _, err := pool.Get(t.Context(), account.UserID); err != nil {
		t.Fatal(err)
	}
	if err := manager.ComposeSettings(t.Context(), account.UserID); err != nil {
		t.Fatal(err)
	}
	if pending, running, err := pool.RequestRestart(t.Context(), account.UserID); err != nil || pending || !running {
		t.Fatalf("resource restart = pending %v, running %v, err %v", pending, running, err)
	}
	if got := daemon.RequestCount("set_project_trust"); got != 0 {
		t.Fatalf("resource composition sent set_project_trust %d times", got)
	}
}
