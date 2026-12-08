//go:build linux

package main

import (
	"fmt"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// The supervisor binary re-executes itself, already dropped to the target
// uid by exec.Cmd credentials, for these helper roles. It never writes a
// wrapper into user-owned directories.
const (
	roleFileWorker = "__file-worker"
	roleEngineExec = "__engine-exec"
)

const (
	engineNproc  = 512
	engineNofile = 8192
)

// runHelperRole runs a helper role selected by args[1].
func runHelperRole(args []string) (handled bool, code int) {
	if len(args) < 2 {
		return false, 0
	}
	switch args[1] {
	case roleFileWorker:
		return true, runFileWorker(os.Stdin, os.Stdout)
	case roleEngineExec:
		return true, runEngineExec(args[2:])
	}
	return false, 0
}

// runEngineExec applies the engine rlimits and execs omo in place, so the
// engine keeps the pid, session and credentials the supervisor gave it.
func runEngineExec(argv []string) int {
	if len(argv) == 0 {
		fmt.Fprintln(os.Stderr, "engine-exec: missing argv")
		return 2
	}
	limits := map[int]uint64{unix.RLIMIT_NPROC: engineNproc, unix.RLIMIT_NOFILE: engineNofile}
	for resource, value := range limits {
		if err := unix.Setrlimit(resource, &unix.Rlimit{Cur: value, Max: value}); err != nil {
			fmt.Fprintf(os.Stderr, "engine-exec: setrlimit %d: %v\n", resource, err)
			return 2
		}
	}
	err := syscall.Exec(argv[0], argv, os.Environ())
	fmt.Fprintf(os.Stderr, "engine-exec: exec %s: %v\n", argv[0], err)
	return 127
}
