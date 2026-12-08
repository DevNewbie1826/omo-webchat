//go:build darwin || linux

package omorpc_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/omorpc"
	"github.com/DevNewbie1826/omo-webchat/internal/omorpc/omorpctest"
	"github.com/DevNewbie1826/omo-webchat/internal/privhelper"
	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

const (
	restartOldEngineID = "0123456789abcdef0123456789abcdef"
	restartNewEngineID = "fedcba9876543210fedcba9876543210"
)

// reapFirstSupervisor reproduces the real supervisor's restart order: the old
// engine's engine.exited is handled by the launcher before the restart reply.
// Events travel on an unbuffered channel to the launcher's single watcher, so
// the barrier send after an event returns only once that event was handled.
type reapFirstSupervisor struct {
	*privhelper.Fake
	username string
	events   chan privproto.Event
}

func (s *reapFirstSupervisor) Events() <-chan privproto.Event { return s.events }

func (s *reapFirstSupervisor) RestartEngine(ctx context.Context, args privproto.EngineArgs) (privproto.SpawnEngineResult, error) {
	if err := s.deliverExit(ctx, args.EngineID); err != nil {
		return privproto.SpawnEngineResult{}, err
	}
	return s.Fake.RestartEngine(ctx, args)
}

func (s *reapFirstSupervisor) deliverExit(ctx context.Context, engineID string) error {
	for _, exited := range []privproto.EngineExited{
		{EngineID: engineID, Username: s.username, Status: privproto.ExitStatus{Signal: "terminated"}},
		{EngineID: restartOldEngineID, Username: "omo-u-barrierxxxx"},
	} {
		event, err := privproto.NewEvent(privproto.EventEngineExited, exited)
		if err != nil {
			return err
		}
		select {
		case s.events <- event:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

func newReapFirstLauncher(ctx context.Context, t *testing.T) (*omorpc.EngineLauncher, *reapFirstSupervisor, identity.Account) {
	t.Helper()
	root := newEngineLauncherTestDir(t)
	account := identity.Account{
		Username: "omo-u-abcdefghij",
		UID:      os.Getuid(),
		GID:      os.Getgid(),
		Home:     filepath.Join(root, "home"),
	}
	socketPath := filepath.Join(account.Home, ".omo", "agent", "rpc", "rpc.sock")
	if err := os.MkdirAll(filepath.Dir(socketPath), 0o700); err != nil {
		t.Fatal(err)
	}
	daemon := omorpctest.NewAt(filepath.Dir(socketPath), socketPath)
	if err := daemon.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(daemon.Stop)
	supervisor := &reapFirstSupervisor{Fake: privhelper.NewFake(), username: account.Username, events: make(chan privproto.Event)}
	cleanupWithError(t, "supervisor", supervisor.Close)
	for op, id := range map[privproto.Op]string{privproto.OpSpawnEngine: restartOldEngineID, privproto.OpRestartEngine: restartNewEngineID} {
		if err := supervisor.SetResult(op, privproto.SpawnEngineResult{EngineID: id, PID: os.Getpid()}); err != nil {
			t.Fatal(err)
		}
	}
	supervisor.SetConnectEngine(func(ctx context.Context, _ privproto.EngineArgs) (*os.File, error) {
		return engineLauncherSocketFile(ctx, daemon.SocketPath())
	})
	launcher := omorpc.NewEngineLauncher(ctx, omorpc.EngineLauncherConfig{Supervisor: supervisor})
	cleanupWithError(t, "engine launcher", launcher.Close)
	if _, err := launcher.Ensure(ctx, account); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	return launcher, supervisor, account
}

func TestEngineLauncherRestartSurvivesOldEngineExitBeforeReply(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	launcher, supervisor, account := newReapFirstLauncher(ctx, t)

	restarted, err := launcher.Restart(ctx, account)
	if err != nil {
		t.Fatalf("Restart with engine.exited before the reply: %v", err)
	}
	ensured, err := launcher.Ensure(ctx, account)
	if err != nil || ensured != restarted {
		t.Fatalf("Ensure after restart = %p, %v; want the restarted client %p", ensured, err, restarted)
	}
	var spawned, stopped int
	var connected []string
	for _, call := range supervisor.Calls() {
		switch call.Op {
		case privproto.OpSpawnEngine:
			spawned++
		case privproto.OpStopEngine:
			stopped++
		case privproto.OpConnectEngine:
			var args privproto.EngineArgs
			if err := json.Unmarshal(call.Args, &args); err != nil {
				t.Fatal(err)
			}
			connected = append(connected, args.EngineID)
		}
	}
	if spawned != 1 || stopped != 0 || len(connected) != 2 || connected[1] != restartNewEngineID {
		t.Fatalf("supervisor calls: spawn=%d stop=%d connect=%v", spawned, stopped, connected)
	}

	epoch, _ := restarted.CurrentEpoch()
	if err := supervisor.deliverExit(ctx, restartOldEngineID); err != nil {
		t.Fatal(err)
	}
	if !restarted.EpochCurrent(epoch) {
		t.Fatal("a late engine.exited for the replaced engine disconnected the restarted client")
	}
	if err := supervisor.deliverExit(ctx, restartNewEngineID); err != nil {
		t.Fatal(err)
	}
	if restarted.EpochCurrent(epoch) {
		t.Fatal("engine.exited for the restarted engine left its client connected")
	}
}

func TestEngineLauncherFailedRestartForgetsExitedEngine(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	launcher, supervisor, account := newReapFirstLauncher(ctx, t)
	startFailed := errors.New("start engine: exec format error")
	supervisor.Fail(privproto.OpRestartEngine, startFailed)

	if _, err := launcher.Restart(ctx, account); !errors.Is(err, startFailed) {
		t.Fatalf("Restart error = %v, want the supervisor failure", err)
	}
	attached, err := launcher.DialAttach(ctx, account)
	if attached != nil {
		cleanupWithError(t, "attached client", attached.Close)
	}
	if !errors.Is(err, omorpc.ErrDaemonNotOwned) {
		t.Fatalf("DialAttach after the old engine exited = %v, want ErrDaemonNotOwned", err)
	}
}
