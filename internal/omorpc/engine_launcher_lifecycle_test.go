//go:build darwin || linux

package omorpc_test

import (
	"context"
	"encoding/json"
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

func TestEngineLauncherRestartAndStopUseSupervisor(t *testing.T) {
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
	if err := supervisor.SetResult(privproto.OpRestartEngine, privproto.SpawnEngineResult{
		EngineID: "fedcba9876543210fedcba9876543210",
		PID:      os.Getpid(),
	}); err != nil {
		t.Fatal(err)
	}
	supervisor.SetConnectEngine(func(ctx context.Context, _ privproto.EngineArgs) (*os.File, error) {
		return engineLauncherSocketFile(ctx, daemon.SocketPath())
	})
	launcher := omorpc.NewEngineLauncher(ctx, omorpc.EngineLauncherConfig{Supervisor: supervisor})
	cleanupWithError(t, "engine launcher", launcher.Close)
	if _, err := launcher.Ensure(ctx, account); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	restarted, err := launcher.Restart(ctx, account)
	if err != nil {
		t.Fatalf("Restart: %v", err)
	}
	cleanupWithError(t, "restarted engine client", restarted.Close)
	if err := launcher.Stop(ctx, account); err != nil {
		t.Fatalf("Stop: %v", err)
	}

	var connectedIDs []string
	restartID := ""
	stopID := ""
	for _, call := range supervisor.Calls() {
		switch call.Op {
		case privproto.OpConnectEngine:
			var args privproto.EngineArgs
			if err := json.Unmarshal(call.Args, &args); err != nil {
				t.Fatal(err)
			}
			connectedIDs = append(connectedIDs, args.EngineID)
		case privproto.OpRestartEngine:
			var args privproto.EngineArgs
			if err := json.Unmarshal(call.Args, &args); err != nil {
				t.Fatal(err)
			}
			restartID = args.EngineID
		case privproto.OpStopEngine:
			var args privproto.StopEngineArgs
			if err := json.Unmarshal(call.Args, &args); err != nil {
				t.Fatal(err)
			}
			stopID = args.EngineID
		}
	}
	if restartID != "0123456789abcdef0123456789abcdef" ||
		stopID != "fedcba9876543210fedcba9876543210" ||
		len(connectedIDs) != 2 ||
		connectedIDs[0] != "0123456789abcdef0123456789abcdef" ||
		connectedIDs[1] != "fedcba9876543210fedcba9876543210" {
		t.Fatalf("engine lifecycle IDs: connect=%v restart=%q stop=%q", connectedIDs, restartID, stopID)
	}
}

func TestEngineLauncherRestartUsesCurrentProviderPlaceholders(t *testing.T) {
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
	for op, id := range map[privproto.Op]string{
		privproto.OpSpawnEngine:   "0123456789abcdef0123456789abcdef",
		privproto.OpRestartEngine: "fedcba9876543210fedcba9876543210",
	} {
		if err := supervisor.SetResult(op, privproto.SpawnEngineResult{EngineID: id, PID: os.Getpid()}); err != nil {
			t.Fatal(err)
		}
	}
	supervisor.SetConnectEngine(func(ctx context.Context, _ privproto.EngineArgs) (*os.File, error) {
		return engineLauncherSocketFile(ctx, daemon.SocketPath())
	})
	values := [][]privproto.ProviderKeyPlaceholder{
		{{Provider: privproto.ProviderAnthropic, Value: "omo-webchat-placeholder-11111111111111111111111111111111"}},
		{{Provider: privproto.ProviderAnthropic, Value: "omo-webchat-placeholder-22222222222222222222222222222222"}},
		nil,
	}
	next := 0
	launcher := omorpc.NewEngineLauncher(ctx, omorpc.EngineLauncherConfig{
		Supervisor: supervisor,
		ProviderKeyPlaceholders: func(identity.Account) []privproto.ProviderKeyPlaceholder {
			value := values[next]
			next++
			return value
		},
	})
	cleanupWithError(t, "engine launcher", launcher.Close)
	if _, err := launcher.Ensure(ctx, account); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	for range 2 {
		if _, err := launcher.Restart(ctx, account); err != nil {
			t.Fatalf("Restart: %v", err)
		}
	}

	var restarts []privproto.EngineArgs
	for _, call := range supervisor.Calls() {
		if call.Op != privproto.OpRestartEngine {
			continue
		}
		var args privproto.EngineArgs
		if err := json.Unmarshal(call.Args, &args); err != nil {
			t.Fatal(err)
		}
		restarts = append(restarts, args)
	}
	if len(restarts) != 2 {
		t.Fatalf("restart requests = %d, want 2", len(restarts))
	}
	var initial privproto.SpawnEngineArgs
	for _, call := range supervisor.Calls() {
		if call.Op == privproto.OpSpawnEngine {
			if err := json.Unmarshal(call.Args, &initial); err != nil {
				t.Fatal(err)
			}
		}
	}
	if len(initial.ProviderKeyPlaceholders) != 1 ||
		initial.ProviderKeyPlaceholders[0] != values[0][0] {
		t.Fatalf("initial engine placeholders = %+v, want %+v", initial.ProviderKeyPlaceholders, values[0])
	}
	if got := restarts[0].ProviderKeyPlaceholders; len(got) != 1 ||
		got[0].Provider != privproto.ProviderAnthropic ||
		got[0].Value != values[1][0].Value {
		t.Fatalf("first restart placeholders = %+v, want rotated value %q", got, values[1][0].Value)
	}
	if got := restarts[1].ProviderKeyPlaceholders; len(got) != 0 {
		t.Fatalf("second restart placeholders = %+v, want removed provider", got)
	}
}
