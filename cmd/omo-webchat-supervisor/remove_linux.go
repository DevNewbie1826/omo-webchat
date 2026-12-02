//go:build linux

package main

import (
	"errors"
	"fmt"

	"golang.org/x/sys/unix"
)

// removeEntry deletes name inside parentFD without following symlinks:
// unlinkat removes a link itself, and directories are walked through
// descriptors opened beneath their parent on the same filesystem.
func removeEntry(parentFD int, name string, recursive bool) error {
	err := unix.Unlinkat(parentFD, name, 0)
	if err == nil {
		return nil
	}
	if !errors.Is(err, unix.EISDIR) {
		return fmt.Errorf("remove %q: %w", name, err)
	}
	if recursive {
		if err := removeChildren(parentFD, name); err != nil {
			return err
		}
	}
	if err := unix.Unlinkat(parentFD, name, unix.AT_REMOVEDIR); err != nil {
		return fmt.Errorf("remove directory %q: %w", name, err)
	}
	return nil
}

func removeChildren(parentFD int, name string) error {
	dirFD, err := openBeneathResolve(parentFD, name, unix.O_PATH|unix.O_DIRECTORY, beneathResolve|unix.RESOLVE_NO_XDEV)
	if err != nil {
		return err
	}
	defer unix.Close(dirFD)
	names, err := readDirNames(dirFD)
	if err != nil {
		return err
	}
	for _, child := range names {
		if err := removeEntry(dirFD, child, true); err != nil {
			return err
		}
	}
	return nil
}
