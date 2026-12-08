package api

import (
	"os"
	"path/filepath"
	"strings"
)

func (s *Server) strictProjectPaths() bool {
	return s.cfg != nil && (s.cfg.OIDCIssuer != "" || s.cfg.MultiUser)
}

func (s *Server) projectPathOverlaps(path string) (bool, error) {
	candidate, err := filepath.Abs(filepath.Clean(path))
	if err != nil {
		return false, err
	}
	for _, workspace := range s.cursors.ListWorkspaces() {
		existing, err := filepath.Abs(filepath.Clean(workspace.Path))
		if err != nil {
			return false, err
		}
		candidateInfo, candidateErr := os.Stat(candidate)
		if candidateErr != nil && !os.IsNotExist(candidateErr) {
			return false, candidateErr
		}
		existingInfo, existingErr := os.Stat(existing)
		if existingErr != nil && !os.IsNotExist(existingErr) {
			return false, existingErr
		}
		if existingErr == nil {
			overlaps, err := pathHasFileIdentity(candidate, existingInfo)
			if err != nil {
				return false, err
			}
			if overlaps {
				return true, nil
			}
		}
		if candidateErr == nil {
			overlaps, err := pathHasFileIdentity(existing, candidateInfo)
			if err != nil {
				return false, err
			}
			if overlaps {
				return true, nil
			}
		}
	}
	return false, nil
}

func pathHasFileIdentity(path string, target os.FileInfo) (bool, error) {
	for current := filepath.Clean(path); ; current = filepath.Dir(current) {
		info, err := os.Stat(current)
		if err == nil && os.SameFile(info, target) {
			return true, nil
		}
		if err != nil && !os.IsNotExist(err) {
			return false, err
		}
		parent := filepath.Dir(current)
		if parent == current {
			return false, nil
		}
	}
}

func (s *Server) resolvePath(p string) (string, error) {
	if strings.TrimSpace(p) == "" {
		return s.cfg.Root, nil
	}
	cleaned := filepath.Clean(p)
	if !filepath.IsAbs(cleaned) {
		cleaned = filepath.Join(s.cfg.Root, cleaned)
	}
	resolved, err := filepath.EvalSymlinks(cleaned)
	if err != nil {
		return "", err
	}
	if resolved != s.cfg.Root && !strings.HasPrefix(resolved, s.cfg.Root+string(filepath.Separator)) {
		return "", errOutsideRoot
	}
	return resolved, nil
}

func (s *Server) projectPathIsSymlink(path string) (bool, error) {
	candidate := filepath.Clean(path)
	if !filepath.IsAbs(candidate) {
		candidate = filepath.Join(s.cfg.Root, candidate)
	}
	info, err := os.Lstat(candidate)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return info.Mode()&os.ModeSymlink != 0, nil
}

func (s *Server) pathUsesProjectACL(path string) bool {
	if s.cursors == nil {
		return false
	}
	for _, workspace := range s.cursors.ListWorkspaces() {
		relative, err := filepath.Rel(workspace.Path, path)
		if err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

func (s *Server) resolveProjectFolderPath(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return s.cfg.Root, nil
	}
	candidate := filepath.Clean(path)
	if !filepath.IsAbs(candidate) {
		candidate = filepath.Join(s.cfg.Root, candidate)
	}
	if _, err := os.Lstat(candidate); err == nil {
		return s.resolvePath(candidate)
	} else if !os.IsNotExist(err) {
		return "", err
	}
	parent, err := s.resolvePath(filepath.Dir(candidate))
	if err != nil {
		return "", err
	}
	return filepath.Join(parent, filepath.Base(candidate)), nil
}

var errOutsideRoot = &pathError{msg: "path is outside the allowed root"}

type pathError struct{ msg string }

func (e *pathError) Error() string { return e.msg }
