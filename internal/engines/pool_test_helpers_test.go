package engines

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/omorpc"
	"github.com/DevNewbie1826/omo-webchat/internal/omorpc/omorpctest"
)

const testTimeout = 5 * time.Second

type fakeAccounts struct {
	mu       sync.Mutex
	failures map[string]error
}

func (a *fakeAccounts) Provision(_ context.Context, userID string) (identity.Account, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.failures[userID]; err != nil {
		return identity.Account{}, err
	}
	return identity.Account{UserID: userID, Username: "omo-u-" + userID, Home: "/home/" + userID, Provisioned: true}, nil
}

// daemonLauncher runs one mock daemon per account, as the supervisor runs
// one engine per OS user. gate, when set, parks every spawn until closed.
type daemonLauncher struct {
	t       *testing.T
	mu      sync.Mutex
	daemons map[string]*omorpctest.Daemon
	clients map[string]*omorpc.Client
	spawns  map[string]int
	stops   []string
	gate    chan struct{}
	entered chan string
}

func newDaemonLauncher(t *testing.T) *daemonLauncher {
	return &daemonLauncher{t: t, daemons: map[string]*omorpctest.Daemon{}, clients: map[string]*omorpc.Client{}, spawns: map[string]int{}, entered: make(chan string, 16)}
}

func (l *daemonLauncher) daemon(username string) *omorpctest.Daemon {
	l.mu.Lock()
	defer l.mu.Unlock()
	if d := l.daemons[username]; d != nil {
		return d
	}
	dir, err := os.MkdirTemp("", "eng-*")
	if err != nil {
		l.t.Fatal(err)
	}
	l.t.Cleanup(func() { _ = os.RemoveAll(dir) })
	d := omorpctest.NewAt(filepath.Join(dir, "engine"), filepath.Join(dir, "s"))
	if err := d.Start(); err != nil {
		l.t.Fatal(err)
	}
	l.t.Cleanup(d.Stop)
	l.daemons[username] = d
	return d
}

func (l *daemonLauncher) Ensure(ctx context.Context, account identity.Account) (*omorpc.Client, error) {
	l.mu.Lock()
	if client := l.clients[account.Username]; client != nil {
		l.mu.Unlock()
		return client, nil
	}
	gate := l.gate
	l.mu.Unlock()
	l.entered <- account.Username
	if gate != nil {
		<-gate
	}
	client, err := l.dial(ctx, account.Username)
	if err != nil {
		return nil, err
	}
	l.mu.Lock()
	l.spawns[account.Username]++
	l.clients[account.Username] = client
	l.mu.Unlock()
	return client, nil
}

func (l *daemonLauncher) dial(ctx context.Context, username string) (*omorpc.Client, error) {
	client, err := omorpc.DialWithConfig(ctx, l.daemon(username).SocketPath(), omorpc.Config{
		EventBuffer: 64, ReconnectInitial: time.Millisecond, ReconnectMax: 2 * time.Millisecond, ReconnectMaxAttempts: 1,
	})
	if err == nil {
		l.t.Cleanup(func() { _ = client.Close() })
	}
	return client, err
}

func (l *daemonLauncher) DialAttach(ctx context.Context, account identity.Account) (*omorpc.Client, error) {
	return l.dial(ctx, account.Username)
}

func (l *daemonLauncher) Restart(ctx context.Context, account identity.Account) (*omorpc.Client, error) {
	l.mu.Lock()
	previous := l.clients[account.Username]
	delete(l.clients, account.Username)
	l.mu.Unlock()
	if previous == nil {
		return nil, omorpc.ErrDaemonNotOwned
	}
	_ = previous.Close()
	return l.Ensure(ctx, account)
}

func (l *daemonLauncher) Stop(_ context.Context, account identity.Account) error {
	l.mu.Lock()
	client := l.clients[account.Username]
	delete(l.clients, account.Username)
	l.stops = append(l.stops, account.Username)
	l.mu.Unlock()
	if client == nil {
		return omorpc.ErrDaemonNotOwned
	}
	return client.Close()
}

// forget mirrors the real launcher dropping an engine after its exit event.
func (l *daemonLauncher) forget(username string) {
	l.mu.Lock()
	delete(l.clients, username)
	l.mu.Unlock()
}

func (l *daemonLauncher) stopped() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.stops...)
}

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

type poolHarness struct {
	pool     *Pool
	launcher *daemonLauncher
	accounts *fakeAccounts
	clock    *fakeClock
	mu       sync.Mutex
	active   map[string]bool
}

func newPoolHarness(t *testing.T, maxEngines int) *poolHarness {
	t.Helper()
	h := &poolHarness{launcher: newDaemonLauncher(t), accounts: &fakeAccounts{failures: map[string]error{}}, clock: &fakeClock{now: time.Unix(1_000_000, 0)}, active: map[string]bool{}}
	h.pool = NewPool(Config{
		Accounts: h.accounts, Launcher: h.launcher, MaxEngines: maxEngines, IdleAfter: 30 * time.Minute, Now: h.clock.Now,
		Active: func(userID string, _ *omorpc.Client) bool {
			h.mu.Lock()
			defer h.mu.Unlock()
			return h.active[userID]
		},
		SchedulesActive: func(context.Context, identity.Account) (bool, error) { return false, nil },
	})
	return h
}

func (h *poolHarness) setActive(userID string, active bool) {
	h.mu.Lock()
	h.active[userID] = active
	h.mu.Unlock()
}

func (h *poolHarness) get(t *testing.T, userID string) *Engine {
	t.Helper()
	engine, err := h.pool.Get(context.Background(), userID)
	if err != nil {
		t.Fatalf("Get(%s): %v", userID, err)
	}
	h.clock.advance(time.Second)
	return engine
}

func retired(engine *Engine) bool {
	select {
	case <-engine.Done():
		return true
	default:
		return false
	}
}
