//go:build linux

// Command omo-webchat-supervisor is the allowlisted root supervisor for
// multi-user mode: it serves only the server uid over a 0660 Unix socket and
// performs every privileged operation the server needs.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"os/signal"
	"syscall"
)

func main() {
	if handled, code := runHelperRole(os.Args); handled {
		os.Exit(code)
	}
	configPath := flag.String("config", defaultConfigPath, "root-owned supervisor config")
	flag.Parse()
	if err := run(*configPath); err != nil {
		fmt.Fprintln(os.Stderr, "omo-webchat-supervisor:", err)
		os.Exit(1)
	}
}

func run(configPath string) error {
	if os.Geteuid() != 0 {
		return errors.New("must run as root")
	}
	cfg, err := loadConfig(configPath)
	if err != nil {
		return err
	}
	uid, gid, err := serverIdentity(cfg.ServerUser)
	if err != nil {
		return err
	}
	helper, err := helperExecutable()
	if err != nil {
		return err
	}
	ln, err := listenSocket(cfg.SocketPath, gid)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	return newServer(cfg, uid, helper).Serve(ctx, ln)
}

// helperExecutable is this binary; managed users exec it for helper roles,
// so it must be world-executable.
func helperExecutable() (string, error) {
	path, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("resolve own executable: %w", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("stat own executable: %w", err)
	}
	if info.Mode().Perm()&0o001 == 0 {
		return "", fmt.Errorf("%s must be world-executable for dropped helper roles", path)
	}
	return path, nil
}

// listenSocket binds socketPath with mode 0660 owned by root:gid, replacing
// only a stale socket.
func listenSocket(socketPath string, gid int) (*net.UnixListener, error) {
	if info, err := os.Lstat(socketPath); err == nil {
		if info.Mode().Type() != os.ModeSocket {
			return nil, fmt.Errorf("%s exists and is not a socket", socketPath)
		}
		if err := os.Remove(socketPath); err != nil {
			return nil, fmt.Errorf("remove stale socket: %w", err)
		}
	}
	previous := syscall.Umask(0o117)
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: socketPath, Net: "unix"})
	syscall.Umask(previous)
	if err != nil {
		return nil, fmt.Errorf("listen %s: %w", socketPath, err)
	}
	ln.SetUnlinkOnClose(true)
	if err := os.Chown(socketPath, 0, gid); err != nil {
		ln.Close()
		return nil, fmt.Errorf("chown socket: %w", err)
	}
	if err := os.Chmod(socketPath, 0o660); err != nil {
		ln.Close()
		return nil, fmt.Errorf("chmod socket: %w", err)
	}
	return ln, nil
}
