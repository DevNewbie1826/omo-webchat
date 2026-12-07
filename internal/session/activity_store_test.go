package session

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func agentTaskStore(t *testing.T, agentDir, cwd string) string {
	t.Helper()
	location, err := resolveActivityStore(testAgentDirScope(agentDir, cwd, "durable"))
	if err != nil {
		t.Fatal(err)
	}
	tasks := filepath.Join(append([]string{location.anchor}, append(location.components, "tasks")...)...)
	if err := os.MkdirAll(tasks, 0o700); err != nil {
		t.Fatal(err)
	}
	return tasks
}

func TestOpenActivityDirectoryReadsAgentStoreThroughTraverseOnlyAgentDir(t *testing.T) {
	// Given: the server may traverse the owner's agent directory but not list it
	agentDir, cwd := filepath.Join(t.TempDir(), "agent"), t.TempDir()
	agentTaskStore(t, agentDir, cwd)
	if err := os.Chmod(agentDir, 0o300); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(agentDir, 0o700); err != nil {
			t.Errorf("restore agent directory mode: %v", err)
		}
	})

	// When
	root, err := OpenActivityDirectory(testAgentDirScope(agentDir, cwd, "durable"), "tasks")

	// Then
	if err != nil {
		t.Fatalf("open task store through traverse-only agent dir: %v", err)
	}
	if err := root.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestOpenActivityDirectoryRejectsSymlinkedProjectsDirectory(t *testing.T) {
	// Given: projects is replaced by a symlink to another store
	agentDir, cwd := filepath.Join(t.TempDir(), "agent"), t.TempDir()
	elsewhere := filepath.Join(t.TempDir(), "agent")
	agentTaskStore(t, elsewhere, cwd)
	if err := os.MkdirAll(agentDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(elsewhere, "projects"), filepath.Join(agentDir, "projects")); err != nil {
		t.Fatal(err)
	}

	// When
	_, err := OpenActivityDirectory(testAgentDirScope(agentDir, cwd, "durable"), "tasks")

	// Then
	if !errors.Is(err, ErrActivityStoreInaccessible) {
		t.Fatalf("symlinked projects directory = %v, want ErrActivityStoreInaccessible", err)
	}
}
