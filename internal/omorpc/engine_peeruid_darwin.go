//go:build darwin

package omorpc

import (
	"errors"
	"fmt"
	"net"
	"syscall"

	"golang.org/x/sys/unix"
)

func connectionPeerUID(conn net.Conn) (int, error) {
	syscallConn, ok := conn.(syscall.Conn)
	if !ok {
		return 0, errors.New("connection does not expose a file descriptor")
	}
	raw, err := syscallConn.SyscallConn()
	if err != nil {
		return 0, fmt.Errorf("get peer uid socket: %w", err)
	}
	uid := -1
	var socketErr error
	if err := raw.Control(func(fd uintptr) {
		credentials, err := unix.GetsockoptXucred(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
		if err != nil {
			socketErr = err
			return
		}
		uid = int(credentials.Uid)
	}); err != nil {
		return 0, fmt.Errorf("control peer uid socket: %w", err)
	}
	if socketErr != nil {
		return 0, fmt.Errorf("read peer uid: %w", socketErr)
	}
	if uid < 0 {
		return 0, fmt.Errorf("invalid peer uid %d", uid)
	}
	return uid, nil
}
