//go:build darwin || linux

package omorpc_test

import (
	"bufio"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/omorpc"
	"github.com/DevNewbie1826/omo-webchat/internal/privhelper"
	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

func TestEngineLauncherAuthenticatesChallengeWithUserKeyRecord(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	root := newEngineLauncherTestDir(t)
	account := identity.Account{
		Username: "omo-u-abcdefghij",
		UID:      os.Getuid(),
		GID:      os.Getgid(),
		Home:     filepath.Join(root, "home"),
	}
	agentDir := filepath.Join(account.Home, ".omo", "agent")
	rpcDir := filepath.Join(agentDir, "rpc")
	socketPath := filepath.Join(rpcDir, "rpc.sock")
	if err := os.MkdirAll(rpcDir, 0o700); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("unix", socketPath)
	if err != nil {
		t.Fatal(err)
	}

	launchID := "123e4567-e89b-12d3-a456-426614174000"
	key, err := hex.DecodeString(strings.Repeat("ab", sha256.Size))
	if err != nil {
		t.Fatal(err)
	}
	keyRecord, err := json.Marshal(map[string]any{
		"version":       1,
		"launch_id":     launchID,
		"key":           hex.EncodeToString(key),
		"pid":           os.Getpid(),
		"process_start": nil,
		"endpoint":      socketPath,
		"created_at":    "2026-12-02T00:00:00Z",
	})
	if err != nil {
		t.Fatal(err)
	}
	serverNonce := strings.Repeat("cd", sha256.Size)
	serverResult := make(chan error, 1)
	releaseServer := make(chan struct{})
	serverDone := make(chan struct{})
	t.Cleanup(func() {
		if err := listener.Close(); err != nil {
			t.Errorf("close auth RPC listener: %v", err)
		}
		close(releaseServer)
		<-serverDone
	})
	go func() {
		defer close(serverDone)
		conn, err := listener.Accept()
		if err != nil {
			serverResult <- err
			return
		}
		defer func() {
			if err := conn.Close(); err != nil {
				t.Errorf("close auth RPC connection: %v", err)
			}
		}()
		reader := bufio.NewReader(conn)
		first, err := readRPCAuthRequest(reader)
		if err != nil {
			serverResult <- err
			return
		}
		if first.Type != omorpc.CmdGetProtocolInfo || first.Auth.ClientNonce == "" {
			serverResult <- fmt.Errorf("first RPC frame did not carry an auth challenge: %+v", first)
			return
		}
		transcript := rpcTestTranscript{
			LaunchID: launchID, ClientNonce: first.Auth.ClientNonce, ServerNonce: serverNonce,
		}
		serverProof := rpcTestServerProof(key, transcript)
		if err := writeRPCResponse(conn, rpcTestResponse{
			ID: first.ID, Command: omorpc.CmdGetProtocolInfo,
			Data: map[string]any{
				"protocolVersion": 1,
				"serverVersion":   "1.0.0",
				"capabilities":    []string{"multi_session", "extension_events"},
				"mode":            "multi",
				"auth": map[string]string{
					"launch_id": launchID, "server_nonce": serverNonce, "server_proof": hex.EncodeToString(serverProof),
				},
			},
		}); err != nil {
			serverResult <- err
			return
		}
		authenticated, err := readRPCAuthRequest(reader)
		if err != nil {
			serverResult <- err
			return
		}
		expectedClientProof := rpcTestClientProof(key, transcript)
		if authenticated.Type != omorpc.CmdAuthenticate ||
			!hmac.Equal([]byte(authenticated.ClientProof), []byte(hex.EncodeToString(expectedClientProof))) {
			serverResult <- fmt.Errorf("client auth proof did not match the launch key: %+v", authenticated)
			return
		}
		if err := writeRPCResponse(conn, rpcTestResponse{
			ID: authenticated.ID, Command: omorpc.CmdAuthenticate, Data: map[string]any{},
		}); err != nil {
			serverResult <- err
			return
		}
		clientInfo, err := readRPCAuthRequest(reader)
		if err != nil {
			serverResult <- err
			return
		}
		if clientInfo.Type != omorpc.CmdSetClientInfo {
			serverResult <- fmt.Errorf("next RPC frame = %q, want set_client_info", clientInfo.Type)
			return
		}
		if err := writeRPCResponse(conn, rpcTestResponse{
			ID: clientInfo.ID, Command: omorpc.CmdSetClientInfo, Data: map[string]any{},
		}); err != nil {
			serverResult <- err
			return
		}
		serverResult <- nil
		<-releaseServer
	}()

	supervisor := privhelper.NewFake()
	cleanupWithError(t, "supervisor", supervisor.Close)
	if err := supervisor.SetResult(privproto.OpSpawnEngine, privproto.SpawnEngineResult{
		EngineID: "0123456789abcdef0123456789abcdef",
		PID:      os.Getpid(),
	}); err != nil {
		t.Fatal(err)
	}
	if err := supervisor.SetResult(privproto.OpListDirAs, privproto.ListDirResult{
		Entries: []privproto.DirEntry{
			{Name: "keys", Type: "dir"},
			{Name: launchID, Type: "file"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := supervisor.SetResult(privproto.OpReadFileAs, privproto.ReadFileResult{
		ContentBase64: base64.StdEncoding.EncodeToString(keyRecord),
	}); err != nil {
		t.Fatal(err)
	}
	supervisor.SetConnectEngine(func(ctx context.Context, _ privproto.EngineArgs) (*os.File, error) {
		return engineLauncherSocketFile(ctx, socketPath)
	})
	placeholder := privproto.ProviderKeyPlaceholder{
		Provider: privproto.ProviderAnthropic,
		Value:    "omo-webchat-placeholder-0123456789abcdef0123456789abcdef",
	}
	launcher := omorpc.NewEngineLauncher(ctx, omorpc.EngineLauncherConfig{
		Supervisor: supervisor,
		ProviderKeyPlaceholders: func(got identity.Account) []privproto.ProviderKeyPlaceholder {
			if got.Username != account.Username {
				t.Fatalf("placeholder account = %q, want %q", got.Username, account.Username)
			}
			return []privproto.ProviderKeyPlaceholder{placeholder}
		},
	})
	cleanupWithError(t, "engine launcher", launcher.Close)
	_, err = launcher.Ensure(ctx, account)
	if err != nil {
		select {
		case peerErr := <-serverResult:
			t.Fatalf("Ensure: %v (auth RPC peer: %v)", err, peerErr)
		default:
		}
		t.Fatalf("Ensure: %v", err)
	}
	var spawnArgs privproto.SpawnEngineArgs
	for _, call := range supervisor.Calls() {
		if call.Op != privproto.OpSpawnEngine {
			continue
		}
		if err := json.Unmarshal(call.Args, &spawnArgs); err != nil {
			t.Fatal(err)
		}
		break
	}
	if len(spawnArgs.ProviderKeyPlaceholders) != 1 || spawnArgs.ProviderKeyPlaceholders[0] != placeholder {
		t.Fatalf("spawn placeholders = %+v, want %+v", spawnArgs.ProviderKeyPlaceholders, []privproto.ProviderKeyPlaceholder{placeholder})
	}
	select {
	case err := <-serverResult:
		if err != nil {
			t.Fatalf("auth RPC peer: %v", err)
		}
	case <-ctx.Done():
		t.Fatalf("auth RPC peer did not finish handshake: %v", ctx.Err())
	}

	var readArgs privproto.ReadFileAsArgs
	for _, call := range supervisor.Calls() {
		if call.Op != privproto.OpReadFileAs {
			continue
		}
		if err := json.Unmarshal(call.Args, &readArgs); err != nil {
			t.Fatal(err)
		}
		break
	}
	if readArgs.Username != account.Username || readArgs.Path != filepath.Join(rpcDir, "keys", launchID) {
		t.Fatalf("supervisor read-file-as args = %+v", readArgs)
	}
}
