//go:build linux

package main

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
	"golang.org/x/sys/unix"
)

// extractZipBeneath extracts into a temp dir beside dst, then renames it into
// place with RENAME_NOREPLACE; any failure removes the temp tree.
func extractZipBeneath(homeFD int, dstRel string, reader *zip.Reader) (err error) {
	entries, err := planZip(reader)
	if err != nil {
		return err
	}
	parentFD, base, err := openParent(homeFD, dstRel)
	if err != nil {
		return err
	}
	defer unix.Close(parentFD)
	if err := requireAbsent(parentFD, base); err != nil {
		return err
	}
	tmp := ".zip-" + randomHex(6)
	if err := unix.Mkdirat(parentFD, tmp, 0o700); err != nil {
		return fmt.Errorf("create extraction dir: %w", err)
	}
	defer func() {
		if err != nil {
			_ = removeEntry(parentFD, tmp, true) // best-effort cleanup; err already reports the failure
		}
	}()
	tmpFD, err := openBeneath(parentFD, tmp, unix.O_PATH|unix.O_DIRECTORY)
	if err != nil {
		return err
	}
	defer unix.Close(tmpFD)
	budget := int64(maxZipBytes)
	for _, entry := range entries {
		if err := extractEntry(tmpFD, entry, &budget); err != nil {
			return err
		}
	}
	if err := unix.Fchmodat(parentFD, tmp, 0o755, 0); err != nil {
		return fmt.Errorf("chmod extraction dir: %w", err)
	}
	if err := unix.Renameat2(parentFD, tmp, parentFD, base, unix.RENAME_NOREPLACE); err != nil {
		return fmt.Errorf("move extraction into place: %w", err)
	}
	return nil
}

func extractEntry(rootFD int, entry zipEntry, budget *int64) error {
	if entry.dir {
		dirFD, err := mkdirAllBeneath(rootFD, entry.name)
		if err == nil {
			unix.Close(dirFD)
		}
		return err
	}
	parent, base := splitRel(entry.name)
	dirFD, err := mkdirAllBeneath(rootFD, parent)
	if err != nil {
		return err
	}
	defer unix.Close(dirFD)
	mode := uint32(0o644)
	if entry.exec {
		mode = 0o755
	}
	fd, err := createBeneath(dirFD, base, unix.O_WRONLY, mode)
	if err != nil {
		return err
	}
	file := fileFromFD(fd, base)
	defer file.Close()
	content, err := entry.file.Open()
	if err != nil {
		return fmt.Errorf("open zip entry %q: %w", entry.name, err)
	}
	defer content.Close()
	written, err := io.Copy(file, io.LimitReader(content, *budget+1))
	*budget -= written
	if *budget < 0 {
		return fmt.Errorf("%w: zip expands beyond %d bytes", privproto.ErrRejected, maxZipBytes)
	}
	return err
}

// mkdirAllBeneath creates each component of rel beneath rootFD, re-opening
// every level without symlinks, and returns the final directory descriptor.
func mkdirAllBeneath(rootFD int, rel string) (int, error) {
	current, err := openBeneath(rootFD, ".", unix.O_PATH|unix.O_DIRECTORY)
	if err != nil || rel == "" {
		return current, err
	}
	for _, component := range strings.Split(rel, "/") {
		if err := unix.Mkdirat(current, component, 0o755); err != nil && !errors.Is(err, unix.EEXIST) {
			unix.Close(current)
			return -1, fmt.Errorf("create %q: %w", component, err)
		}
		next, err := openBeneath(current, component, unix.O_PATH|unix.O_DIRECTORY)
		unix.Close(current)
		if err != nil {
			return -1, err
		}
		current = next
	}
	return current, nil
}
