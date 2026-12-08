package api

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

type scopedFS struct {
	root     *os.Root
	base     string
	relative string
}

func openScopedFS(base, path string) (scopedFS, error) {
	base, err := filepath.EvalSymlinks(base)
	if err != nil {
		return scopedFS{}, err
	}
	relative, err := resolvePathWithin(base, path)
	if err != nil {
		return scopedFS{}, err
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		return scopedFS{}, err
	}
	return scopedFS{root: root, base: base, relative: relative}, nil
}

// resolvePathWithin resolves a path lexically and checks its existing
// symlink-resolved ancestor. Operations must still use the returned path
// through the corresponding os.Root so a later symlink change cannot escape.
func resolvePathWithin(base, path string) (string, error) {
	base, err := filepath.EvalSymlinks(base)
	if err != nil {
		return "", err
	}
	candidate := path
	if !filepath.IsAbs(candidate) {
		candidate = filepath.Join(base, candidate)
	}
	candidate = filepath.Clean(candidate)
	var missing []string
	for current := candidate; ; current = filepath.Dir(current) {
		resolved, evalErr := filepath.EvalSymlinks(current)
		if evalErr == nil {
			for i := len(missing) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, missing[i])
			}
			candidate = resolved
			break
		}
		if !errors.Is(evalErr, fs.ErrNotExist) {
			return "", evalErr
		}
		parent := filepath.Dir(current)
		if parent == current {
			return "", evalErr
		}
		missing = append(missing, filepath.Base(current))
	}

	relative, err := filepath.Rel(base, candidate)
	if err != nil {
		return "", errOutsideRoot
	}
	relative = filepath.Clean(relative)
	if relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return "", errOutsideRoot
	}
	return relative, nil
}

func (p scopedFS) displayPath() string {
	if p.relative == "." {
		return p.base
	}
	return filepath.Join(p.base, p.relative)
}
