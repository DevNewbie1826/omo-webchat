//go:build darwin || linux

package omorpc_test

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/omorpc"
	"github.com/DevNewbie1826/omo-webchat/internal/omorpc/omorpctest"
	"github.com/DevNewbie1826/omo-webchat/internal/privhelper"
	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

func TestEngineLauncherUsesBrokeredConnectionsForInitialDialAndReconnect(t *testing.T) {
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
	decoy := omorpctest.NewAt(filepath.Dir(socketPath), socketPath)
	if err := decoy.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(decoy.Stop)
	if err := os.Chmod(filepath.Dir(socketPath), 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(filepath.Dir(socketPath), 0o700); err != nil {
			t.Errorf("restore protected rpc directory mode: %v", err)
		}
	})
	if err := os.MkdirAll(filepath.Join(root, "brokered"), 0o700); err != nil {
		t.Fatal(err)
	}
	brokered := omorpctest.New(filepath.Join(root, "brokered"))
	if err := brokered.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(brokered.Stop)

	supervisor := privhelper.NewFake()
	cleanupWithError(t, "supervisor", supervisor.Close)
	if err := supervisor.SetResult(privproto.OpSpawnEngine, privproto.SpawnEngineResult{
		EngineID: "0123456789abcdef0123456789abcdef",
		PID:      os.Getpid(),
	}); err != nil {
		t.Fatal(err)
	}
	var connects atomic.Int32
	supervisor.SetConnectEngine(func(ctx context.Context, _ privproto.EngineArgs) (*os.File, error) {
		file, err := engineLauncherSocketFile(ctx, brokered.SocketPath())
		if err != nil {
			return nil, err
		}
		connects.Add(1)
		return file, nil
	})

	launcher := omorpc.NewEngineLauncher(ctx, omorpc.EngineLauncherConfig{Supervisor: supervisor})
	cleanupWithError(t, "engine launcher", launcher.Close)
	client, err := launcher.Ensure(ctx, account)
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	cleanupWithError(t, "engine client", client.Close)
	if brokered.Handshakes() != 1 || decoy.Handshakes() != 0 {
		t.Fatalf("brokered/decoy handshakes = %d/%d, want 1/0", brokered.Handshakes(), decoy.Handshakes())
	}
	epoch, epochEvents := client.CurrentEpoch()
	brokered.DropConnections()
	select {
	case <-epochEvents:
	case <-ctx.Done():
		t.Fatalf("transport epoch did not retire: %v", ctx.Err())
	}
	if client.EpochCurrent(epoch) {
		t.Fatal("transport epoch remained current after daemon disconnect")
	}
	if err := client.EnsureConnected(ctx); err != nil {
		t.Fatalf("EnsureConnected after transport loss: %v", err)
	}
	if !brokered.AwaitClientInfoCount(2, time.Second) {
		t.Fatal("client did not reconnect through supervisor-provided socket")
	}
	if decoy.Handshakes() != 0 {
		t.Fatalf("path dial reached decoy daemon %d times", decoy.Handshakes())
	}
	attached, err := launcher.DialAttach(ctx, account)
	if err != nil {
		t.Fatalf("DialAttach: %v", err)
	}
	cleanupWithError(t, "attached engine client", attached.Close)
	if connects.Load() != 3 {
		t.Fatalf("connect-engine calls = %d, want initial, reconnect, and attach", connects.Load())
	}
	if decoy.Handshakes() != 0 {
		t.Fatalf("DialAttach reached path-dial decoy %d times", decoy.Handshakes())
	}
}
