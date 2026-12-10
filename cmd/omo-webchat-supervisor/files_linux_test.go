//go:build linux

package main

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
	"golang.org/x/sys/unix"
)

func openDirFD(t *testing.T, path string) int {
	t.Helper()
	fd, err := unix.Open(path, unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { unix.Close(fd) })
	return fd
}

func Test_writeFileBeneath_replaces_atomically_and_keeps_old_content_when_rename_fails(t *testing.T) {
	home := t.TempDir()
	homeFD := openDirFD(t, home)
	target := filepath.Join(home, "settings.json")
	os.WriteFile(target, []byte("old"), 0o600)
	if err := writeFileBeneath(homeFD, "settings.json", []byte("new"), 0o640); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(target); string(data) != "new" {
		t.Fatalf("content = %q", data)
	}
	if info, _ := os.Stat(target); info.Mode().Perm() != 0o640 {
		t.Fatalf("mode = %o", info.Mode().Perm())
	}
	renameAt = func(int, string, int, string) error { return unix.EIO }
	t.Cleanup(func() { renameAt = unix.Renameat })
	if err := writeFileBeneath(homeFD, "settings.json", []byte("newer"), 0o600); err == nil {
		t.Fatal("write succeeded although rename failed")
	}
	if data, _ := os.ReadFile(target); string(data) != "new" {
		t.Fatalf("failed replace changed content to %q", data)
	}
	entries, _ := os.ReadDir(home)
	if len(entries) != 1 {
		t.Fatalf("temp file left behind: %v", entries)
	}
}

func Test_worker_ops_never_follow_a_symlinked_component(t *testing.T) {
	base := t.TempDir()
	home, outside := filepath.Join(base, "home"), filepath.Join(base, "outside")
	os.MkdirAll(home, 0o755)
	os.MkdirAll(outside, 0o755)
	os.WriteFile(filepath.Join(outside, "secret"), []byte("secret"), 0o644)
	os.Symlink(outside, filepath.Join(home, "link"))
	os.Symlink(filepath.Join(outside, "secret"), filepath.Join(home, "leaf"))
	homeFD := openDirFD(t, home)
	source, _ := os.Open(filepath.Join(outside, "secret"))
	defer source.Close()
	zipData := buildZip(t, map[string]string{"skill/SKILL.md": "x"})
	reader, _ := zip.NewReader(bytes.NewReader(zipData), int64(len(zipData)))
	ops := map[string]func() error{
		"write-file-as":   func() error { return writeFileBeneath(homeFD, "link/new", []byte("x"), 0o600) },
		"read-file-as":    func() error { _, err := readFileBeneath(homeFD, "link/secret", 100); return err },
		"read final leaf": func() error { _, err := readFileBeneath(homeFD, "leaf", 100); return err },
		"list-dir-as":     func() error { _, err := listDirBeneath(homeFD, "link"); return err },
		"mkdir-as":        func() error { return mkdirBeneath(homeFD, "link/dir", 0o700) },
		"remove-as":       func() error { return removeBeneath(homeFD, "link/secret", false) },
		"copy-file-as":    func() error { return copyIntoBeneath(homeFD, "link/copy", source, 0) },
		"extract-zip-as":  func() error { return extractZipBeneath(homeFD, "link/skills", reader) },
		"clone-as":        func() error { return execClone(homeFD, workerRequest{Dst: "link/repo", GitPath: "/bin/false"}) },
	}
	for name, op := range ops {
		t.Run(name, func(t *testing.T) {
			if err := op(); !errors.Is(err, unix.ELOOP) {
				t.Fatalf("error = %v, want ELOOP", err)
			}
		})
	}
	entries, _ := os.ReadDir(outside)
	if data, _ := os.ReadFile(filepath.Join(outside, "secret")); len(entries) != 1 || string(data) != "secret" {
		t.Fatalf("outside changed: %v %q", entries, data)
	}
}

func Test_worker_ops_reject_non_regular_reads_existing_destinations_and_oversize(t *testing.T) {
	home := t.TempDir()
	homeFD := openDirFD(t, home)
	os.Mkdir(filepath.Join(home, "dir"), 0o755)
	unix.Mkfifo(filepath.Join(home, "fifo"), 0o600)
	os.WriteFile(filepath.Join(home, "big"), bytes.Repeat([]byte("a"), 2048), 0o600)
	os.WriteFile(filepath.Join(home, "exists"), nil, 0o600)
	source, _ := os.Open(filepath.Join(home, "big"))
	defer source.Close()
	for name, op := range map[string]func() error{
		"read directory": func() error { _, err := readFileBeneath(homeFD, "dir", 100); return err },
		"read fifo":      func() error { _, err := readFileBeneath(homeFD, "fifo", 100); return err },
		"read oversize":  func() error { _, err := readFileBeneath(homeFD, "big", 1024); return err },
		"mkdir on file":  func() error { return mkdirBeneath(homeFD, "exists", 0o700) },
		"remove home":    func() error { return removeBeneath(homeFD, ".", true) },
	} {
		if err := op(); !errors.Is(err, privproto.ErrRejected) {
			t.Errorf("%s: error = %v, want rejected", name, err)
		}
	}
	if err := copyIntoBeneath(homeFD, "exists", source, 0); !errors.Is(err, unix.EEXIST) {
		t.Errorf("copy over an existing file = %v, want EEXIST", err)
	}
}

func buildZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	writer := zip.NewWriter(&buf)
	for name, body := range files {
		w, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(body))
	}
	writer.Close()
	return buf.Bytes()
}

func Test_file_ops_run_as_the_dropped_user_and_stay_inside_the_home(t *testing.T) {
	requireRoot(t)
	fx := newFixture(t)
	home := fx.makeHome(t, alice)
	fx.makeHome(t, bob)
	fx.ok(t, privproto.OpMkdirAs, privproto.MkdirAsArgs{Username: alice, Path: filepath.Join(home, "skills"), Mode: 0o750})
	fx.ok(t, privproto.OpWriteFileAs, privproto.WriteFileAsArgs{Username: alice, Path: filepath.Join(home, "skills", "a.txt"), ContentBase64: base64.StdEncoding.EncodeToString([]byte("hi")), Mode: 0o640})
	var read privproto.ReadFileResult
	decode(t, fx.ok(t, privproto.OpReadFileAs, privproto.ReadFileAsArgs{Username: alice, Path: filepath.Join(home, "skills", "a.txt")}), &read)
	if read.ContentBase64 != base64.StdEncoding.EncodeToString([]byte("hi")) {
		t.Fatalf("read back %q", read.ContentBase64)
	}
	var listing privproto.ListDirResult
	decode(t, fx.ok(t, privproto.OpListDirAs, privproto.ListDirAsArgs{Username: alice, Path: filepath.Join(home, "skills")}), &listing)
	if len(listing.Entries) != 1 || listing.Entries[0] != (privproto.DirEntry{Name: "a.txt", Type: "file", Size: 2}) {
		t.Fatalf("listing = %+v", listing)
	}
	zipData := base64.StdEncoding.EncodeToString(buildZip(t, map[string]string{"skill/SKILL.md": "# s", "skill/run.sh": "x"}))
	fx.ok(t, privproto.OpExtractZipAs, privproto.ExtractZipAsArgs{Username: alice, ZipBase64: zipData, Dst: filepath.Join(home, "skills", "skill-a")})
	for _, path := range []string{filepath.Join(home, "skills"), filepath.Join(home, "skills", "a.txt"), filepath.Join(home, "skills", "skill-a", "skill", "SKILL.md")} {
		if uid := ownerUID(t, path); uid != 20001 {
			t.Fatalf("%s owned by %d, want the dropped uid 20001", path, uid)
		}
	}
	fx.ok(t, privproto.OpRemoveAs, privproto.RemoveAsArgs{Username: alice, Path: filepath.Join(home, "skills"), Recursive: true})
	if _, err := os.Lstat(filepath.Join(home, "skills")); !os.IsNotExist(err) {
		t.Fatalf("remove-as left %v", err)
	}

	os.WriteFile(filepath.Join(fx.homes, bob, "private"), []byte("bob"), 0o600)
	os.Chown(filepath.Join(fx.homes, bob, "private"), 20002, 20002)
	rootOwned := filepath.Join(home, "root-owned")
	os.Mkdir(rootOwned, 0o755)
	_, rpcErr := fx.call(t, privproto.OpWriteFileAs, privproto.WriteFileAsArgs{Username: alice, Path: filepath.Join(rootOwned, "x"), ContentBase64: "", Mode: 0o600})
	if rpcErr == nil || !strings.Contains(rpcErr.Message, "permission denied") {
		t.Fatalf("write into a root-owned dir = %+v, want permission denied (worker must not run as root)", rpcErr)
	}
	escapes := map[string]any{
		"other home":      privproto.ReadFileAsArgs{Username: alice, Path: filepath.Join(fx.homes, bob, "private")},
		"dotdot":          map[string]any{"username": alice, "path": home + "/../" + bob + "/private"},
		"homes root":      privproto.ListDirAsArgs{Username: alice, Path: fx.homes},
		"write outside":   privproto.WriteFileAsArgs{Username: alice, Path: filepath.Join(fx.outside, "x"), Mode: 0o600},
		"clone outside":   privproto.CloneAsArgs{Username: alice, URL: "https://example.com/r.git", Dst: filepath.Join(fx.outside, "r")},
		"zip outside":     privproto.ExtractZipAsArgs{Username: alice, ZipBase64: zipData, Dst: filepath.Join(fx.outside, "z")},
		"zip src outside": privproto.ExtractZipAsArgs{Username: alice, SrcPath: filepath.Join(fx.state, "other", "a.zip"), Dst: filepath.Join(home, "z")},
	}
	dotdot := home + "/../" + bob + "/x"
	dotdotOps := map[privproto.Op]map[string]any{
		privproto.OpWriteFileAs:  {"username": alice, "path": dotdot, "contentBase64": "", "mode": 384},
		privproto.OpListDirAs:    {"username": alice, "path": dotdot},
		privproto.OpMkdirAs:      {"username": alice, "path": dotdot, "mode": 448},
		privproto.OpRemoveAs:     {"username": alice, "path": dotdot, "recursive": true},
		privproto.OpCopyFileAs:   {"username": alice, "src": fx.state + "/../outside/secret", "dst": filepath.Join(home, "c")},
		privproto.OpExtractZipAs: {"username": alice, "srcPath": fx.state + "/uploads/../../outside/a.zip", "dst": filepath.Join(home, "z")},
		privproto.OpCloneAs:      {"username": alice, "url": "https://example.com/r.git", "dst": dotdot},
	}
	for op, args := range dotdotOps {
		_, rpcErr := fx.call(t, op, args)
		mustCode(t, rpcErr, privproto.CodeRejected)
	}
	for name, args := range escapes {
		op := map[string]privproto.Op{"other home": privproto.OpReadFileAs, "dotdot": privproto.OpReadFileAs, "homes root": privproto.OpListDirAs,
			"write outside": privproto.OpWriteFileAs, "clone outside": privproto.OpCloneAs, "zip outside": privproto.OpExtractZipAs, "zip src outside": privproto.OpExtractZipAs}[name]
		_, rpcErr := fx.call(t, op, args)
		mustCode(t, rpcErr, privproto.CodeRejected)
	}
}

func Test_copyFileAs_reads_only_allowed_regular_sources_as_root(t *testing.T) {
	requireRoot(t)
	fx := newFixture(t)
	home := fx.makeHome(t, alice)
	bobHome := fx.makeHome(t, bob)
	sessions := filepath.Join(bobHome, ".omo", "agent", "sessions")
	os.MkdirAll(sessions, 0o700)
	sources := map[string]string{
		"state":         filepath.Join(fx.state, "sess.jsonl"),
		"legacy":        filepath.Join(fx.legacy, "sessions", "old.jsonl"),
		"user sessions": filepath.Join(sessions, "s.jsonl"),
	}
	for name, src := range sources {
		os.MkdirAll(filepath.Dir(src), 0o700)
		os.WriteFile(src, []byte(name), 0o600)
		dst := filepath.Join(home, strings.ReplaceAll(name, " ", "-"))
		fx.ok(t, privproto.OpCopyFileAs, privproto.CopyFileAsArgs{Username: alice, Src: src, Dst: dst})
		if data, _ := os.ReadFile(dst); string(data) != name || ownerUID(t, dst) != 20001 {
			t.Fatalf("%s copy = %q owner %d", name, data, ownerUID(t, dst))
		}
	}
	os.WriteFile(filepath.Join(bobHome, "notes"), []byte("x"), 0o600)
	os.Symlink(filepath.Join(fx.outside), filepath.Join(fx.state, "link"))
	os.WriteFile(filepath.Join(fx.outside, "secret"), []byte("x"), 0o600)
	rejected := map[string]string{
		"other home file":   filepath.Join(bobHome, "notes"),
		"symlinked source":  filepath.Join(fx.state, "link", "secret"),
		"directory source":  filepath.Join(fx.state, "uploads"),
		"outside all roots": filepath.Join(fx.outside, "secret"),
	}
	for name, src := range rejected {
		_, rpcErr := fx.call(t, privproto.OpCopyFileAs, privproto.CopyFileAsArgs{Username: alice, Src: src, Dst: filepath.Join(home, "x-"+strings.ReplaceAll(name, " ", "-"))})
		if rpcErr == nil || rpcErr.Code != privproto.CodeRejected {
			t.Fatalf("%s: %+v, want rejected", name, rpcErr)
		}
	}
}

func Test_copyFileAs_sets_execute_mode_only_in_the_users_local_bin(t *testing.T) {
	requireRoot(t)
	fx := newFixture(t)
	home := fx.makeHome(t, alice)
	bobHome := fx.makeHome(t, bob)
	for _, dir := range []string{filepath.Join(home, ".local", "bin"), filepath.Join(bobHome, ".local", "bin"), filepath.Join(fx.state, "uploads")} {
		os.MkdirAll(dir, 0o755)
	}
	os.Chown(filepath.Join(home, ".local"), 20001, 20001)
	os.Chown(filepath.Join(home, ".local", "bin"), 20001, 20001)
	src := filepath.Join(fx.state, "uploads", "tool-1")
	os.WriteFile(src, []byte("#!/bin/sh\n"), 0o600)
	dst := filepath.Join(home, ".local", "bin", "tool")
	fx.ok(t, privproto.OpCopyFileAs, privproto.CopyFileAsArgs{Username: alice, Src: src, Dst: dst, Mode: 0o755})
	info, err := os.Stat(dst)
	if err != nil || info.Mode().Perm() != 0o755 || ownerUID(t, dst) != 20001 {
		t.Fatalf("installed tool = %v, %v, owner %d", info, err, ownerUID(t, dst))
	}
	rejected := map[string]string{
		"home root":   filepath.Join(home, "tool"),
		"nested bin":  filepath.Join(home, "x", ".local", "bin", "tool"),
		"other's bin": filepath.Join(bobHome, ".local", "bin", "tool"),
		"bin subdir":  filepath.Join(home, ".local", "bin", "sub", "tool"),
	}
	for name, target := range rejected {
		_, rpcErr := fx.call(t, privproto.OpCopyFileAs, privproto.CopyFileAsArgs{Username: alice, Src: src, Dst: target, Mode: 0o755})
		mustCode(t, rpcErr, privproto.CodeRejected)
		if _, err := os.Lstat(target); err == nil {
			t.Fatalf("%s: %s was created", name, target)
		}
	}
}

func Test_cloneAs_execs_git_as_the_user_with_hooks_disabled(t *testing.T) {
	requireRoot(t)
	fx := newFixture(t)
	home := fx.makeHome(t, alice)
	fakeGit := filepath.Join(fx.base, "git")
	os.WriteFile(fakeGit, []byte("#!/bin/sh\n{ id -u; pwd; printf '%s\\n' \"$@\"; } > \"$HOME/git-args\"\n"), 0o755)
	fx.server.tools.git = fakeGit
	for _, url := range []string{"https://example.com/r.git", "git@example.com:org/r.git"} {
		fx.ok(t, privproto.OpCloneAs, privproto.CloneAsArgs{Username: alice, URL: url, Dst: filepath.Join(home, "repo")})
		data, err := os.ReadFile(filepath.Join(home, "git-args"))
		if err != nil {
			t.Fatal(err)
		}
		want := strings.Join([]string{"20001", home, "-c", "core.hooksPath=/dev/null", "-c", "protocol.allow=never", "-c", "protocol.https.allow=always",
			"-c", "protocol.ssh.allow=always", "clone", "--depth", "1", "--no-recurse-submodules", "--", url, "repo"}, "\n") + "\n"
		if string(data) != want {
			t.Fatalf("git invocation:\n%s\nwant:\n%s", data, want)
		}
	}
}

func Test_openProjectCloneTarget_requires_an_empty_real_directory(t *testing.T) {
	root := t.TempDir()
	rootFD := openDirFD(t, root)
	os.MkdirAll(filepath.Join(root, "empty"), 0o755)
	os.MkdirAll(filepath.Join(root, "nested", "app"), 0o755)
	os.MkdirAll(filepath.Join(root, "full"), 0o755)
	os.WriteFile(filepath.Join(root, "full", "README"), nil, 0o644)
	outside := t.TempDir()
	os.Symlink(outside, filepath.Join(root, "link"))
	for _, rel := range []string{"empty", "nested/app"} {
		fd, err := openProjectCloneTarget(rootFD, rel)
		if err != nil {
			t.Fatalf("%s: %v", rel, err)
		}
		unix.Close(fd)
	}
	if _, err := openProjectCloneTarget(rootFD, "full"); !errors.Is(err, privproto.ErrRejected) {
		t.Fatalf("non-empty folder = %v, want rejected", err)
	}
	if _, err := openProjectCloneTarget(rootFD, "link"); !errors.Is(err, unix.ELOOP) {
		t.Fatalf("symlinked folder = %v, want ELOOP", err)
	}
	if _, err := openProjectCloneTarget(rootFD, "../"+filepath.Base(outside)); !errors.Is(err, unix.EXDEV) {
		t.Fatalf("escaping folder = %v, want EXDEV", err)
	}
}

func Test_cloneProjectAs_execs_full_clone_into_the_project_folder_as_the_user(t *testing.T) {
	requireRoot(t)
	fx := newFixture(t)
	home := fx.makeHome(t, alice)
	project := filepath.Join(fx.root, "app")
	os.Mkdir(project, 0o700)
	os.Chown(project, testUIDs[alice], testUIDs[alice])
	fakeGit := filepath.Join(fx.base, "git")
	os.WriteFile(fakeGit, []byte("#!/bin/sh\n{ id -u; pwd; printf '%s\\n' \"$@\"; } > \"$HOME/git-args\"\n"), 0o755)
	fx.server.tools.git = fakeGit
	url := "git@example.com:org/r.git"
	fx.ok(t, privproto.OpCloneProjectAs, privproto.CloneProjectAsArgs{Username: alice, URL: url, Dst: project})
	data, err := os.ReadFile(filepath.Join(home, "git-args"))
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{"20001", project, "-c", "core.hooksPath=/dev/null", "-c", "protocol.allow=never", "-c", "protocol.https.allow=always",
		"-c", "protocol.ssh.allow=always", "clone", "--no-recurse-submodules", "--", url, "."}, "\n") + "\n"
	if string(data) != want {
		t.Fatalf("git invocation:\n%s\nwant:\n%s", data, want)
	}

	os.WriteFile(filepath.Join(project, "README"), nil, 0o644)
	for name, dst := range map[string]string{
		"non-empty": project, "root itself": fx.root, "home": filepath.Join(home, "repo"), "outside": fx.outside,
	} {
		_, rpcErr := fx.call(t, privproto.OpCloneProjectAs, privproto.CloneProjectAsArgs{Username: alice, URL: url, Dst: dst})
		if rpcErr == nil || rpcErr.Code != privproto.CodeRejected {
			t.Fatalf("%s: %+v, want rejected", name, rpcErr)
		}
	}
}
