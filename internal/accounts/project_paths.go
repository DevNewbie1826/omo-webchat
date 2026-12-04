package accounts

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/DevNewbie1826/omo-webchat/internal/cursorstore"
)

var ErrProjectPathOverlap = errors.New("accounts: project path overlaps or follows a symlink")

func (m *Manager) ensureProjectFolder(workspace cursorstore.Workspace, projects []cursorstore.Workspace) error {
	if err := m.validateProjectFolder(workspace, projects); err != nil {
		return err
	}
	rootPath, err := filepath.Abs(filepath.Clean(m.rootDir))
	if err != nil {
		return err
	}
	target, err := filepath.Abs(filepath.Clean(workspace.Path))
	if err != nil {
		return err
	}
	relative, err := filepath.Rel(rootPath, target)
	if err != nil {
		return fmt.Errorf("%w: resolve project folder", ErrProjectPathOverlap)
	}
	root, err := os.OpenRoot(rootPath)
	if err != nil {
		return fmt.Errorf("open project root: %w", err)
	}
	defer root.Close()
	parent, err := root.OpenRoot(filepath.Dir(relative))
	if err != nil {
		return fmt.Errorf("%w: open project parent: %w", ErrProjectPathOverlap, err)
	}
	defer parent.Close()
	expectedParent, err := os.Stat(filepath.Dir(target))
	if err != nil {
		return fmt.Errorf("inspect project parent: %w", err)
	}
	openedParent, err := parent.Open(".")
	if err != nil {
		return fmt.Errorf("inspect pinned project parent: %w", err)
	}
	actualParent, statErr := openedParent.Stat()
	closeErr := openedParent.Close()
	if statErr != nil || closeErr != nil {
		return errors.Join(statErr, closeErr)
	}
	if !os.SameFile(expectedParent, actualParent) {
		return fmt.Errorf("%w: project parent changed during setup", ErrProjectPathOverlap)
	}
	leaf := filepath.Base(relative)
	info, err := os.Lstat(target)
	if errors.Is(err, os.ErrNotExist) {
		if err := parent.Mkdir(leaf, 0o775); err != nil {
			return fmt.Errorf("create project folder: %w", err)
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect project folder: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return fmt.Errorf("%w: project folder is not a real directory", ErrProjectPathOverlap)
	}
	return nil
}

func (m *Manager) validateProjectFolder(workspace cursorstore.Workspace, projects []cursorstore.Workspace) error {
	root, err := filepath.Abs(filepath.Clean(m.rootDir))
	if err != nil {
		return fmt.Errorf("resolve project root: %w", err)
	}
	target, err := filepath.Abs(filepath.Clean(workspace.Path))
	if err != nil {
		return fmt.Errorf("resolve project path: %w", err)
	}
	relative, err := filepath.Rel(root, target)
	if err != nil || relative == "." || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return fmt.Errorf("%w: project is outside the configured root", ErrProjectPathOverlap)
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(target))
	if err != nil || parent != filepath.Dir(target) {
		return fmt.Errorf("%w: project parent is missing or symlinked", ErrProjectPathOverlap)
	}
	for _, other := range projects {
		if other.ID == workspace.ID {
			continue
		}
		if pathsOverlap(target, filepath.Clean(other.Path)) {
			return fmt.Errorf("%w: %s and %s", ErrProjectPathOverlap, workspace.ID, other.ID)
		}
	}
	info, err := os.Lstat(target)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("inspect project folder: %w", err)
	}
	if err == nil && (info.Mode()&os.ModeSymlink != 0 || !info.IsDir()) {
		return fmt.Errorf("%w: project folder is not a real directory", ErrProjectPathOverlap)
	}
	return nil
}

func pathsOverlap(left, right string) bool {
	left = filepath.Clean(left)
	right = filepath.Clean(right)
	leftRel, leftErr := filepath.Rel(left, right)
	rightRel, rightErr := filepath.Rel(right, left)
	if leftErr == nil && (leftRel == "." || leftRel != ".." && !strings.HasPrefix(leftRel, ".."+string(filepath.Separator))) {
		return true
	}
	if rightErr == nil && (rightRel == "." || rightRel != ".." && !strings.HasPrefix(rightRel, ".."+string(filepath.Separator))) {
		return true
	}
	leftInfo, leftStatErr := os.Stat(left)
	rightInfo, rightStatErr := os.Stat(right)
	return leftStatErr == nil && rightStatErr == nil && os.SameFile(leftInfo, rightInfo)
}
