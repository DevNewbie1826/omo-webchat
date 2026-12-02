package main

import (
	"archive/zip"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

const (
	maxZipBytes   = 50 << 20
	maxZipEntries = 10000
)

type zipEntry struct {
	name string
	dir  bool
	exec bool
	file *zip.File
}

// planZip validates every entry before anything is written: relative clean
// names without "..", only regular files and directories, and a declared
// uncompressed total within maxZipBytes (extraction re-enforces the budget on
// actual bytes).
func planZip(reader *zip.Reader) ([]zipEntry, error) {
	if len(reader.File) > maxZipEntries {
		return nil, fmt.Errorf("%w: zip has more than %d entries", privproto.ErrRejected, maxZipEntries)
	}
	var total uint64
	entries := make([]zipEntry, 0, len(reader.File))
	for _, file := range reader.File {
		name, err := zipEntryName(file.Name)
		if err != nil {
			return nil, err
		}
		mode := file.Mode()
		isDir := mode.IsDir() || strings.HasSuffix(file.Name, "/")
		if !isDir && !mode.IsRegular() {
			return nil, fmt.Errorf("%w: zip entry %q is not a regular file or directory", privproto.ErrRejected, file.Name)
		}
		total += file.UncompressedSize64
		if total > maxZipBytes {
			return nil, fmt.Errorf("%w: zip expands beyond %d bytes", privproto.ErrRejected, maxZipBytes)
		}
		entries = append(entries, zipEntry{name: name, dir: isDir, exec: mode.Perm()&0o100 != 0, file: file})
	}
	return entries, nil
}

func zipEntryName(raw string) (string, error) {
	name := strings.TrimSuffix(raw, "/")
	switch {
	case name == "" || strings.ContainsAny(name, "\\\x00"):
		return "", fmt.Errorf("%w: invalid zip entry name %q", privproto.ErrRejected, raw)
	case strings.HasPrefix(name, "/"):
		return "", fmt.Errorf("%w: absolute zip entry %q", privproto.ErrRejected, raw)
	case slices.Contains(strings.Split(name, "/"), ".."):
		return "", fmt.Errorf("%w: zip entry %q escapes with ..", privproto.ErrRejected, raw)
	case path.Clean(name) != name:
		return "", fmt.Errorf("%w: unclean zip entry %q", privproto.ErrRejected, raw)
	}
	return name, nil
}
