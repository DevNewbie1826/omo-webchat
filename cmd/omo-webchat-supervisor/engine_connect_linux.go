//go:build linux

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"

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
	rpcFD, err := openBeneath(homesFD, e.username+"/.omo/agent/rpc", unix.O_PATH|unix.O_DIRECTORY)
	if err != nil {
		return nil, nil, err
	}
	defer unix.Close(rpcFD)
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "unix", fmt.Sprintf("/proc/self/fd/%d/rpc.sock", rpcFD))
	if err != nil {
		return nil, nil, fmt.Errorf("dial engine socket: %w", err)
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
