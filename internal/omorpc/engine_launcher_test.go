//go:build darwin || linux

package omorpc_test

import (
	"context"
	"encoding/json"
	"errors"
	"net"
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

func TestEngineLauncherRejectsPeerUIDMismatchAndStopsEngine(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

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
	supervisor := privhelper.NewFake()
	cleanupWithError(t, "supervisor", supervisor.Close)
	if err := supervisor.SetResult(privproto.OpSpawnEngine, privproto.SpawnEngineResult{
		EngineID: "0123456789abcdef0123456789abcdef",
		PID:      os.Getpid(),
	}); err != nil {
		t.Fatal(err)
	}
	supervisor.SetConnectEngine(func(ctx context.Context, _ privproto.EngineArgs) (*os.File, error) {
		return engineLauncherSocketFile(ctx, daemon.SocketPath())
	})

	launcher := omorpc.NewEngineLauncher(ctx, omorpc.EngineLauncherConfig{
		Supervisor: supervisor,
		PeerUID: func(net.Conn) (int, error) {
			return os.Getuid() + 1, nil
		},
	})
	cleanupWithError(t, "engine launcher", launcher.Close)
	client, err := launcher.Ensure(ctx, account)
	if client != nil {
		if closeErr := client.Close(); closeErr != nil {
			t.Errorf("close rejected engine client: %v", closeErr)
		}
	}
	if !errors.Is(err, omorpc.ErrDaemonNotOwned) {
		t.Fatalf("Ensure error = %v, want ErrDaemonNotOwned", err)
	}
	for _, call := range supervisor.Calls() {
		if call.Op == privproto.OpStopEngine {
			var args privproto.StopEngineArgs
			if err := json.Unmarshal(call.Args, &args); err != nil {
				t.Fatal(err)
			}
			if args.EngineID == "0123456789abcdef0123456789abcdef" {
				return
			}
			t.Fatalf("stop-engine ID = %q", args.EngineID)
		}
	}
	t.Fatal("supervisor did not receive stop-engine after UID mismatch")
}

func TestEngineLauncherDisconnectsClientWhenEngineExits(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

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
	supervisor := privhelper.NewFake()
	cleanupWithError(t, "supervisor", supervisor.Close)
	if err := supervisor.SetResult(privproto.OpSpawnEngine, privproto.SpawnEngineResult{
		EngineID: "0123456789abcdef0123456789abcdef",
		PID:      os.Getpid(),
	}); err != nil {
		t.Fatal(err)
	}
	supervisor.SetConnectEngine(func(ctx context.Context, _ privproto.EngineArgs) (*os.File, error) {
		return engineLauncherSocketFile(ctx, daemon.SocketPath())
	})

	launcher := omorpc.NewEngineLauncher(ctx, omorpc.EngineLauncherConfig{Supervisor: supervisor})
	cleanupWithError(t, "engine launcher", launcher.Close)
	client, err := launcher.Ensure(ctx, account)
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	epoch, events := client.CurrentEpoch()
	exited, err := privproto.NewEvent(privproto.EventEngineExited, privproto.EngineExited{
		EngineID: "0123456789abcdef0123456789abcdef",
		Username: account.Username,
		Status:   privproto.ExitStatus{Code: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := supervisor.Emit(exited); err != nil {
		t.Fatal(err)
	}
	select {
	case <-events:
		if client.EpochCurrent(epoch) {
			t.Fatal("client epoch remained current after engine.exited")
		}
	case <-ctx.Done():
		t.Fatalf("client was not disconnected after engine.exited: %v", ctx.Err())
	}
}

func newEngineLauncherTestDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "omrpc-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Errorf("remove test directory: %v", err)
		}
	})
	return dir
}

func cleanupWithError(t *testing.T, name string, closeResource func() error) {
	t.Helper()
	t.Cleanup(func() {
		if err := closeResource(); err != nil {
			t.Errorf("close %s: %v", name, err)
		}
	})
}

func engineLauncherSocketFile(ctx context.Context, path string) (*os.File, error) {
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "unix", path)
	if err != nil {
		return nil, err
	}
	file, fileErr := conn.(*net.UnixConn).File()
	closeErr := conn.Close()
	if fileErr != nil {
		return nil, errors.Join(fileErr, closeErr)
	}
	if closeErr != nil {
		return nil, errors.Join(closeErr, file.Close())
	}
	return file, nil
}
