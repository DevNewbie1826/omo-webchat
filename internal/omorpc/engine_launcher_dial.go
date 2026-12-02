package omorpc

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

func (l *EngineLauncher) connect(ctx context.Context, engine *launchedEngine) (*Client, error) {
	agentDir := filepath.Join(engine.account.Home, ".omo", "agent")
	socketPath := filepath.Join(agentDir, "rpc", "rpc.sock")
	if err := waitForEngineSocket(ctx, socketPath, l.ready); err != nil {
		return nil, err
	}
	cfg := l.client
	engineID := engine.id
	location := engineKeyLocation{
		username: engine.account.Username,
		rpcDir:   filepath.Join(agentDir, "rpc"),
		pid:      engine.pid,
	}
	cfg.AuthKey = func(ctx context.Context, launchID string) ([]byte, bool, error) {
		return l.engineKey(ctx, location, launchID)
	}
	cfg.Dial = func(ctx context.Context) (net.Conn, error) {
		file, err := l.supervisor.ConnectEngine(ctx, privproto.EngineArgs{EngineID: engineID})
		if err != nil {
			return nil, fmt.Errorf("supervisor connect-engine: %w", err)
		}
		conn, err := net.FileConn(file)
		closeErr := file.Close()
		if err != nil {
			return nil, errors.Join(fmt.Errorf("open brokered engine connection: %w", err), closeErr)
		}
		if closeErr != nil {
			return nil, errors.Join(fmt.Errorf("close received engine descriptor: %w", closeErr), conn.Close())
		}
		uid, err := l.peerUID(conn)
		if err != nil {
			return nil, errors.Join(fmt.Errorf("%w: read engine peer uid: %w", ErrDaemonNotOwned, err), conn.Close())
		}
		if uid != engine.account.UID {
			return nil, errors.Join(fmt.Errorf("%w: engine peer uid %d does not match account uid %d",
				ErrDaemonNotOwned, uid, engine.account.UID), conn.Close())
		}
		return conn, nil
	}
	return DialWithConfig(ctx, socketPath, cfg)
}

type engineKeyLocation struct {
	username string
	rpcDir   string
	pid      int
}

type engineRPCKeyRecord struct {
	Version      int             `json:"version"`
	LaunchID     string          `json:"launch_id"`
	Key          string          `json:"key"`
	PID          int             `json:"pid"`
	ProcessStart json.RawMessage `json:"process_start"`
	Endpoint     string          `json:"endpoint"`
	CreatedAt    string          `json:"created_at"`
}

func (l *EngineLauncher) engineKey(ctx context.Context, location engineKeyLocation, launchID string) ([]byte, bool, error) {
	if !validRPCLaunchID(launchID) {
		return nil, false, errors.New("omorpc: invalid RPC launch ID")
	}
	rpcEntries, err := l.supervisor.ListDirAs(ctx, privproto.ListDirAsArgs{
		Username: location.username,
		Path:     location.rpcDir,
	})
	if err != nil {
		return nil, false, fmt.Errorf("omorpc: list engine rpc directory: %w", err)
	}
	keysDir := filepath.Join(location.rpcDir, "keys")
	keysDirectoryPresent := false
	for _, entry := range rpcEntries.Entries {
		if entry.Name == "keys" {
			if entry.Type != "dir" {
				return nil, false, errors.New("omorpc: RPC key root is not a directory")
			}
			keysDirectoryPresent = true
		}
	}
	if !keysDirectoryPresent {
		return nil, false, nil
	}
	keyEntries, err := l.supervisor.ListDirAs(ctx, privproto.ListDirAsArgs{
		Username: location.username,
		Path:     keysDir,
	})
	if err != nil {
		return nil, false, fmt.Errorf("omorpc: list engine RPC key root: %w", err)
	}
	keyPath := filepath.Join(keysDir, launchID)
	keyPresent := false
	for _, entry := range keyEntries.Entries {
		if entry.Name == launchID {
			if entry.Type != "file" {
				return nil, false, errors.New("omorpc: RPC key record is not a regular file")
			}
			keyPresent = true
		}
	}
	if !keyPresent {
		return nil, false, nil
	}
	result, err := l.supervisor.ReadFileAs(ctx, privproto.ReadFileAsArgs{
		Username: location.username,
		Path:     keyPath,
		MaxBytes: 4096,
	})
	if err != nil {
		return nil, false, fmt.Errorf("omorpc: read engine RPC key record: %w", err)
	}
	recordBytes, err := base64.StdEncoding.DecodeString(result.ContentBase64)
	if err != nil {
		return nil, false, fmt.Errorf("omorpc: decode engine RPC key record: %w", err)
	}
	key, err := decodeEngineRPCKey(recordBytes, launchID, location.pid)
	if err != nil {
		return nil, false, err
	}
	return key, true, nil
}

func decodeEngineRPCKey(data []byte, expectedLaunchID string, expectedPID int) ([]byte, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var record engineRPCKeyRecord
	if err := decoder.Decode(&record); err != nil {
		return nil, fmt.Errorf("omorpc: decode engine RPC key record: %w", err)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return nil, errors.New("omorpc: engine RPC key record has trailing data")
	}
	if record.Version != 1 || record.LaunchID != expectedLaunchID ||
		expectedPID <= 1 || record.PID != expectedPID || record.Endpoint == "" ||
		record.CreatedAt == "" || len(record.ProcessStart) == 0 {
		return nil, errors.New("omorpc: engine RPC key record identity mismatch")
	}
	createdAt, err := time.Parse(time.RFC3339Nano, record.CreatedAt)
	if err != nil {
		return nil, fmt.Errorf("omorpc: engine RPC key record has invalid creation time: %w", err)
	}
	_, offset := createdAt.Zone()
	if offset != 0 {
		return nil, errors.New("omorpc: engine RPC key record creation time is not UTC")
	}
	if string(record.ProcessStart) != "null" {
		var processStart string
		if err := json.Unmarshal(record.ProcessStart, &processStart); err != nil || processStart == "" {
			return nil, errors.New("omorpc: engine RPC key record has invalid process start")
		}
	}
	if len(record.Key) != 2*32 || strings.ToLower(record.Key) != record.Key {
		return nil, errors.New("omorpc: engine RPC key must be 32-byte lowercase hexadecimal")
	}
	key, err := hex.DecodeString(record.Key)
	if err != nil || len(key) != 32 {
		return nil, errors.New("omorpc: engine RPC key must be 32-byte lowercase hexadecimal")
	}
	return key, nil
}

func waitForEngineSocket(ctx context.Context, path string, timeout time.Duration) error {
	readyCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		info, err := os.Lstat(path)
		if err == nil {
			if info.Mode()&os.ModeSocket == 0 {
				return fmt.Errorf("omorpc: engine endpoint %s is not a socket", path)
			}
			return nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("omorpc: inspect engine endpoint %s: %w", path, err)
		}
		select {
		case <-readyCtx.Done():
			return fmt.Errorf("omorpc: wait for engine endpoint %s: %w", path, readyCtx.Err())
		case <-ticker.C:
		}
	}
}
