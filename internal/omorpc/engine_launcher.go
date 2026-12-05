package omorpc

import (
	"context"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"sync"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/privhelper"
	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

// EngineLauncherConfig supplies supervisor, transport, and readiness settings.
type EngineLauncherConfig struct {
	// Supervisor is the privileged engine lifecycle client.
	Supervisor privhelper.Client
	// ProviderKeyPlaceholders returns non-secret, provider-scoped keys for a
	// user's engine environment. The API parent supplies per-user random values.
	ProviderKeyPlaceholders func(identity.Account) []privproto.ProviderKeyPlaceholder
	// Client configures RPC reconnect and frame behavior.
	Client Config
	// ReadyTimeout bounds initial and restarted engine socket readiness.
	ReadyTimeout time.Duration
	// PeerUID overrides the platform peer-credential lookup when non-nil.
	PeerUID func(net.Conn) (int, error)
}

// EngineLauncher manages per-account RPC engines through the root supervisor.
type EngineLauncher struct {
	supervisor              privhelper.Client
	providerKeyPlaceholders func(identity.Account) []privproto.ProviderKeyPlaceholder
	client                  Config
	ready                   time.Duration
	peerUID                 func(net.Conn) (int, error)

	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}

	mu       sync.Mutex
	engines  map[string]*launchedEngine
	closeErr error
}

type launchedEngine struct {
	id      string
	pid     int
	account identity.Account
	client  *Client
	// restarting is set while the supervisor replaces this engine. The
	// supervisor reaps the replaced engine, and may publish its engine.exited,
	// before the restart reply, so Restart owns that exit instead of the watcher.
	restarting bool
	// replacedExited records that the replaced engine's exit arrived mid-restart.
	replacedExited bool
}

// NewEngineLauncher starts observing supervisor engine-exit events until ctx ends.
func NewEngineLauncher(ctx context.Context, cfg EngineLauncherConfig) *EngineLauncher {
	if cfg.ReadyTimeout <= 0 {
		cfg.ReadyTimeout = 10 * time.Second
	}
	if cfg.PeerUID == nil {
		cfg.PeerUID = connectionPeerUID
	}
	lifecycle, cancel := context.WithCancel(ctx)
	launcher := &EngineLauncher{
		supervisor:              cfg.Supervisor,
		providerKeyPlaceholders: cfg.ProviderKeyPlaceholders,
		client:                  cfg.Client,
		ready:                   cfg.ReadyTimeout,
		peerUID:                 cfg.PeerUID,
		ctx:                     lifecycle,
		cancel:                  cancel,
		done:                    make(chan struct{}),
		engines:                 make(map[string]*launchedEngine),
	}
	go launcher.watchExits()
	return launcher
}

// Ensure starts an account engine if needed and returns its authenticated client.
func (l *EngineLauncher) Ensure(ctx context.Context, account identity.Account) (*Client, error) {
	l.mu.Lock()
	if engine := l.engines[account.Username]; engine != nil && engine.client != nil {
		client := engine.client
		l.mu.Unlock()
		return client, nil
	}
	l.mu.Unlock()

	agentDir := filepath.Join(account.Home, ".omo", "agent")
	var placeholders []privproto.ProviderKeyPlaceholder
	if l.providerKeyPlaceholders != nil {
		placeholders = l.providerKeyPlaceholders(account)
	}
	result, err := l.supervisor.SpawnEngine(ctx, privproto.SpawnEngineArgs{
		Username:                account.Username,
		AgentDir:                agentDir,
		Env:                     map[string]string{},
		ProviderKeyPlaceholders: placeholders,
	})
	if err != nil {
		return nil, fmt.Errorf("omorpc: spawn engine for %s: %w", account.Username, err)
	}
	engine := &launchedEngine{id: result.EngineID, pid: result.PID, account: account}
	l.mu.Lock()
	l.engines[account.Username] = engine
	l.mu.Unlock()

	client, err := l.connect(ctx, engine)
	if err != nil {
		stopErr := l.stopEngine(ctx, engine.id)
		l.mu.Lock()
		if l.engines[account.Username] == engine {
			delete(l.engines, account.Username)
		}
		l.mu.Unlock()
		return nil, errors.Join(fmt.Errorf("omorpc: connect engine for %s: %w", account.Username, err), stopErr)
	}
	l.mu.Lock()
	if l.engines[account.Username] != engine {
		l.mu.Unlock()
		return nil, errors.Join(ErrDisconnected, client.Close())
	}
	engine.client = client
	l.mu.Unlock()
	return client, nil
}

// DialAttach creates a separate client for an existing account engine.
func (l *EngineLauncher) DialAttach(ctx context.Context, account identity.Account) (*Client, error) {
	l.mu.Lock()
	engine := l.engines[account.Username]
	if engine == nil {
		l.mu.Unlock()
		return nil, ErrDaemonNotOwned
	}
	attached := &launchedEngine{id: engine.id, pid: engine.pid, account: engine.account}
	l.mu.Unlock()
	client, err := l.connect(ctx, attached)
	if err != nil {
		return nil, fmt.Errorf("omorpc: dial attached engine for %s: %w", account.Username, err)
	}
	return client, nil
}
