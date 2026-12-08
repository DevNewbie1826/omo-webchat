//go:build linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
	"golang.org/x/sys/unix"
)

const raceIterations = 3000

// inodeSnapshot is the outside inode's mode plus raw ACL xattr bytes.
func inodeSnapshot(t *testing.T, path string) string {
	t.Helper()
	var stat unix.Stat_t
	if err := unix.Lstat(path, &stat); err != nil {
		t.Fatal(err)
	}
	snapshot := fmt.Sprintf("mode=%o", stat.Mode)
	for _, attr := range []string{"system.posix_acl_access", "system.posix_acl_default"} {
		buf := make([]byte, 1024)
		n, err := unix.Lgetxattr(path, attr, buf)
		switch {
		case errors.Is(err, unix.ENODATA):
			snapshot += " " + attr + "=none"
		case err != nil:
			t.Fatalf("getxattr %s %s: %v (the race test needs an ACL-capable filesystem)", path, attr, err)
		default:
			snapshot += fmt.Sprintf(" %s=%x", attr, buf[:n])
		}
	}
	return snapshot
}

// Test_applyACL_real_setfacl_never_changes_outside_inode_during_final_name_swap
// races real /usr/bin/setfacl against a RENAME_EXCHANGE loop that swaps the
// target name with a symlink to an outside inode, and requires the outside
// inode's mode and ACL bytes to stay identical after every call.
func Test_applyACL_real_setfacl_never_changes_outside_inode_during_final_name_swap(t *testing.T) {
	requireSetfacl(t)
	for _, kind := range []string{"regular_file", "directory"} {
		t.Run(kind, func(t *testing.T) {
			fx := newFixture(t)
			fx.server.run = execRunner{}
			proj := filepath.Join(fx.root, "proj")
			os.MkdirAll(proj, 0o755)
			target, link, secret := filepath.Join(proj, "target"), filepath.Join(proj, "link"), filepath.Join(fx.outside, "secret")
			if kind == "directory" {
				os.Mkdir(target, 0o755)
				os.Mkdir(secret, 0o700)
				runTool(t, "/usr/bin/setfacl", "-m", "d:u::rwx,d:g::---,d:o::---", secret)
			} else {
				os.WriteFile(target, nil, 0o644)
				os.WriteFile(secret, []byte("secret"), 0o600)
			}
			os.Symlink(secret, link)
			baseline := inodeSnapshot(t, secret)

			runTool(t, "/usr/bin/setfacl", "-P", "-L", "--set", "u::rwx,g::rwx,o::rwx", "--", link)
			if inodeSnapshot(t, secret) == baseline {
				t.Fatal("control arm: setfacl through an attacker pathname did not change the outside inode; the oracle is not live")
			}
			restoreOutside(t, kind, secret)
			if got := inodeSnapshot(t, secret); got != baseline {
				t.Fatalf("restore failed: %s != %s", got, baseline)
			}

			projFD, err := unix.Open(proj, unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer unix.Close(projFD)
			var stop atomic.Bool
			swaps := make(chan int)
			go func() {
				count := 0
				for !stop.Load() {
					if unix.Renameat2(projFD, "target", projFD, "link", unix.RENAME_EXCHANGE) == nil {
						count++
					}
				}
				swaps <- count
			}()
			args, _ := json.Marshal(privproto.ApplyACLArgs{Path: target, Entries: []privproto.ACLEntry{{Kind: "user", Perms: "rwx"}, {Kind: "group", Perms: "rwx"}, {Kind: "other", Perms: "rwx"}}})
			applied, rejected, breaches := 0, 0, 0
			for i := range raceIterations {
				resp, _ := fx.server.dispatch(context.Background(), privproto.Request{ID: "race", Op: privproto.OpApplyACL, Args: args})
				if resp.OK {
					applied++
				} else {
					rejected++
				}
				if got := inodeSnapshot(t, secret); got != baseline {
					breaches++
					t.Errorf("iteration %d: outside inode changed %s -> %s (ok=%v %+v)", i, baseline, got, resp.OK, resp.Error)
					restoreOutside(t, kind, secret)
				}
			}
			stop.Store(true)
			swapCount := <-swaps
			t.Logf("iterations=%d applied=%d rejected=%d swaps=%d outside_breaches=%d", raceIterations, applied, rejected, swapCount, breaches)
			if applied == 0 || swapCount == 0 {
				t.Fatalf("race was vacuous: applied=%d swaps=%d", applied, swapCount)
			}
		})
	}
}

func restoreOutside(t *testing.T, kind, secret string) {
	t.Helper()
	if kind == "directory" {
		runTool(t, "/usr/bin/setfacl", "-P", "-b", "--", secret)
		os.Chmod(secret, 0o700)
		runTool(t, "/usr/bin/setfacl", "-P", "-m", "d:u::rwx,d:g::---,d:o::---", "--", secret)
		return
	}
	runTool(t, "/usr/bin/setfacl", "-P", "-b", "--", secret)
	os.Chmod(secret, 0o600)
}

func runTool(t *testing.T, name string, args ...string) {
	t.Helper()
	if out, err := exec.Command(name, args...).CombinedOutput(); err != nil {
		t.Fatalf("%s %q: %v: %s", name, args, err, out)
	}
}

// Test_applyACL_hung_setfacl_is_killed_at_the_request_deadline runs a fake
// setfacl that never exits (and one that leaves a setsid'd grandchild
// holding the output pipe) and requires the request to fail promptly.
func Test_applyACL_hung_setfacl_is_killed_at_the_request_deadline(t *testing.T) {
	scripts := map[string]string{
		"hung child":              "#!/bin/sh\nexec sleep 3600\n",
		"pipe-holding grandchild": "#!/bin/sh\nsetsid sleep 3601 &\nexec sleep 3600\n",
	}
	for name, script := range scripts {
		t.Run(name, func(t *testing.T) {
			fx := newFixture(t)
			fx.server.run = execRunner{}
			fake := filepath.Join(fx.base, "setfacl")
			if err := os.WriteFile(fake, []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			fx.server.tools.setfacl = fake
			target := filepath.Join(fx.root, "file")
			os.WriteFile(target, nil, 0o644)
			args, _ := json.Marshal(aclArgs(target, false, false))
			started := time.Now()
			resp, _ := fx.server.dispatch(context.Background(), privproto.Request{ID: "hung", Op: privproto.OpApplyACL, Args: args, TimeoutMs: 300})
			elapsed := time.Since(started)
			t.Logf("elapsed=%s error=%+v", elapsed.Round(time.Millisecond), resp.Error)
			if resp.OK || resp.Error.Code != privproto.CodeFailed || !strings.Contains(resp.Error.Message, "deadline exceeded") {
				t.Fatalf("response = %+v, want a failed deadline error", resp)
			}
			if limit := 300*time.Millisecond + commandWaitDelay + time.Second; elapsed > limit {
				t.Fatalf("hung setfacl held the request for %s (limit %s)", elapsed, limit)
			}
			if survivors := processesMatching(t, "sleep 3600"); len(survivors) != 0 {
				t.Fatalf("setfacl process group survived the deadline: %v", survivors)
			}
			for _, pid := range processesMatching(t, "sleep 3601") {
				unix.Kill(pid, unix.SIGKILL)
			}
		})
	}
}

func processesMatching(t *testing.T, cmdline string) []int {
	t.Helper()
	entries, err := os.ReadDir("/proc")
	if err != nil {
		t.Fatal(err)
	}
	var pids []int
	for _, entry := range entries {
		raw, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "cmdline"))
		if err != nil {
			continue
		}
		if string(bytes.ReplaceAll(bytes.TrimRight(raw, "\x00"), []byte{0}, []byte{' '})) == cmdline {
			var pid int
			fmt.Sscan(entry.Name(), &pid)
			var stat unix.Stat_t
			status, _ := os.ReadFile(filepath.Join("/proc", entry.Name(), "status"))
			if unix.Stat(filepath.Join("/proc", entry.Name()), &stat) == nil && !strings.Contains(string(status), "State:\tZ") {
				pids = append(pids, pid)
			}
		}
	}
	return pids
}
