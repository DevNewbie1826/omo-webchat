// Package engines runs one omo engine per user in multi-user mode.
package engines

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/cursorstore"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/omorpc"
)

var (
	ErrCapacity      = errors.New("engines: every engine is busy")
	ErrClosed        = errors.New("engines: pool closed")
	ErrOwnerRequired = errors.New("engines: the chat has no engine owner")
	ErrOwnerDisabled = errors.New("engines: the chat owner is disabled")
	ErrProvisioning  = errors.New("engines: provisioning the chat owner failed")
)

// Launcher starts and stops account engines; omorpc.EngineLauncher is the
// supervisor-backed implementation.
type Launcher interface {
	Ensure(ctx context.Context, account identity.Account) (*omorpc.Client, error)
	DialAttach(ctx context.Context, account identity.Account) (*omorpc.Client, error)
	Restart(ctx context.Context, account identity.Account) (*omorpc.Client, error)
	Stop(ctx context.Context, account identity.Account) error
}

// Accounts provisions the OS account a user's engine runs as.
type Accounts interface {
	Provision(ctx context.Context, userID string) (identity.Account, error)
}

type Config struct {
	Accounts        Accounts
	Launcher        Launcher
	MaxEngines      int
	OnChange        func(userID string, engine *Engine)
	AgentDirForUser func(userID string) (string, error)
	// IdleAfter is how long an engine may sit idle before SweepIdle stops it.
	IdleAfter time.Duration
	// Active reports server-side work on a user's engine: attached chats,
	// running turns, queued sends and running task children.
	Active func(userID string, client *omorpc.Client) bool
	// SchedulesActive reports whether an account has scheduled prompts its
	// engine must stay up for; SupervisorSchedules is the production probe.
	// A nil probe or a probe error leaves the engine busy.
	SchedulesActive func(ctx context.Context, account identity.Account) (bool, error)
	Now             func() time.Time
	Logger          *slog.Logger
}

// Engine is one user's running engine. Done closes when it is retired.
type Engine struct {
	UserID   string
	Client   *omorpc.Client
	account  identity.Account
	launcher Launcher
	done     chan struct{}

	// Guarded by Pool.mu.
	lastUsed time.Time
	holds    int
}

func (e *Engine) Done() <-chan struct{} { return e.done }

// DialAttach opens a dedicated connection to this engine.
func (e *Engine) DialAttach(ctx context.Context) (*omorpc.Client, error) {
	return e.launcher.DialAttach(ctx, e.account)
}

// operation owns a user's slot while that user's engine starts, restarts or
// stops; every other caller for the user waits for it.
type operation struct {
	done     chan struct{}
	starting bool
	err      error
}

// Pool lazily starts one engine per user under a capacity cap. Lock order:
// Pool.mu is a leaf; launcher, account and activity calls run outside it.
type Pool struct {
	cfg Config

	mu             sync.Mutex
	engines        map[string]*Engine
	ops            map[string]*operation
	disabled       map[string]bool
	pendingRestart map[string]bool
	closed         bool

	// onWait observes a caller joining another caller's operation (tests).
	onWait func(userID string)
}

// AgentDirFor resolves chat's owner's engine state directory without starting
// an engine; account metadata is supplied by the pool's configuration.
func (p *Pool) AgentDirFor(chat cursorstore.Chat) (string, error) {
	return (AgentDirResolver{MultiUser: true, UserAgentDir: p.cfg.AgentDirForUser}).AgentDirFor(chat)
}

func NewPool(cfg Config) *Pool {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	return &Pool{
		cfg: cfg, engines: make(map[string]*Engine), ops: make(map[string]*operation),
		disabled: make(map[string]bool), pendingRestart: make(map[string]bool),
	}
}

// Get returns userID's engine, starting it once however many callers ask.
func (p *Pool) Get(ctx context.Context, userID string) (*Engine, error) {
	return p.get(ctx, userID, false)
}

func (p *Pool) get(ctx context.Context, userID string, hold bool) (*Engine, error) {
	for {
		p.mu.Lock()
		if p.closed {
			p.mu.Unlock()
			return nil, ErrClosed
		}
		if p.disabled[userID] {
			p.mu.Unlock()
			return nil, ErrOwnerDisabled
		}
		if op := p.ops[userID]; op != nil {
			if p.onWait != nil {
				p.onWait(userID)
			}
			p.mu.Unlock()
			select {
			case <-op.done:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			if op.starting && op.err != nil {
				return nil, op.err
			}
			continue
		}
		existing := p.engines[userID]
		if existing != nil && connected(existing.Client) {
			p.useLocked(existing, hold)
			p.mu.Unlock()
			return existing, nil
		}
		if existing == nil && len(p.engines)+p.startingLocked() >= p.cfg.MaxEngines {
			victims := p.idleOrderLocked()
			p.mu.Unlock()
			if !p.evictOne(ctx, victims) {
				return nil, ErrCapacity
			}
			continue
		}
		op := &operation{done: make(chan struct{}), starting: true}
		p.ops[userID] = op
		p.mu.Unlock()
		// The start runs under its own context, so one caller's cancellation
		// never fails the callers waiting on the same start. An engine whose
		// connection was lost is replaced when the launcher spawned a new one.
		engine, err := p.ensure(context.WithoutCancel(ctx), userID, existing)
		p.mu.Lock()
		if err == nil && p.disabled[userID] {
			p.engines[userID] = engine
			err = ErrOwnerDisabled
		}
		delete(p.ops, userID)
		op.err = err
		close(op.done)
		if err == nil {
			delete(p.pendingRestart, userID)
			if engine != existing && existing != nil {
				close(existing.done)
			}
			p.engines[userID] = engine
			p.useLocked(engine, hold)
		}
		p.mu.Unlock()
		if err == nil && engine != existing && p.cfg.OnChange != nil {
			p.cfg.OnChange(userID, engine)
		}
		if errors.Is(err, ErrOwnerDisabled) {
			return nil, err
		}
		return engine, err
	}
}

// Running returns a stable snapshot of the engines currently published by
// the pool. Callers must not mutate the returned engines.
func (p *Pool) Running() []*Engine {
	p.mu.Lock()
	defer p.mu.Unlock()
	engines := make([]*Engine, 0, len(p.engines))
	for _, engine := range p.engines {
		engines = append(engines, engine)
	}
	slices.SortFunc(engines, func(a, b *Engine) int { return strings.Compare(a.UserID, b.UserID) })
	return engines
}

// Engine returns the currently published engine for userID.
func (p *Pool) Engine(userID string) (*Engine, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	engine, ok := p.engines[userID]
	return engine, ok
}

func (p *Pool) ensure(ctx context.Context, userID string, existing *Engine) (*Engine, error) {
	account, err := p.cfg.Accounts.Provision(ctx, userID)
	if err != nil {
		return nil, provisionError(err)
	}
	client, err := p.cfg.Launcher.Ensure(ctx, account)
	if err != nil {
		return nil, err
	}
	if existing != nil && existing.Client == client {
		return existing, nil
	}
	return &Engine{UserID: userID, Client: client, account: account, launcher: p.cfg.Launcher, done: make(chan struct{})}, nil
}

func (p *Pool) useLocked(engine *Engine, hold bool) {
	engine.lastUsed = p.cfg.Now()
	if hold {
		engine.holds++
	}
}

// Disable immediately rejects new Gets. A start already in flight finishes
// but its engine is not handed out; Stop then waits for it and stops it.
// Disable never waits, so identity subscribers may call it on any goroutine.
func (p *Pool) Disable(userID string) {
	p.mu.Lock()
	p.disabled[userID] = true
	p.mu.Unlock()
}

// Enable reopens engine admission after the account is unlocked.
func (p *Pool) Enable(userID string) {
	p.mu.Lock()
	delete(p.disabled, userID)
	p.mu.Unlock()
}

// release ends one acquire's hold and counts as a use.
func (p *Pool) release(engine *Engine) {
	p.mu.Lock()
	engine.holds--
	engine.lastUsed = p.cfg.Now()
	p.mu.Unlock()
}

func (p *Pool) startingLocked() int {
	n := 0
	for userID, op := range p.ops {
		if op.starting && p.engines[userID] == nil {
			n++
		}
	}
	return n
}

type candidate struct {
	engine   *Engine
	lastUsed time.Time
}

// idleOrderLocked lists stoppable engines, least recently used first.
func (p *Pool) idleOrderLocked() []candidate {
	out := make([]candidate, 0, len(p.engines))
	for userID, engine := range p.engines {
		if engine.holds == 0 && p.ops[userID] == nil {
			out = append(out, candidate{engine: engine, lastUsed: engine.lastUsed})
		}
	}
	slices.SortFunc(out, func(a, b candidate) int { return a.lastUsed.Compare(b.lastUsed) })
	return out
}

func (p *Pool) evictOne(ctx context.Context, victims []candidate) bool {
	for _, victim := range victims {
		if p.engineBusy(ctx, victim.engine) {
			continue
		}
		if p.stopIfUnused(ctx, victim) {
			return true
		}
	}
	return false
}

func connected(client *omorpc.Client) bool {
	token, _ := client.CurrentEpoch()
	return token != (omorpc.EpochToken{})
}
