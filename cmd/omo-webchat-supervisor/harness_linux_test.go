//go:build linux

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
	"golang.org/x/sys/unix"
)

// testHelperExe is a world-executable copy of this test binary so dropped
// uids can exec it for the worker and engine-exec roles.
var testHelperExe string

func TestMain(m *testing.M) {
	if len(os.Args) > 1 {
		if strings.HasPrefix(os.Args[1], "__") {
			reportInheritedFDs(os.Args[1])
		}
		if handled, code := runHelperRole(os.Args); handled {
			os.Exit(code)
		}
		if os.Args[1] == "--mode" {
			os.Exit(runTestEngine(os.Args))
		}
	}
	dir, err := os.MkdirTemp("", "supervisor-helper-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	testHelperExe, err = copyExecutable(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// copyExecutable copies this test binary into dir (made 0755) as 0755.
func copyExecutable(dir string) (string, error) {
	if err := os.Chmod(dir, 0o755); err != nil {
		return "", err
	}
	self, err := os.Open("/proc/self/exe")
	if err != nil {
		return "", err
	}
	defer self.Close()
	target := filepath.Join(dir, "supervisor-test-helper")
	out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o755)
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(out, self); err != nil {
		out.Close()
		return "", err
	}
	return target, out.Close()
}

// reportInheritedFDs records, at helper entry, every descriptor this process
// holds with its fdinfo flags, when a fdreports directory sits beside the
// binary. The Go runtime opens descriptors of its own before this runs (Go
// 1.25+ keeps /sys/fs/cgroup/cpu.max open, O_CLOEXEC), so the flags let the
// audit tell those from inherited ones: execve closes every O_CLOEXEC
// descriptor, so only a descriptor without it can have crossed the exec.
// The listing descriptor itself is excluded by number.
func reportInheritedFDs(role string) {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	reports := filepath.Join(filepath.Dir(exe), "fdreports")
	if _, err := os.Stat(reports); err != nil {
		return
	}
	listFD, err := unix.Open("/proc/self/fd", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return
	}
	var names []string
	buf := make([]byte, 8192)
	for {
		n, err := unix.Getdents(listFD, buf)
		if err != nil || n == 0 {
			break
		}
		_, _, names = unix.ParseDirent(buf[:n], -1, names)
	}
	var lines []string
	for _, name := range names {
		if name == strconv.Itoa(listFD) {
			continue
		}
		target := make([]byte, 4096)
		n, err := unix.Readlink("/proc/self/fd/"+name, target)
		if err != nil {
			n = copy(target, "?"+err.Error())
		}
		lines = append(lines, name+" "+fdFlags(name)+" "+string(target[:n]))
	}
	unix.Close(listFD)
	body := role + "\n" + strings.Join(lines, "\n") + "\n"
	_ = os.WriteFile(filepath.Join(reports, fmt.Sprintf("%s-%d.txt", role, os.Getpid())), []byte(body), 0o644)
}

// fdFlags returns the octal "flags:" field of /proc/self/fdinfo/<fd>.
func fdFlags(fd string) string {
	info, err := os.ReadFile("/proc/self/fdinfo/" + fd)
	if err != nil {
		return "?"
	}
	for _, line := range strings.Split(string(info), "\n") {
		if flags, ok := strings.CutPrefix(line, "flags:"); ok {
			return strings.TrimSpace(flags)
		}
	}
	return "?"
}

// runTestEngine stands in for omo: behaviour comes from OMO_TEST_ENGINE.
func runTestEngine(args []string) int {
	switch os.Getenv("OMO_TEST_ENGINE") {
	case "exit":
		return 0
	case "exit3":
		return 3
	case "env":
		return writeEnvReport()
	case "ignore-term":
		signal.Ignore(syscall.SIGTERM)
		select {}
	case "listen":
		return listenTestEngine(args)
	default:
		terms := make(chan os.Signal, 1)
		signal.Notify(terms, syscall.SIGTERM)
		<-terms
		return 0
	}
}

func writeEnvReport() int {
	var rlim unix.Rlimit
	_ = unix.Getrlimit(unix.RLIMIT_NOFILE, &rlim)
	var nproc unix.Rlimit
	_ = unix.Getrlimit(unix.RLIMIT_NPROC, &nproc)
	sid, _ := unix.Getsid(0)
	report := map[string]any{
		"env": os.Environ(), "uid": os.Getuid(), "gid": os.Getgid(), "nofile": rlim.Cur, "nproc": nproc.Cur,
		"sid": sid, "pid": os.Getpid(), "args": os.Args[1:],
	}
	data, _ := json.Marshal(report)
	return boolExit(os.WriteFile(os.Getenv("OMO_TEST_REPORT"), data, 0o600) == nil)
}

func listenTestEngine(args []string) int {
	socket := strings.TrimPrefix(args[len(args)-1], "unix://")
	if err := os.MkdirAll(filepath.Dir(socket), 0o700); err != nil {
		return 1
	}
	ln, err := net.Listen("unix", socket)
	if err != nil {
		return 1
	}
	ready, err := os.OpenFile(os.Getenv("OMO_TEST_READY"), os.O_WRONLY, 0)
	if err != nil {
		return 1
	}
	ready.WriteString("ready\n")
	ready.Close()
	for {
		conn, err := ln.Accept()
		if err != nil {
			return 1
		}
		fmt.Fprintf(conn, "hello from uid %d\n", os.Getuid())
		conn.Close()
	}
}

func boolExit(ok bool) int {
	if ok {
		return 0
	}
	return 1
}

func requireRoot(t *testing.T) {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("requires root (run in the disposable Linux container)")
	}
}

const (
	alice  = "omo-u-aaaaaaaaaa"
	bob    = "omo-u-bbbbbbbbbb"
	victim = "omo-u-vvvvvvvvvv"
)

var testUIDs = map[string]int{alice: 20001, bob: 20002, victim: 20003}

// fixture is a supervisor layout under a world-traversable base directory.
type fixture struct {
	base, homes, root, state, legacy, outside string
	accounts                                  *fakeAccounts
	runner                                    *recordingRunner
	server                                    *Server
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	base, err := os.MkdirTemp("", "supervisor-fixture-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(base) })
	fx := &fixture{base: base, homes: filepath.Join(base, "homes"), root: filepath.Join(base, "root"),
		state: filepath.Join(base, "state"), legacy: filepath.Join(base, "legacy"), outside: filepath.Join(base, "outside"),
		accounts: newFakeAccounts(), runner: &recordingRunner{real: map[string]bool{}}}
	for _, dir := range []string{base, fx.homes, fx.root, fx.state, filepath.Join(fx.state, "uploads"), fx.legacy, fx.outside} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, uid := range testUIDs {
		fx.accounts.addUser(name, uid)
	}
	cfg := Config{SocketPath: filepath.Join(base, "supervisor.sock"), ServerUser: "omo-webchat", HomesDir: fx.homes, RootDir: fx.root,
		StateDir: fx.state, LegacyAgentDir: fx.legacy, UIDMin: 20000, UIDMax: 29999, OmoBinary: testHelperExe}
	fx.server = newServer(cfg, os.Getuid(), testHelperExe)
	fx.server.run, fx.server.accounts = fx.runner, fx.accounts
	fx.server.log = slog.New(slog.NewJSONHandler(io.Discard, nil))
	return fx
}

// makeHome creates <homes>/<user>/.omo/agent owned by the user.
func (fx *fixture) makeHome(t *testing.T, user string) string {
	t.Helper()
	uid := testUIDs[user]
	home := filepath.Join(fx.homes, user)
	for _, dir := range []string{home, filepath.Join(home, ".omo"), filepath.Join(home, ".omo", "agent")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chown(dir, uid, uid); err != nil {
			t.Fatal(err)
		}
	}
	return home
}

func (fx *fixture) call(t *testing.T, op privproto.Op, args any) (json.RawMessage, *privproto.Error) {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	resp, attach := fx.server.dispatch(context.Background(), privproto.Request{ID: "t", Op: op, Args: raw})
	if attach != nil {
		attach.Close()
	}
	return resp.Result, resp.Error
}

func (fx *fixture) ok(t *testing.T, op privproto.Op, args any) json.RawMessage {
	t.Helper()
	result, rpcErr := fx.call(t, op, args)
	if rpcErr != nil {
		t.Fatalf("unexpected %s error: %s", rpcErr.Code, rpcErr.Message)
	}
	return result
}

func mustCode(t *testing.T, rpcErr *privproto.Error, code privproto.ErrorCode) {
	t.Helper()
	if rpcErr == nil || rpcErr.Code != code {
		t.Fatalf("error = %+v, want code %s", rpcErr, code)
	}
}
