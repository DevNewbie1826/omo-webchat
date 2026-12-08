//go:build linux

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"
)

func waitForSocket(path string) error {
	fd, err := unix.InotifyInit1(unix.IN_CLOEXEC)
	if err != nil {
		return fmt.Errorf("initialize socket readiness watch: %w", err)
	}
	defer unix.Close(fd)

	if _, err := unix.InotifyAddWatch(fd, filepath.Dir(path), unix.IN_CREATE|unix.IN_MOVED_TO|unix.IN_ATTRIB); err != nil {
		return fmt.Errorf("watch socket directory: %w", err)
	}

	deadline := time.Now().Add(30 * time.Second)
	poll := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
	buffer := make([]byte, 4096)
	for {
		info, err := os.Lstat(path)
		if err == nil {
			if info.Mode()&os.ModeSocket == 0 {
				return fmt.Errorf("%s exists but is not a Unix socket", path)
			}
			return nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("inspect socket %s: %w", path, err)
		}

		remaining := time.Until(deadline)
		if remaining <= 0 {
			return fmt.Errorf("timed out waiting for socket %s", path)
		}
		poll[0].Revents = 0
		ready, err := unix.Poll(poll, int(remaining.Milliseconds()))
		if err != nil {
			return fmt.Errorf("wait for socket %s: %w", path, err)
		}
		if ready == 0 {
			return fmt.Errorf("timed out waiting for socket %s", path)
		}
		if _, err := unix.Read(fd, buffer); err != nil {
			return fmt.Errorf("read socket readiness event: %w", err)
		}
	}
}
