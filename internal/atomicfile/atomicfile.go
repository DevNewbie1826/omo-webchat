// Package atomicfile installs a complete file atomically: the bytes go to a
// temp file in the target directory, are fsynced and closed, renamed over the
// target, and the directory entry is fsynced. A failed write leaves any
// previous file untouched.
package atomicfile

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/DevNewbie1826/omo-webchat/internal/dirsync"
)

// ErrWrite classifies every failed atomic write. The underlying cause stays
// reachable through errors.Is and errors.As.
var ErrWrite = errors.New("atomicfile: write failed")

var renameFile = os.Rename

// WriteJSON marshals v with two-space indentation and installs the result at
// path with the given mode.
func WriteJSON(path string, v any, mode os.FileMode) error {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return writeError("encoding JSON", err)
	}
	return writeFile(path, raw, mode)
}

// WriteBytes atomically installs already-encoded file contents without
// transforming their bytes.
func WriteBytes(path string, raw []byte, mode os.FileMode) error {
	return writeFile(path, raw, mode)
}

func writeFile(path string, raw []byte, mode os.FileMode) error {
	dirPath := filepath.Dir(path)
	tmp, err := os.CreateTemp(dirPath, ".atomicfile-*")
	if err != nil {
		return writeError("creating temp file", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	closeOnFailure := func(op string, opErr error) error {
		if closeErr := tmp.Close(); closeErr != nil {
			return writeError(op, errors.Join(opErr, fmt.Errorf("closing temp file: %w", closeErr)))
		}
		return writeError(op, opErr)
	}
	if _, err := tmp.Write(raw); err != nil {
		return closeOnFailure("writing temp file", err)
	}
	if err := tmp.Chmod(mode); err != nil {
		return closeOnFailure("setting temp file mode", err)
	}
	if err := tmp.Sync(); err != nil {
		return closeOnFailure("syncing temp file", err)
	}
	if err := tmp.Close(); err != nil {
		return writeError("closing temp file", err)
	}
	if err := renameFile(tmpName, path); err != nil {
		return writeError("replacing target file", err)
	}
	dir, err := os.Open(dirPath)
	if err != nil {
		return writeError("opening target directory", err)
	}
	if err := dirsync.Handle(dir); err != nil {
		if closeErr := dir.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("closing target directory: %w", closeErr))
		}
		return writeError("syncing target directory", err)
	}
	if err := dir.Close(); err != nil {
		return writeError("closing target directory", err)
	}
	return nil
}

func writeError(op string, err error) error {
	return fmt.Errorf("%w: %s: %w", ErrWrite, op, err)
}
