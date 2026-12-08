//go:build linux

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

type engine struct {
	id       string
	username string
	uid      int
	agentDir string
	env      map[string]string
	pid      int
	done     chan struct{}
}

type engineTable struct {
	mu sync.Mutex
	m  map[string]*engine
}

func newEngineTable() *engineTable { return &engineTable{m: map[string]*engine{}} }

func (t *engineTable) get(id string) (*engine, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	e, ok := t.m[id]
	return e, ok
}

// claim registers e unless the user already has a running engine.
func (t *engineTable) claim(e *engine) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, running := range t.m {
		if running.username == e.username {
			return false
		}
	}
	t.m[e.id] = e
	return true
}

func (t *engineTable) drop(id string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.m, id)
}

func (t *engineTable) all() []*engine {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]*engine, 0, len(t.m))
	for _, e := range t.m {
		out = append(out, e)
	}
	return out
}

func (s *Server) spawnEngine(_ context.Context, a privproto.SpawnEngineArgs) (any, error) {
	return s.startEngine(a)
}

func (s *Server) startEngine(args privproto.SpawnEngineArgs) (privproto.SpawnEngineResult, error) {
	acct, err := s.managedAccount(args.Username)
	if err != nil {
		return privproto.SpawnEngineResult{}, err
	}
	username, agentDir, provided := args.Username, args.AgentDir, args.Env
	home := filepath.Join(s.cfg.HomesDir, username)
	if agentDir != filepath.Join(home, ".omo", "agent") {
		return privproto.SpawnEngineResult{}, reject("agentDir must be %s", filepath.Join(home, ".omo", "agent"))
	}
	groups, err := s.accounts.GroupIDs(username)
	if err != nil {
		return privproto.SpawnEngineResult{}, err
	}
	e := &engine{id: randomHex(16), username: username, uid: acct.UID, agentDir: agentDir, env: provided, done: make(chan struct{})}
	if !s.engines.claim(e) {
		return privproto.SpawnEngineResult{}, reject("user %s already has a running engine", username)
	}
	cmd := &exec.Cmd{
		Path: s.helperExe,
		Args: append([]string{s.helperExe, roleEngineExec}, engineArgv(s.cfg.OmoBinary, agentDir)...),
		Env: buildEngineEnv(engineEnvSpec{
			Username: username, Home: home, AgentDir: agentDir, Provided: provided,
			ProviderKeyPlaceholders: args.ProviderKeyPlaceholders,
			Passthrough:             s.cfg.EnvPassthrough, Lookup: os.LookupEnv,
		}),
		Dir: home,
		SysProcAttr: &syscall.SysProcAttr{
			Setsid:     true,
			Credential: &syscall.Credential{Uid: uint32(acct.UID), Gid: uint32(acct.GID), Groups: toUint32(groups)},
		},
	}
	if err := cmd.Start(); err != nil {
		s.engines.drop(e.id)
		return privproto.SpawnEngineResult{}, fmt.Errorf("start engine: %w", err)
	}
	e.pid = cmd.Process.Pid
	go s.reap(e, cmd)
	return privproto.SpawnEngineResult{EngineID: e.id, PID: e.pid}, nil
}

// reap waits for the engine child and emits exactly one engine.exited.
func (s *Server) reap(e *engine, cmd *exec.Cmd) {
	_ = cmd.Wait() // the exit status is read from ProcessState below
	status := privproto.ExitStatus{Code: cmd.ProcessState.ExitCode()}
	if ws, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		status.Signal = ws.Signal().String()
	}
	s.engines.drop(e.id)
	close(e.done)
	event, err := privproto.NewEvent(privproto.EventEngineExited, privproto.EngineExited{EngineID: e.id, Username: e.username, Status: status})
	if err != nil {
		s.log.Error("encode engine exit", "engineId", e.id, "err", err)
		return
	}
	s.events.publish(event)
}

func (s *Server) stopEngine(ctx context.Context, a privproto.StopEngineArgs) (any, error) {
	e, ok := s.engines.get(a.EngineID)
	if !ok {
		return nil, reject("engine %s is not running", a.EngineID)
	}
	return map[string]bool{"stopped": true}, s.terminate(ctx, e, a.Graceful)
}

// terminate signals the engine's session/process group: TERM first when
// graceful, KILL at the deadline (or immediately otherwise).
func (s *Server) terminate(ctx context.Context, e *engine, graceful bool) error {
	if graceful {
		if err := s.signal(-e.pid, syscall.SIGTERM); err != nil && !errors.Is(err, syscall.ESRCH) {
			return fmt.Errorf("signal engine: %w", err)
		}
		select {
		case <-e.done:
			return nil
		case <-ctx.Done():
		}
	}
	if err := s.signal(-e.pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		return fmt.Errorf("kill engine: %w", err)
	}
	select {
	case <-e.done:
		return nil
	case <-time.After(5 * time.Second):
		return fmt.Errorf("engine %s did not exit after SIGKILL", e.id)
	}
}

func (s *Server) restartEngine(ctx context.Context, a privproto.EngineArgs) (any, error) {
	e, ok := s.engines.get(a.EngineID)
	if !ok {
		return nil, reject("engine %s is not running", a.EngineID)
	}
	if err := s.terminate(ctx, e, true); err != nil {
		return nil, err
	}
	return s.startEngine(privproto.SpawnEngineArgs{
		Username:                e.username,
		AgentDir:                e.agentDir,
		Env:                     e.env,
		ProviderKeyPlaceholders: a.ProviderKeyPlaceholders,
	})
}

const shutdownGrace = 5 * time.Second

func (s *Server) stopAllEngines() {
	ctx, cancel := context.WithTimeout(context.Background(), shutdownGrace)
	defer cancel()
	var wg sync.WaitGroup
	for _, e := range s.engines.all() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := s.terminate(ctx, e, true); err != nil {
				s.log.Error("stop engine at shutdown", "engineId", e.id, "err", err)
			}
		}()
	}
	wg.Wait()
}

func toUint32(ids []int) []uint32 {
	out := make([]uint32, len(ids))
	for i, id := range ids {
		out[i] = uint32(id)
	}
	return out
}
