//go:build linux

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
	"golang.org/x/sys/unix"
)

func aclArgs(path string, recursive, withDefault bool) privproto.ApplyACLArgs {
	gid := 20001
	return privproto.ApplyACLArgs{Path: path, Recursive: recursive, Default: withDefault, Entries: []privproto.ACLEntry{
		{Kind: "user", Perms: "rwx"}, {Kind: "group", Perms: "r-x"}, {Kind: "other", Perms: "---"},
		{Kind: "group", ID: &gid, Perms: "rwx"}, {Kind: "mask", Perms: "rwx"},
	}}
}

func inode(t *testing.T, path string) uint64 {
	t.Helper()
	var stat unix.Stat_t
	if err := unix.Lstat(path, &stat); err != nil {
		t.Fatal(err)
	}
	return stat.Ino
}

func Test_applyACL_runs_setfacl_on_the_pinned_descriptor(t *testing.T) {
	const access = "u::rwx,g::r-x,o::---,g:20001:rwx,m::rwx"
	cases := []struct {
		name        string
		dir         bool
		withDefault bool
		want        []string
	}{
		{"regular file", false, false, []string{"-L", "--set", access, "--", "/proc/self/fd/3"}},
		{"directory", true, false, []string{"-P", "-k", "--set", access, "--", "/proc/self/fd/3/."}},
		{"directory with default", true, true, []string{"-P", "--set", access + ",d:u::rwx,d:g::r-x,d:o::---,d:g:20001:rwx,d:m::rwx", "--", "/proc/self/fd/3/."}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx := newFixture(t)
			target := filepath.Join(fx.root, "proj", "target")
			os.MkdirAll(filepath.Dir(target), 0o755)
			if tc.dir {
				os.Mkdir(target, 0o755)
			} else {
				os.WriteFile(target, nil, 0o644)
			}
			fx.ok(t, privproto.OpApplyACL, aclArgs(target, false, tc.withDefault))
			commands := fx.runner.recorded()
			if len(commands) != 1 {
				t.Fatalf("commands = %+v, want exactly one setfacl", commands)
			}
			got := commands[0]
			if got.Path != "/usr/bin/setfacl" || !slices.Equal(got.Args, tc.want) {
				t.Fatalf("command = %s %q, want /usr/bin/setfacl %q", got.Path, got.Args, tc.want)
			}
			if got.FileStat == nil || got.FileStat.Ino != inode(t, target) {
				t.Fatalf("fd 3 is not the target inode: %+v", got.FileStat)
			}
		})
	}
}

func Test_applyACL_rejects_escapes_and_symlinks_without_running_setfacl(t *testing.T) {
	requireRoot(t)
	fx := newFixture(t)
	secret := filepath.Join(fx.outside, "secret")
	os.WriteFile(secret, []byte("x"), 0o600)
	os.MkdirAll(filepath.Join(fx.root, "proj"), 0o755)
	os.WriteFile(filepath.Join(fx.root, "proj", "file"), nil, 0o644)
	os.Symlink(secret, filepath.Join(fx.root, "proj", "trailing"))
	os.Symlink(fx.outside, filepath.Join(fx.root, "component"))
	home := fx.makeHome(t, alice)
	os.MkdirAll(filepath.Join(home, ".omo", "agent", "rpc"), 0o700)
	cases := map[string]privproto.ApplyACLArgs{
		"root itself":         aclArgs(fx.root, false, false),
		"outside every root":  aclArgs(secret, false, false),
		"trailing symlink":    aclArgs(filepath.Join(fx.root, "proj", "trailing"), false, false),
		"symlinked component": aclArgs(filepath.Join(fx.root, "component", "secret"), false, false),
		"engine rpc dir":      aclArgs(filepath.Join(home, ".omo", "agent", "rpc"), false, false),
		"default on a file":   aclArgs(filepath.Join(fx.root, "proj", "file"), false, true),
	}
	for name, args := range cases {
		t.Run(name, func(t *testing.T) {
			_, rpcErr := fx.call(t, privproto.OpApplyACL, args)
			mustCode(t, rpcErr, privproto.CodeRejected)
		})
	}
	_, rpcErr := fx.call(t, privproto.OpApplyACL, map[string]any{"path": fx.root + "/proj/../../outside/secret", "entries": aclArgs("", false, false).Entries})
	mustCode(t, rpcErr, privproto.CodeRejected)
	if commands := fx.runner.recorded(); len(commands) != 0 {
		t.Fatalf("setfacl ran for rejected requests: %+v", commands)
	}
}

func Test_applyACL_recursive_pins_every_entry_and_skips_symlinks_and_rpc(t *testing.T) {
	requireRoot(t)
	fx := newFixture(t)
	proj := filepath.Join(fx.root, "proj")
	os.MkdirAll(filepath.Join(proj, "sub"), 0o755)
	os.WriteFile(filepath.Join(proj, "sub", "f"), nil, 0o644)
	os.Symlink(fx.outside, filepath.Join(proj, "escape"))
	fx.ok(t, privproto.OpApplyACL, aclArgs(proj, true, true))
	commands := fx.runner.recorded()
	want := map[uint64]string{inode(t, proj): "/proc/self/fd/3/.", inode(t, filepath.Join(proj, "sub")): "/proc/self/fd/3/.", inode(t, filepath.Join(proj, "sub", "f")): "/proc/self/fd/3"}
	if len(commands) != len(want) {
		t.Fatalf("commands = %d, want %d (symlink must be skipped)", len(commands), len(want))
	}
	for _, cmd := range commands {
		if cmd.FileStat == nil || want[cmd.FileStat.Ino] != cmd.Args[len(cmd.Args)-1] {
			t.Fatalf("unexpected setfacl %q on inode %+v", cmd.Args, cmd.FileStat)
		}
	}

	home := fx.makeHome(t, alice)
	os.MkdirAll(filepath.Join(home, ".omo", "agent", "rpc"), 0o700)
	os.MkdirAll(filepath.Join(home, ".omo", "agent", "sessions"), 0o700)
	before := len(fx.runner.recorded())
	fx.ok(t, privproto.OpApplyACL, aclArgs(filepath.Join(home, ".omo"), true, false))
	for _, cmd := range fx.runner.recorded()[before:] {
		if cmd.FileStat.Ino == inode(t, filepath.Join(home, ".omo", "agent", "rpc")) {
			t.Fatal("recursive apply-acl touched the engine rpc directory")
		}
	}
}

func requireSetfacl(t *testing.T) {
	t.Helper()
	if _, err := os.Stat("/usr/bin/setfacl"); err != nil {
		t.Skip("needs the acl package's /usr/bin/setfacl")
	}
}

func getfacl(t *testing.T, path string) string {
	t.Helper()
	out, err := exec.Command("/usr/bin/getfacl", "-n", "-p", "--omit-header", "--", path).CombinedOutput()
	if err != nil {
		t.Fatalf("getfacl %s: %v: %s", path, err, out)
	}
	return string(out)
}

func Test_applyACL_real_setfacl_sets_access_and_default_acls(t *testing.T) {
	requireSetfacl(t)
	fx := newFixture(t)
	fx.server.run = execRunner{}
	proj := filepath.Join(fx.root, "proj")
	os.MkdirAll(filepath.Join(proj, "sub"), 0o755)
	os.WriteFile(filepath.Join(proj, "sub", "f"), nil, 0o644)
	secret := filepath.Join(fx.outside, "secret")
	os.WriteFile(secret, nil, 0o600)
	os.Symlink(secret, filepath.Join(proj, "escape"))
	before := getfacl(t, secret)
	fx.ok(t, privproto.OpApplyACL, aclArgs(proj, true, true))
	for _, dir := range []string{proj, filepath.Join(proj, "sub")} {
		if acl := getfacl(t, dir); !strings.Contains(acl, "group:20001:rwx") || !strings.Contains(acl, "default:group:20001:rwx") {
			t.Fatalf("%s ACL = %s", dir, acl)
		}
	}
	if acl := getfacl(t, filepath.Join(proj, "sub", "f")); !strings.Contains(acl, "group:20001:rwx") || strings.Contains(acl, "default:") {
		t.Fatalf("file ACL = %s", acl)
	}
	if after := getfacl(t, secret); after != before {
		t.Fatalf("outside ACL changed through a symlink: %s -> %s", before, after)
	}
	fx.ok(t, privproto.OpApplyACL, aclArgs(proj, false, false))
	if acl := getfacl(t, proj); strings.Contains(acl, "default:") {
		t.Fatalf("default=false must leave no default ACL: %s", acl)
	}
}

func Test_probeACL_reports_real_support(t *testing.T) {
	requireSetfacl(t)
	fx := newFixture(t)
	fx.server.run = execRunner{}
	var result privproto.ProbeACLResult
	decode(t, fx.ok(t, privproto.OpProbeACL, privproto.ProbeACLArgs{Path: fx.state}), &result)
	if !result.Supported {
		t.Fatalf("probe-acl on an ACL-capable filesystem = %+v", result)
	}
	entries, _ := os.ReadDir(fx.state)
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".omo-acl-probe-") {
			t.Fatalf("probe left scratch entry %s", entry.Name())
		}
	}
	fx.server.tools.setfacl = "/bin/false"
	decode(t, fx.ok(t, privproto.OpProbeACL, privproto.ProbeACLArgs{Path: fx.state}), &result)
	if result.Supported || result.Detail == "" {
		t.Fatalf("probe with a failing setfacl = %+v", result)
	}
}
