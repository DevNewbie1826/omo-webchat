//go:build darwin || linux

package omorpc_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/omorpc"
	"github.com/DevNewbie1826/omo-webchat/internal/privhelper"
	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

// TestEngineLauncherAuthenticatesRealEngine runs the installed omo as the
// supervisor would (same argv, SENPI_RPC_REQUIRE_TOKEN=1) and authenticates
// with the key record that engine really published. No provider is needed.
func TestEngineLauncherAuthenticatesRealEngine(t *testing.T) {
	binary, err := exec.LookPath("omo")
	if err != nil {
		t.Skip("omo launcher is not installed")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	root := newEngineLauncherTestDir(t)
	account := identity.Account{
		Username: "omo-u-abcdefghij",
		UID:      os.Getuid(),
		GID:      os.Getgid(),
		Home:     filepath.Join(root, "home"),
	}
	rpcDir := filepath.Join(account.Home, ".omo", "agent", "rpc")
	if err := os.MkdirAll(rpcDir, 0o700); err != nil {
		t.Fatal(err)
	}
	engine := startRealEngine(ctx, t, binary, filepath.Dir(rpcDir))

	t.Run("launcher authenticates with the published key record", func(t *testing.T) {
		launcher := newRealEngineLauncher(t, engine, engine.record)
		client, err := launcher.Ensure(ctx, account)
		if err != nil {
			t.Fatalf("Ensure against real engine: %v\nengine stderr:\n%s", err, engine.stderr())
		}
		response, err := client.Call(ctx, omorpc.ListSessions{})
		if err != nil || !response.Success {
			t.Fatalf("post-auth list_sessions: response=%+v err=%v\nengine stderr:\n%s", response, err, engine.stderr())
		}
	})

	t.Run("launcher rejects the engine when the key record holds another key", func(t *testing.T) {
		var record map[string]any
		if err := json.Unmarshal(engine.record, &record); err != nil {
			t.Fatal(err)
		}
		record["key"] = strings.Repeat("ab", 32)
		forged, err := json.Marshal(record)
		if err != nil {
			t.Fatal(err)
		}
		launcher := newRealEngineLauncher(t, engine, forged)
		client, err := launcher.Ensure(ctx, account)
		if client != nil {
			t.Fatal("Ensure returned a client for an engine that could not prove the recorded key")
		}
		if err == nil || !strings.Contains(err.Error(), "server proof did not match") {
			t.Fatalf("Ensure error = %v, want server proof mismatch", err)
		}
	})

	t.Run("engine accepts only the contract-order client proof", func(t *testing.T) {
		key := engine.key
		wrongKey := bytes.Repeat([]byte{0xab}, len(key))
		cases := []struct {
			name  string
			proof func(rpcTestTranscript) []byte
			want  string
		}{
			{"contract order", func(tr rpcTestTranscript) []byte { return rpcTestClientProof(key, tr) }, ""},
			{"server nonce order", func(tr rpcTestTranscript) []byte {
				return rpcTestHMAC(key, "senpi-rpc-client\n"+tr.LaunchID+"\n"+tr.ClientNonce+"\n"+tr.ServerNonce)
			}, "auth_failed"},
			{"wrong key", func(tr rpcTestTranscript) []byte { return rpcTestClientProof(wrongKey, tr) }, "auth_failed"},
		}
		for _, tc := range cases {
			got, err := rawRealEngineAuthenticate(ctx, engine, tc.proof)
			if err != nil {
				t.Fatalf("%s: %v\nengine stderr:\n%s", tc.name, err, engine.stderr())
			}
			if got != tc.want {
				t.Fatalf("%s: authenticate error code = %q, want %q", tc.name, got, tc.want)
			}
		}
	})
}

// newRealEngineLauncher brokers the real engine's socket through the fake
// supervisor and serves recordBytes as the user's key record. The spawned PID
// is the engine's real PID, so the record's pid check runs against reality.
func newRealEngineLauncher(t *testing.T, engine *realEngine, recordBytes []byte) *omorpc.EngineLauncher {
	t.Helper()
	var record struct {
		LaunchID string `json:"launch_id"`
	}
	if err := json.Unmarshal(recordBytes, &record); err != nil {
		t.Fatal(err)
	}
	supervisor := privhelper.NewFake()
	cleanupWithError(t, "supervisor", supervisor.Close)
	results := map[privproto.Op]any{
		privproto.OpSpawnEngine: privproto.SpawnEngineResult{EngineID: "0123456789abcdef0123456789abcdef", PID: engine.pid},
		privproto.OpListDirAs: privproto.ListDirResult{Entries: []privproto.DirEntry{
			{Name: "keys", Type: "dir"}, {Name: record.LaunchID, Type: "file"},
		}},
		privproto.OpReadFileAs: privproto.ReadFileResult{ContentBase64: base64.StdEncoding.EncodeToString(recordBytes)},
	}
	for op, result := range results {
		if err := supervisor.SetResult(op, result); err != nil {
			t.Fatal(err)
		}
	}
	supervisor.SetConnectEngine(func(ctx context.Context, _ privproto.EngineArgs) (*os.File, error) {
		return engineLauncherSocketFile(ctx, engine.socket)
	})
	launcher := omorpc.NewEngineLauncher(t.Context(), omorpc.EngineLauncherConfig{Supervisor: supervisor})
	cleanupWithError(t, "engine launcher", launcher.Close)
	return launcher
}
