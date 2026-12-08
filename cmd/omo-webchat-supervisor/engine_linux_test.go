//go:build linux

package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
	"golang.org/x/sys/unix"
)

func (fx *fixture) spawn(t *testing.T, user string, env map[string]string) (*engine, *privproto.Error) {
	t.Helper()
	agentDir := filepath.Join(fx.homes, user, ".omo", "agent")
	result, rpcErr := fx.call(t, privproto.OpSpawnEngine, privproto.SpawnEngineArgs{Username: user, AgentDir: agentDir, Env: env})
	if rpcErr != nil {
		return nil, rpcErr
	}
	var spawned privproto.SpawnEngineResult
	decode(t, result, &spawned)
	e, ok := fx.server.engines.get(spawned.EngineID)
	if !ok {
		e = &engine{id: spawned.EngineID, done: closedChan()}
	}
	return e, nil
}

func closedChan() chan struct{} {
	done := make(chan struct{})
	close(done)
	return done
}

func Test_spawnEngine_runs_omo_as_the_user_with_rlimits_session_and_allowlisted_env(t *testing.T) {
	requireRoot(t)
	fx := newFixture(t)
	fx.server.cfg.EnvPassthrough = []string{"HTTPS_PROXY"}
	t.Setenv("TH_PASSWORD", "server-secret")
	t.Setenv("HTTPS_PROXY", "http://proxy.internal:3128")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "leak")
	home := fx.makeHome(t, alice)
	agentDir := filepath.Join(home, ".omo", "agent")
	report := filepath.Join(agentDir, "report.json")
	e, rpcErr := fx.spawn(t, alice, map[string]string{"OMO_TEST_ENGINE": "env", "OMO_TEST_REPORT": report, "SENPI_FLAG": "1"})
	if rpcErr != nil {
		t.Fatal(rpcErr.Message)
	}
	<-e.done
	data, err := os.ReadFile(report)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Env                []string
		UID, GID, PID, SID int
		Nofile, Nproc      uint64
		Args               []string
	}
	decode(t, data, &got)
	if got.UID != 20001 || got.GID != 20001 || got.Nofile != engineNofile || got.Nproc != engineNproc || got.SID != got.PID {
		t.Fatalf("engine identity = %+v", got)
	}
	wantArgs := []string{"--mode", "rpc", "--multi-session", "--listen", "unix://" + agentDir + "/rpc/rpc.sock"}
	if !slices.Equal(got.Args, wantArgs) {
		t.Fatalf("argv = %q, want %q", got.Args, wantArgs)
	}
	keys := make([]string, 0, len(got.Env))
	for _, kv := range got.Env {
		key, value, _ := strings.Cut(kv, "=")
		keys = append(keys, key)
		if (key == "HOME" && value != home) || (key == "OMO_CODING_AGENT_DIR" && value != agentDir) ||
			(key == "SHELL" && value != "/bin/bash") || (key == "TMPDIR" && value != filepath.Join(home, ".tmp")) {
			t.Fatalf("%s = %q", key, value)
		}
	}
	slices.Sort(keys)
	want := []string{"HOME", "HTTPS_PROXY", "LANG", "LOGNAME", "OMO_CODING_AGENT_DIR", "OMO_TEST_ENGINE", "OMO_TEST_REPORT", "PATH", "SENPI_FLAG", "SHELL", "TMPDIR", "USER"}
	if !slices.Equal(keys, want) {
		t.Fatalf("engine env keys = %q, want %q", keys, want)
	}
}

func Test_spawnEngine_rejects_bad_requests_without_starting_anything(t *testing.T) {
	requireRoot(t)
	fx := newFixture(t)
	home := fx.makeHome(t, alice)
	cases := map[string]any{
		"TH_ env key":         privproto.SpawnEngineArgs{Username: alice, AgentDir: filepath.Join(home, ".omo", "agent"), Env: map[string]string{"TH_PASSWORD": "x"}},
		"agent dir override":  privproto.SpawnEngineArgs{Username: alice, AgentDir: filepath.Join(home, ".omo", "agent"), Env: map[string]string{"OMO_CODING_AGENT_DIR": "/"}},
		"arbitrary env key":   privproto.SpawnEngineArgs{Username: alice, AgentDir: filepath.Join(home, ".omo", "agent"), Env: map[string]string{"LD_PRELOAD": "/tmp/x.so"}},
		"foreign agent dir":   privproto.SpawnEngineArgs{Username: alice, AgentDir: filepath.Join(fx.homes, bob, ".omo", "agent")},
		"unmanaged user":      privproto.SpawnEngineArgs{Username: "omo-u-zzzzzzzzzz", AgentDir: filepath.Join(fx.homes, "omo-u-zzzzzzzzzz", ".omo", "agent")},
		"stop unknown engine": privproto.StopEngineArgs{EngineID: strings.Repeat("0", 32)},
	}
	for name, args := range cases {
		t.Run(name, func(t *testing.T) {
			op := privproto.OpSpawnEngine
			if _, ok := args.(privproto.StopEngineArgs); ok {
				op = privproto.OpStopEngine
			}
			_, rpcErr := fx.call(t, op, args)
			mustCode(t, rpcErr, privproto.CodeRejected)
		})
	}
	if running := fx.server.engines.all(); len(running) != 0 {
		t.Fatalf("rejected spawns left engines: %d", len(running))
	}
	e, rpcErr := fx.spawn(t, alice, nil)
	if rpcErr != nil {
		t.Fatal(rpcErr.Message)
	}
	_, rpcErr = fx.spawn(t, alice, nil)
	mustCode(t, rpcErr, privproto.CodeRejected)
	fx.ok(t, privproto.OpStopEngine, privproto.StopEngineArgs{EngineID: e.id, Graceful: true})
}

func Test_stop_and_restart_engine(t *testing.T) {
	requireRoot(t)
	fx := newFixture(t)
	fx.makeHome(t, alice)
	stubborn, rpcErr := fx.spawn(t, alice, map[string]string{"OMO_TEST_ENGINE": "ignore-term"})
	if rpcErr != nil {
		t.Fatal(rpcErr.Message)
	}
	raw, _ := json.Marshal(privproto.StopEngineArgs{EngineID: stubborn.id, Graceful: true})
	resp, _ := fx.server.dispatch(t.Context(), privproto.Request{ID: "s", Op: privproto.OpStopEngine, Args: raw, TimeoutMs: 300})
	if !resp.OK {
		t.Fatalf("stop of a TERM-ignoring engine = %+v", resp.Error)
	}
	<-stubborn.done
	if groupAlive(stubborn.pid) {
		t.Fatal("engine process group survived KILL escalation")
	}

	first, rpcErr := fx.spawn(t, alice, nil)
	if rpcErr != nil {
		t.Fatal(rpcErr.Message)
	}
	var restarted privproto.SpawnEngineResult
	decode(t, fx.ok(t, privproto.OpRestartEngine, privproto.EngineArgs{EngineID: first.id}), &restarted)
	<-first.done
	if restarted.EngineID == first.id || restarted.PID == first.pid {
		t.Fatalf("restart reused the old engine: %+v", restarted)
	}
	fx.ok(t, privproto.OpStopEngine, privproto.StopEngineArgs{EngineID: restarted.EngineID})
}

func groupAlive(pgid int) bool {
	err := unix.Kill(-pgid, 0)
	return err == nil || err == unix.EPERM
}

func Test_killUserProcesses_signals_only_the_users_live_processes(t *testing.T) {
	fx := newFixture(t)
	procRoot := filepath.Join(fx.base, "proc")
	statuses := map[string]string{"100": "State:\tS\nUid:\t20001\t20001\t20001\t20001\n", "101": "State:\tZ\nUid:\t20001\t0\t0\t0\n",
		"102": "State:\tS\nUid:\t20002\t20002\t20002\t20002\n", "103": "State:\tS\nUid:\t0\t20001\t20001\t20001\n", "self": "Uid:\t20001\n"}
	for pid, status := range statuses {
		os.MkdirAll(filepath.Join(procRoot, pid), 0o755)
		os.WriteFile(filepath.Join(procRoot, pid, "status"), []byte(status), 0o644)
	}
	var signalled []int
	fx.server.procRoot = procRoot
	fx.server.signal = func(pid int, sig syscall.Signal) error {
		signalled = append(signalled, pid)
		return os.RemoveAll(filepath.Join(procRoot, strconv.Itoa(pid)))
	}
	var result privproto.KillUserProcessesResult
	decode(t, fx.ok(t, privproto.OpKillUserProcesses, privproto.UserArgs{Username: alice}), &result)
	if !slices.Equal(signalled, []int{100}) || result.Killed != 1 {
		t.Fatalf("signalled = %v (result %+v), want only the live process with real uid 20001", signalled, result)
	}
}

func Test_killUserProcesses_kills_real_setsid_processes(t *testing.T) {
	requireRoot(t)
	fx := newFixture(t)
	var cmds []*exec.Cmd
	for range 3 {
		cmd := exec.Command("sleep", "3600")
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Credential: &syscall.Credential{Uid: 20002, Gid: 20002}}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		cmds = append(cmds, cmd)
	}
	waited := make(chan error, len(cmds))
	for _, cmd := range cmds {
		go func() { waited <- cmd.Wait() }()
	}
	var result privproto.KillUserProcessesResult
	decode(t, fx.ok(t, privproto.OpKillUserProcesses, privproto.UserArgs{Username: bob}), &result)
	for range cmds {
		if err := <-waited; err == nil || !strings.Contains(err.Error(), "killed") {
			t.Fatalf("process exit = %v, want killed", err)
		}
	}
	if result.Killed < len(cmds) {
		t.Fatalf("killed = %d, want >= %d", result.Killed, len(cmds))
	}
}
