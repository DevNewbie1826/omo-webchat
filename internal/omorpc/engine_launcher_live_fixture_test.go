//go:build darwin || linux

package omorpc_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/omorpc"
)

type realEngine struct {
	pid    int
	socket string
	record []byte
	key    []byte

	mu  sync.Mutex
	log bytes.Buffer
}

func (e *realEngine) stderr() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.log.String()
}

func startRealEngine(ctx context.Context, t *testing.T, binary, agentDir string) *realEngine {
	t.Helper()
	socket := filepath.Join(agentDir, "rpc", "rpc.sock")
	cmd := exec.Command(binary, "--mode", "rpc", "--multi-session", "--listen", "unix://"+socket)
	cmd.Dir = filepath.Dir(agentDir)
	cmd.Env = append(withoutRPCEnv(os.Environ()),
		"OMO_CODING_AGENT_DIR="+agentDir, "SENPI_CODING_AGENT_DIR="+agentDir, "SENPI_RPC_REQUIRE_TOKEN=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start real engine: %v", err)
	}
	engine := &realEngine{pid: cmd.Process.Pid, socket: socket}
	exited := make(chan struct{})
	ready := make(chan struct{})
	go func() {
		defer close(exited)
		scanner := bufio.NewScanner(stderr)
		announced := false
		for scanner.Scan() {
			engine.mu.Lock()
			engine.log.WriteString(scanner.Text() + "\n")
			engine.mu.Unlock()
			if !announced && strings.Contains(scanner.Text(), "rpc listening on") {
				announced = true
				close(ready)
			}
		}
		_ = cmd.Wait() // exit status is irrelevant once stderr is drained
	}()
	t.Cleanup(func() {
		_ = syscall.Kill(-engine.pid, syscall.SIGTERM)
		select {
		case <-exited:
		case <-time.After(10 * time.Second):
			_ = syscall.Kill(-engine.pid, syscall.SIGKILL)
			<-exited
		}
	})
	select {
	case <-ready:
	case <-exited:
		t.Fatalf("real engine exited before listening:\n%s", engine.stderr())
	case <-ctx.Done():
		t.Fatalf("real engine did not listen: %v\n%s", ctx.Err(), engine.stderr())
	}
	keyDir := filepath.Join(agentDir, "rpc", "keys")
	entries, err := os.ReadDir(keyDir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("real engine key records = %v (err %v), want exactly one", entries, err)
	}
	engine.record, err = os.ReadFile(filepath.Join(keyDir, entries[0].Name()))
	if err != nil {
		t.Fatal(err)
	}
	var record struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal(engine.record, &record); err != nil {
		t.Fatal(err)
	}
	engine.key, err = hex.DecodeString(record.Key)
	if err != nil {
		t.Fatal(err)
	}
	return engine
}

// rawRealEngineAuthenticate runs one challenge-response on a fresh connection
// and returns the engine's authenticate error code ("" on success).
func rawRealEngineAuthenticate(ctx context.Context, engine *realEngine, proof func(rpcTestTranscript) []byte) (string, error) {
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "unix", engine.socket)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	if deadline, ok := ctx.Deadline(); ok {
		if err := conn.SetDeadline(deadline); err != nil {
			return "", err
		}
	}
	nonce := make([]byte, 32)
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	clientNonce := hex.EncodeToString(nonce)
	reader := bufio.NewReader(conn)
	info, err := rawRPCExchange(conn, reader, map[string]any{
		"id": "probe", "type": omorpc.CmdGetProtocolInfo, "auth": map[string]string{"client_nonce": clientNonce},
	})
	if err != nil {
		return "", err
	}
	var challenge struct {
		Data struct {
			Auth struct {
				LaunchID    string `json:"launch_id"`
				ServerNonce string `json:"server_nonce"`
				ServerProof string `json:"server_proof"`
			} `json:"auth"`
		} `json:"data"`
	}
	if err := json.Unmarshal(info, &challenge); err != nil {
		return "", err
	}
	transcript := rpcTestTranscript{
		LaunchID: challenge.Data.Auth.LaunchID, ClientNonce: clientNonce, ServerNonce: challenge.Data.Auth.ServerNonce,
	}
	if hex.EncodeToString(rpcTestServerProof(engine.key, transcript)) != challenge.Data.Auth.ServerProof {
		return "", fmt.Errorf("engine server proof does not follow the contract order: %s", info)
	}
	reply, err := rawRPCExchange(conn, reader, map[string]any{
		"id": "auth", "type": omorpc.CmdAuthenticate, "client_proof": hex.EncodeToString(proof(transcript)),
	})
	if err != nil {
		return "", err
	}
	var result struct {
		Success   bool   `json:"success"`
		ErrorCode string `json:"errorCode"`
	}
	if err := json.Unmarshal(reply, &result); err != nil {
		return "", err
	}
	if !result.Success && result.ErrorCode == "" {
		return "", fmt.Errorf("authenticate failed without an error code: %s", reply)
	}
	return result.ErrorCode, nil
}

func rawRPCExchange(conn net.Conn, reader *bufio.Reader, frame map[string]any) ([]byte, error) {
	encoded, err := json.Marshal(frame)
	if err != nil {
		return nil, err
	}
	if _, err := conn.Write(append(encoded, '\n')); err != nil {
		return nil, err
	}
	for {
		line, err := reader.ReadBytes('\n')
		if err != nil {
			return nil, errors.Join(fmt.Errorf("read reply to %v", frame["type"]), err)
		}
		var envelope struct {
			ID   string `json:"id"`
			Type string `json:"type"`
		}
		if err := json.Unmarshal(line, &envelope); err != nil {
			return nil, err
		}
		if envelope.Type == "response" && envelope.ID == frame["id"] {
			return line, nil
		}
	}
}

func withoutRPCEnv(env []string) []string {
	out := make([]string, 0, len(env))
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(name, "SENPI_RPC_") || strings.HasPrefix(name, "OMO_RPC_") ||
			name == "OMO_CODING_AGENT_DIR" || name == "SENPI_CODING_AGENT_DIR" {
			continue
		}
		out = append(out, entry)
	}
	return out
}
