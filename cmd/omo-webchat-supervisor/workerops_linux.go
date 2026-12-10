//go:build linux

package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"slices"

	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
	"golang.org/x/sys/unix"
)

// renameAt is unix.Renameat; tests replace it to prove a failed rename
// leaves the previous content intact.
var renameAt = unix.Renameat

// openParent opens the directory containing rel beneath homeFD.
func openParent(homeFD int, rel string) (int, string, error) {
	parent, base := splitRel(rel)
	if base == "" || base == "." || base == ".." {
		return -1, "", fmt.Errorf("%w: %q has no final component", privproto.ErrRejected, rel)
	}
	if parent == "" {
		parent = "."
	}
	fd, err := openBeneath(homeFD, parent, unix.O_PATH|unix.O_DIRECTORY)
	return fd, base, err
}

func requireAbsent(dirFD int, name string) error {
	var stat unix.Stat_t
	err := unix.Fstatat(dirFD, name, &stat, unix.AT_SYMLINK_NOFOLLOW)
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	return fmt.Errorf("%w: destination %q already exists", privproto.ErrRejected, name)
}

func writeFileBeneath(homeFD int, rel string, content []byte, mode uint32) error {
	parentFD, base, err := openParent(homeFD, rel)
	if err != nil {
		return err
	}
	defer unix.Close(parentFD)
	tmp := "." + base + ".tmp-" + randomHex(6)
	fd, err := createBeneath(parentFD, tmp, unix.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	file := fileFromFD(fd, tmp)
	_, err = file.Write(content)
	err = errors.Join(err, file.Chmod(os.FileMode(mode)), file.Sync(), file.Close())
	if err == nil {
		err = renameAt(parentFD, tmp, parentFD, base)
	}
	if err != nil {
		_ = unix.Unlinkat(parentFD, tmp, 0) // the temp file must not outlive a failed replace
		return fmt.Errorf("replace %q: %w", rel, err)
	}
	return syncDir(parentFD)
}

func syncDir(dirFD int) error {
	fd, err := openBeneathResolve(dirFD, ".", unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	return unix.Fsync(fd)
}

func readFileBeneath(homeFD int, rel string, maxBytes int64) ([]byte, error) {
	fd, err := openBeneath(homeFD, rel, unix.O_RDONLY|unix.O_NONBLOCK)
	if err != nil {
		return nil, err
	}
	file := fileFromFD(fd, rel)
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: %q is not a regular file", privproto.ErrRejected, rel)
	}
	if info.Size() > maxBytes {
		return nil, fmt.Errorf("%w: %q exceeds %d bytes", privproto.ErrRejected, rel, maxBytes)
	}
	content, err := io.ReadAll(io.LimitReader(file, maxBytes+1))
	if err == nil && int64(len(content)) > maxBytes {
		return nil, fmt.Errorf("%w: %q grew beyond %d bytes", privproto.ErrRejected, rel, maxBytes)
	}
	return content, err
}

func listDirBeneath(homeFD int, rel string) ([]privproto.DirEntry, error) {
	dirFD, err := openBeneath(homeFD, rel, unix.O_PATH|unix.O_DIRECTORY)
	if err != nil {
		return nil, err
	}
	defer unix.Close(dirFD)
	names, err := readDirNames(dirFD)
	if err != nil {
		return nil, err
	}
	slices.Sort(names)
	entries := make([]privproto.DirEntry, 0, len(names))
	for _, name := range names {
		var stat unix.Stat_t
		if err := unix.Fstatat(dirFD, name, &stat, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			continue
		}
		kind := map[uint32]string{unix.S_IFDIR: "dir", unix.S_IFREG: "file", unix.S_IFLNK: "symlink"}[stat.Mode&unix.S_IFMT]
		if kind != "" {
			entries = append(entries, privproto.DirEntry{Name: name, Type: kind, Size: stat.Size})
		}
	}
	return entries, nil
}

func mkdirBeneath(homeFD int, rel string, mode uint32) error {
	parentFD, base, err := openParent(homeFD, rel)
	if err != nil {
		return err
	}
	defer unix.Close(parentFD)
	err = unix.Mkdirat(parentFD, base, mode)
	if !errors.Is(err, unix.EEXIST) {
		return err
	}
	var stat unix.Stat_t
	if err := unix.Fstatat(parentFD, base, &stat, unix.AT_SYMLINK_NOFOLLOW); err != nil || stat.Mode&unix.S_IFMT != unix.S_IFDIR {
		return fmt.Errorf("%w: %q exists and is not a directory", privproto.ErrRejected, rel)
	}
	return nil
}

func removeBeneath(homeFD int, rel string, recursive bool) error {
	parentFD, base, err := openParent(homeFD, rel)
	if err != nil {
		return err
	}
	defer unix.Close(parentFD)
	return removeEntry(parentFD, base, recursive)
}

func copyIntoBeneath(homeFD int, rel string, source *os.File, mode uint32) error {
	parentFD, base, err := openParent(homeFD, rel)
	if err != nil {
		return err
	}
	defer unix.Close(parentFD)
	// The group bits become the ACL mask under a default ACL: 0o600 would
	// cancel the server's inherited read grant on adopted session copies.
	// The owning group is the user's private group.
	if mode == 0 {
		mode = 0o640
	}
	fd, err := createBeneath(parentFD, base, unix.O_WRONLY, mode)
	if err != nil {
		return err
	}
	file := fileFromFD(fd, base)
	_, err = io.Copy(file, source)
	if err = errors.Join(err, file.Sync(), file.Close()); err != nil {
		_ = unix.Unlinkat(parentFD, base, 0) // never leave a truncated copy behind
		return fmt.Errorf("copy into %q: %w", rel, err)
	}
	return nil
}
