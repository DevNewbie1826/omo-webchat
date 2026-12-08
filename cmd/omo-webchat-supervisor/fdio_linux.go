//go:build linux

package main

// Descriptor invariant: this file is the only place that creates raw file
// descriptors, and every one is close-on-exec from creation (O_CLOEXEC). A root-opened descriptor can therefore reach a child only
// through that child's own exec.Cmd.ExtraFiles. nocloexec_test.go enforces
// this statically for the whole package.

import (
	"errors"
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

// beneathResolve confines openat2 resolution to the starting directory and
// refuses every symlink, including magic links, in any component.
const beneathResolve = unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_MAGICLINKS

// openBeneath resolves rel beneath dirFD with openat2 and never follows a
// symlink: RESOLVE_NO_SYMLINKS fails any symlink component, the trailing one
// included, with ELOOP. O_NOFOLLOW is added only without O_PATH, because
// O_PATH|O_NOFOLLOW would instead return a descriptor of the link itself.
func openBeneath(dirFD int, rel string, flags int) (int, error) {
	return openBeneathResolve(dirFD, rel, flags, beneathResolve)
}

func openBeneathResolve(dirFD int, rel string, flags int, resolve uint64) (int, error) {
	if flags&unix.O_PATH == 0 {
		flags |= unix.O_NOFOLLOW
	}
	how := unix.OpenHow{Flags: uint64(flags | unix.O_CLOEXEC), Mode: 0, Resolve: resolve}
	for {
		fd, err := unix.Openat2(dirFD, rel, &how)
		if errors.Is(err, unix.EINTR) || errors.Is(err, unix.EAGAIN) {
			continue
		}
		if err != nil {
			return -1, fmt.Errorf("open %q without symlinks: %w", rel, err)
		}
		return fd, nil
	}
}

// createBeneath creates a new file named name directly inside dirFD. The
// final component is never followed and must not already exist.
func createBeneath(dirFD int, name string, flags int, mode uint32) (int, error) {
	how := unix.OpenHow{
		Flags:   uint64(flags | unix.O_CREAT | unix.O_EXCL | unix.O_NOFOLLOW | unix.O_CLOEXEC),
		Mode:    uint64(mode),
		Resolve: beneathResolve,
	}
	fd, err := unix.Openat2(dirFD, name, &how)
	if err != nil {
		return -1, fmt.Errorf("create %q: %w", name, err)
	}
	return fd, nil
}

// openTrustedDir opens a configured, root-owned absolute directory (homesDir,
// rootDir, stateDir, legacyAgentDir) as the anchor for openBeneath. Its own
// components are administrator-controlled, so plain path resolution is
// acceptable; the final component still must not be a symlink.
func openTrustedDir(path string) (int, error) {
	fd, err := unix.Open(path, unix.O_PATH|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, fmt.Errorf("open configured directory %s: %w", path, err)
	}
	return fd, nil
}

// fileFromFD wraps fd for exec.Cmd.ExtraFiles or io; the *os.File owns fd.
func fileFromFD(fd int, name string) *os.File { return os.NewFile(uintptr(fd), name) }

// readDirNames lists a directory descriptor with getdents64 on a
// close-on-exec duplicate, so the caller keeps fd and its offset untouched.
func readDirNames(dirFD int) ([]string, error) {
	listFD, err := openBeneathResolve(dirFD, ".", unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		return nil, err
	}
	defer unix.Close(listFD)
	var names []string
	buf := make([]byte, 32<<10)
	for {
		n, err := unix.Getdents(listFD, buf)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("read directory: %w", err)
		}
		if n == 0 {
			return names, nil
		}
		_, _, names = unix.ParseDirent(buf[:n], -1, names)
	}
}
