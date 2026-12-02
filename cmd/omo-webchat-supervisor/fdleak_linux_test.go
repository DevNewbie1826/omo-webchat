//go:build linux

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
	"golang.org/x/sys/unix"
)

const (
	leakChildGoroutines = 6
	leakChildIterations = 550 // 6 x 550 = 3300 cross-user child execs
)

// Test_no_root_descriptor_leaks_into_cross_user_children runs fd-holding root
// operations (delete-user removeHome over a large victim home, recursive
// apply-acl with real setfacl children, copy-file-as source descriptors) in
// loops while other users' workers and engines are exec'd concurrently. Every
// child reports /proc/self/fd at entry; each may hold only stdio plus its own
// intended ExtraFiles.
func Test_no_root_descriptor_leaks_into_cross_user_children(t *testing.T) {
	requireRoot(t)
	requireSetfacl(t)
	fx := newFixture(t)
	helperDir := filepath.Join(fx.base, "helper")
	if err := os.Mkdir(helperDir, 0o755); err != nil {
		t.Fatal(err)
	}
	helper, err := copyExecutable(helperDir)
	if err != nil {
		t.Fatal(err)
	}
	reports := filepath.Join(helperDir, "fdreports")
	if err := os.Mkdir(reports, 0o1777); err != nil {
		t.Fatal(err)
	}
	os.Chmod(reports, 0o1777)
	fx.server.helperExe, fx.server.cfg.OmoBinary = helper, helper
	fx.runner.real["/usr/bin/setfacl"] = true // userdel stays recorded-only; setfacl really runs

	copySources := filepath.Join(fx.state, "copysrc")
	os.MkdirAll(copySources, 0o755)
	for i := range leakChildGoroutines {
		os.WriteFile(filepath.Join(copySources, fmt.Sprintf("src-%d", i)), []byte("session"), 0o600)
	}
	proj := filepath.Join(fx.root, "proj")
	buildTree(t, proj, 20, 10, 0)
	fx.makeHome(t, alice)
	fx.makeHome(t, bob)

	var done atomic.Bool
	var rootOps sync.WaitGroup
	var deletes, acls atomic.Int64
	rootOps.Add(2)
	go func() {
		defer rootOps.Done()
		for !done.Load() {
			buildTree(t, filepath.Join(fx.homes, victim), 40, 25, testUIDs[victim])
			if _, rpcErr := fx.call(t, privproto.OpDeleteUser, privproto.DeleteUserArgs{Username: victim, RemoveHome: true}); rpcErr != nil {
				t.Errorf("delete-user: %+v", rpcErr)
				return
			}
			deletes.Add(1)
		}
	}()
	go func() {
		defer rootOps.Done()
		for !done.Load() {
			if _, rpcErr := fx.call(t, privproto.OpApplyACL, aclArgs(proj, true, true)); rpcErr != nil {
				t.Errorf("apply-acl: %+v", rpcErr)
				return
			}
			acls.Add(1)
		}
	}()

	var children sync.WaitGroup
	for g := range leakChildGoroutines {
		children.Add(1)
		go func() {
			defer children.Done()
			leakChildLoop(t, fx, g, copySources)
		}()
	}
	children.Wait()
	done.Store(true)
	rootOps.Wait()

	checked, childOwned, leaks := auditFDReports(t, reports, copySources)
	t.Logf("child_reports=%d child_created_cloexec_fds=%d leaks=%d delete_user_runs=%d recursive_acl_runs=%d", checked, childOwned, leaks, deletes.Load(), acls.Load())
	if leaks != 0 {
		t.Fatalf("%d children inherited descriptors they were not given", leaks)
	}
	if checked < leakChildGoroutines*leakChildIterations || deletes.Load() == 0 || acls.Load() == 0 {
		t.Fatalf("stress was vacuous: reports=%d deletes=%d acls=%d", checked, deletes.Load(), acls.Load())
	}
}

func leakChildLoop(t *testing.T, fx *fixture, g int, copySources string) {
	user := []string{alice, bob}[g%2]
	home := filepath.Join(fx.homes, user)
	for i := range leakChildIterations {
		var rpcErr *privproto.Error
		switch i % 3 {
		case 0:
			_, rpcErr = fx.call(t, privproto.OpCopyFileAs, privproto.CopyFileAsArgs{Username: user, Src: filepath.Join(copySources, fmt.Sprintf("src-%d", g)), Dst: filepath.Join(home, fmt.Sprintf("copy-%d-%d", g, i))})
		case 1:
			_, rpcErr = fx.call(t, privproto.OpWriteFileAs, privproto.WriteFileAsArgs{Username: user, Path: filepath.Join(home, fmt.Sprintf("w-%d", g)), ContentBase64: "eA==", Mode: 0o600})
		default:
			rpcErr = spawnAndAwaitExit(t, fx, user)
		}
		if rpcErr != nil {
			t.Errorf("child op %d as %s: %+v", i, user, rpcErr)
			return
		}
	}
}

// spawnAndAwaitExit spawns an engine that exits at once and waits for its
// reaping; a user's previous engine may still be draining, so a busy
// rejection is retried after that engine's done channel closes.
func spawnAndAwaitExit(t *testing.T, fx *fixture, user string) *privproto.Error {
	agentDir := filepath.Join(fx.homes, user, ".omo", "agent")
	for {
		result, rpcErr := fx.call(t, privproto.OpSpawnEngine, privproto.SpawnEngineArgs{Username: user, AgentDir: agentDir, Env: map[string]string{"OMO_TEST_ENGINE": "exit"}})
		if rpcErr != nil && strings.Contains(rpcErr.Message, "already has a running engine") {
			for _, e := range fx.server.engines.all() {
				if e.username == user {
					<-e.done
				}
			}
			continue
		}
		if rpcErr != nil {
			return rpcErr
		}
		var spawned privproto.SpawnEngineResult
		decode(t, result, &spawned)
		if e, ok := fx.server.engines.get(spawned.EngineID); ok {
			<-e.done
		}
		return nil
	}
}

// auditFDReports checks every child report. A descriptor with O_CLOEXEC set
// was created by the child after exec (execve closes every O_CLOEXEC
// descriptor), so it is counted but cannot be a leak. Every other
// descriptor crossed the exec: fds 0-2 must be stdio (pipes or /dev/null),
// fd 3 is allowed only for a worker whose target is a copy source, and
// anything else is a leak.
func auditFDReports(t *testing.T, reports, copySources string) (checked, childOwned, leaks int) {
	entries, err := os.ReadDir(reports)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		data, err := os.ReadFile(filepath.Join(reports, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSpace(string(data)), "\n")
		role := lines[0]
		checked++
		for _, line := range lines[1:] {
			fd, rest, _ := strings.Cut(line, " ")
			flags, target, _ := strings.Cut(rest, " ")
			if value, err := strconv.ParseUint(flags, 8, 64); err == nil && value&unix.O_CLOEXEC != 0 {
				childOwned++
				continue
			}
			stdio := (fd == "0" || fd == "1" || fd == "2") && (strings.HasPrefix(target, "pipe:[") || target == "/dev/null")
			intended := fd == "3" && role == roleFileWorker && strings.HasPrefix(target, copySources+"/")
			if !stdio && !intended {
				leaks++
				if leaks <= 20 {
					t.Errorf("%s (%s) holds fd %s (flags %s) -> %s", entry.Name(), role, fd, flags, target)
				}
			}
		}
	}
	return checked, childOwned, leaks
}

// buildTree creates dirs x files entries under root, owned by uid.
func buildTree(t *testing.T, root string, dirs, files, uid int) {
	for d := range dirs {
		dir := filepath.Join(root, fmt.Sprintf("d%03d", d))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Error(err)
			return
		}
		for f := range files {
			path := filepath.Join(dir, fmt.Sprintf("f%03d", f))
			if err := os.WriteFile(path, nil, 0o644); err != nil {
				t.Error(err)
				return
			}
			os.Lchown(path, uid, uid)
		}
		os.Lchown(dir, uid, uid)
	}
	os.Lchown(root, uid, uid)
}
