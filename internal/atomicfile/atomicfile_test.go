package atomicfile

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

type sample struct {
	Name string `json:"name"`
}

func TestWriteJSONSuccess(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")

	if err := WriteJSON(path, sample{Name: "ok"}, 0o600); err != nil {
		t.Fatalf("WriteJSON: %v", err)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(raw), "{\n  \"name\": \"ok\"\n}"; got != want {
		t.Fatalf("content = %q, want %q", got, want)
	}
	var back sample
	if err := json.Unmarshal(raw, &back); err != nil || back.Name != "ok" {
		t.Fatalf("decode = %+v, %v", back, err)
	}

	if runtime.GOOS != "windows" {
		fi, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if perm := fi.Mode().Perm(); perm != 0o600 {
			t.Fatalf("mode = %o, want 600", perm)
		}
		t.Logf("content=%q mode=%#o", raw, fi.Mode().Perm())
	}
	assertOnlyFile(t, dir, "state.json")
}

// TestWriteJSONRenameFailureKeepsOldFile pins the key promise: a failure while
// installing the new bytes leaves the previous file byte-for-byte intact and
// leaves no temporary file behind.
func TestWriteJSONRenameFailureKeepsOldFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	old := []byte(`{"name":"old"}`)
	if err := os.WriteFile(path, old, 0o600); err != nil {
		t.Fatal(err)
	}

	renameErr := errors.New("injected rename failure")
	orig := renameFile
	renameFile = func(string, string) error { return renameErr }
	t.Cleanup(func() { renameFile = orig })

	err := WriteJSON(path, sample{Name: "new"}, 0o600)
	if err == nil {
		t.Fatal("WriteJSON succeeded, want rename failure")
	}
	if !errors.Is(err, ErrWrite) {
		t.Fatalf("error = %v, want ErrWrite", err)
	}
	if !errors.Is(err, renameErr) {
		t.Fatalf("error = %v, want wrapped rename cause", err)
	}

	raw, readErr := os.ReadFile(path)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if string(raw) != string(old) {
		t.Fatalf("old file changed: %q, want %q", raw, old)
	}
	assertOnlyFile(t, dir, "state.json")
}

// TestWriteJSONUnwritableDirKeepsOldFile is the documented failure probe: a
// 0500 parent directory makes the operation fail, and the existing state file
// must survive unchanged with the permission cause preserved.
func TestWriteJSONUnwritableDirKeepsOldFile(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permission-based fault injection is ineffective as root")
	}
	if runtime.GOOS == "windows" {
		t.Skip("os.Chmod cannot revoke directory writes on Windows")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	old := []byte(`{"name":"old"}`)
	if err := os.WriteFile(path, old, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o700) })

	err := WriteJSON(path, sample{Name: "new"}, 0o600)
	if err == nil {
		t.Fatal("WriteJSON succeeded, want permission failure")
	}
	if !errors.Is(err, ErrWrite) {
		t.Fatalf("error = %v, want ErrWrite", err)
	}
	if !errors.Is(err, os.ErrPermission) {
		t.Fatalf("error = %v, want wrapped permission cause", err)
	}

	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	raw, readErr := os.ReadFile(path)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if string(raw) != string(old) {
		t.Fatalf("old file changed: %q, want %q", raw, old)
	}
	t.Logf("error=%v content=%q", err, raw)
	assertOnlyFile(t, dir, "state.json")
}

func TestWriteJSONEncodeFailureWritesNothing(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")

	err := WriteJSON(path, make(chan int), 0o600)
	if !errors.Is(err, ErrWrite) {
		t.Fatalf("error = %v, want ErrWrite", err)
	}
	if _, statErr := os.Stat(path); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("target exists after encode failure: %v", statErr)
	}
	assertOnlyFile(t, dir)
}

func assertOnlyFile(t *testing.T, dir string, want ...string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != len(want) {
		t.Fatalf("dir contains %d entries, want %d: %v", len(entries), len(want), entries)
	}
	for i, name := range want {
		if entries[i].Name() != name {
			t.Fatalf("dir entry %d = %q, want %q", i, entries[i].Name(), name)
		}
	}
}
