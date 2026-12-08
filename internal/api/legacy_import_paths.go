package api

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/DevNewbie1826/omo-webchat/internal/config"
)

func mapLegacyPath(source string, mappings []config.PathMapping) (string, bool) {
	if !filepath.IsAbs(source) {
		return "", false
	}
	source = filepath.Clean(source)
	bestLength := -1
	bestTarget, bestRelative := "", ""
	for _, mapping := range mappings {
		hostPrefix := filepath.Clean(mapping.HostPrefix)
		containerPrefix := filepath.Clean(mapping.ContainerPrefix)
		if !filepath.IsAbs(hostPrefix) || !filepath.IsAbs(containerPrefix) || !pathWithin(hostPrefix, source) {
			continue
		}
		relative, err := filepath.Rel(hostPrefix, source)
		if err != nil || filepath.IsAbs(relative) {
			continue
		}
		if len(hostPrefix) > bestLength {
			bestLength = len(hostPrefix)
			bestTarget, bestRelative = containerPrefix, relative
		}
	}
	if bestLength < 0 {
		return "", false
	}
	return filepath.Clean(filepath.Join(bestTarget, bestRelative)), true
}

func canonicalLegacyWorkspacePath(root, target string) (string, string) {
	if !filepath.IsAbs(root) || !filepath.IsAbs(target) {
		return "", "outside_root"
	}
	root, target = filepath.Clean(root), filepath.Clean(target)
	info, err := os.Lstat(target)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return "", "path_missing"
	case err != nil:
		return "", "path_unavailable"
	case info.Mode()&os.ModeSymlink != 0 || !info.IsDir():
		return "", "not_directory"
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return "", "root_unavailable"
	}
	target, err = filepath.EvalSymlinks(target)
	if err != nil {
		return "", "path_unavailable"
	}
	root, target = filepath.Clean(root), filepath.Clean(target)
	if root == target || !pathWithin(root, target) {
		return "", "outside_root"
	}
	return target, ""
}

func legacyImportDirsSeparate(stateDir, legacyStateDir string) error {
	stateAbs, err := filepath.Abs(filepath.Clean(stateDir))
	if err != nil {
		return fmt.Errorf("resolve state directory: %w", err)
	}
	legacyAbs, err := filepath.Abs(filepath.Clean(legacyStateDir))
	if err != nil {
		return fmt.Errorf("resolve legacy state directory: %w", err)
	}
	stateReal, err := canonicalPathAllowMissing(stateAbs)
	if err != nil {
		return fmt.Errorf("resolve state directory: %w", err)
	}
	legacyReal, err := canonicalPathAllowMissing(legacyAbs)
	if err != nil {
		return fmt.Errorf("resolve legacy state directory: %w", err)
	}
	stateReal, legacyReal = filepath.Clean(stateReal), filepath.Clean(legacyReal)
	if pathWithin(stateReal, legacyReal) || pathWithin(legacyReal, stateReal) {
		return errors.New("legacy and target state directories must be separate")
	}
	return nil
}
