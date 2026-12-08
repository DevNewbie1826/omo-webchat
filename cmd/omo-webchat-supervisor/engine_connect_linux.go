//go:build linux

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
	"golang.org/x/sys/unix"
)

// connectEngine dials the engine's 0600 rpc.sock as root and returns the
// connected socket for SCM_RIGHTS delivery. The rpc directory is pinned
// without symlinks; the final socket name is user-controlled, so the peer is
// authenticated by SO_PEERCRED uid before anything is handed over.
func (s *Server) connectEngine(ctx context.Context, raw json.RawMessage) (any, *os.File, error) {
	a, err := privproto.DecodeArgs[privproto.EngineArgs](raw)
	if err != nil {
		return nil, nil, err
	}
	e, ok := s.engines.get(a.EngineID)
	if !ok {
		return nil, nil, reject("engine %s is not running", a.EngineID)
	}
	homesFD, err := openTrustedDir(s.cfg.HomesDir)
	if err != nil {
		return nil, nil, err
	}
	defer unix.Close(homesFD)
	var dialer net.Dialer
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	var conn net.Conn
	for {
		rpcFD, openErr := openBeneath(homesFD, e.username+"/.omo/agent/rpc", unix.O_PATH|unix.O_DIRECTORY)
		if openErr != nil {
			if !errors.Is(openErr, unix.ENOENT) {
				return nil, nil, fmt.Errorf("open engine rpc directory: %w", openErr)
			}
		} else {
			conn, err = dialer.DialContext(ctx, "unix", fmt.Sprintf("/proc/self/fd/%d/rpc.sock", rpcFD))
			closeErr := unix.Close(rpcFD)
			if closeErr != nil {
				if conn != nil {
					if connCloseErr := conn.Close(); connCloseErr != nil {
						closeErr = errors.Join(closeErr, connCloseErr)
					}
				}
				return nil, nil, fmt.Errorf("close engine rpc directory: %w", closeErr)
			}
			if err == nil {
				break
			}
			if !errors.Is(err, unix.ENOENT) && !errors.Is(err, unix.ECONNREFUSED) {
				return nil, nil, fmt.Errorf("dial engine socket: %w", err)
			}
		}
		select {
		case <-ctx.Done():
			return nil, nil, fmt.Errorf("wait for engine socket: %w", ctx.Err())
		case <-ticker.C:
		}
	}
	defer conn.Close()
	unixConn, ok := conn.(*net.UnixConn)
	if !ok {
		return nil, nil, fmt.Errorf("engine socket is %T", conn)
	}
	peer, err := peerUID(unixConn)
	if err != nil {
		return nil, nil, err
	}
	if peer != e.uid {
		return nil, nil, reject("engine socket peer uid %d is not %s", peer, e.username)
	}
	file, err := unixConn.File() // F_DUPFD_CLOEXEC duplicate owned by the response
	if err != nil {
		return nil, nil, fmt.Errorf("export engine socket: %w", err)
	}
	return privproto.ConnectEngineResult{FDAttached: true}, file, nil
}
