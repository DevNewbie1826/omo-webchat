package api

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/accounts"
	"github.com/DevNewbie1826/omo-webchat/internal/config"
	"github.com/DevNewbie1826/omo-webchat/internal/cursorstore"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/omorpc"
	"github.com/DevNewbie1826/omo-webchat/internal/omorpc/omorpctest"
	"github.com/DevNewbie1826/omo-webchat/internal/privhelper"
	"github.com/DevNewbie1826/omo-webchat/internal/session"
)

const userEngineTimeout = 5 * time.Second

// userEngineFixture wires the real identity store, account manager and
// cursor store to a fake supervisor, as run.go does in multi-user mode.
type userEngineFixture struct {
	cfg        *config.Config
	supervisor *privhelper.Fake
	identities *identity.Store
	accounts   *accounts.Manager
	cursors    *cursorstore.Store
	deps       userEngineDeps
}

func newUserEngineFixture(t *testing.T, maxEngines int) *userEngineFixture {
	t.Helper()
	dir := t.TempDir()
	identities, err := identity.Open(filepath.Join(dir, "identity-v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	cursors, err := cursorstore.Open(filepath.Join(dir, "state-v2.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := cursors.SaveWorkspace(cursorstore.Workspace{ID: "ws", Name: "Workspace", Path: dir}); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		MultiUser: true, HomesDir: "/home/omo", StateDir: "/var/lib/omo-webchat", Root: "/workspace",
		UIDMin: 20_000, UIDMax: 20_010, MaxEngines: maxEngines, EngineIdle: 30 * time.Minute,
	}
	supervisor := privhelper.NewFake()
	manager, err := accounts.New(identities, supervisor, cfg, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	return &userEngineFixture{
		cfg: cfg, supervisor: supervisor, identities: identities, accounts: manager, cursors: cursors,
		deps: userEngineDeps{
			accounts: manager, supervisor: supervisor, identities: identities, cursors: cursors, logger: slog.Default(),
			active: func(*omorpc.Client) bool { return false },
		},
	}
}

func (f *userEngineFixture) addUserChat(t *testing.T, userID string) string {
	t.Helper()
	if err := f.identities.PutUser(identity.User{ID: userID}); err != nil {
		t.Fatal(err)
	}
	chatID := "chat-" + userID
	if err := f.cursors.SaveChat(cursorstore.Chat{ID: chatID, WorkspaceID: "ws", CreatedBy: userID, Name: chatID, NameSource: cursorstore.NameSourceUser}); err != nil {
		t.Fatal(err)
	}
	return chatID
}

// resolveWithin resolves chatID's engine and fails the test if resolution
// hangs, so a self-deadlock reports instead of stalling the suite.
func resolveWithin(t *testing.T, engineFor func(context.Context, string) (session.Engine, error), chatID string) error {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() {
		engine, err := engineFor(ctx, chatID)
		if err == nil {
			engine.Release()
		}
		result <- err
	}()
	select {
	case err := <-result:
		return err
	case <-time.After(userEngineTimeout):
		t.Fatalf("resolving the engine of %s did not return", chatID)
		return nil
	}
}

// fakeEngineLauncher stands in for the supervisor-backed launcher: every
// account's engine is a connection to one mock daemon. Starts park on gate
// until it is opened.
type fakeEngineLauncher struct {
	t       *testing.T
	daemon  *omorpctest.Daemon
	gate    chan struct{}
	open    sync.Once
	entered chan string
	stopped chan string

	mu    sync.Mutex
	stops []string
}

func newFakeEngineLauncher(t *testing.T) *fakeEngineLauncher {
	t.Helper()
	dir, err := os.MkdirTemp("", "ueng-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	daemon := omorpctest.NewAt(filepath.Join(dir, "engine"), filepath.Join(dir, "s"))
	if err := daemon.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(daemon.Stop)
	l := &fakeEngineLauncher{t: t, daemon: daemon, gate: make(chan struct{}), entered: make(chan string, 16), stopped: make(chan string, 16)}
	t.Cleanup(l.openGate)
	return l
}

func (l *fakeEngineLauncher) openGate() { l.open.Do(func() { close(l.gate) }) }

func (l *fakeEngineLauncher) Ensure(ctx context.Context, account identity.Account) (*omorpc.Client, error) {
	l.entered <- account.UserID
	<-l.gate
	return l.DialAttach(ctx, account)
}

func (l *fakeEngineLauncher) DialAttach(ctx context.Context, _ identity.Account) (*omorpc.Client, error) {
	client, err := omorpc.DialWithConfig(ctx, l.daemon.SocketPath(), omorpc.Config{NoReconnect: true, EventBuffer: 64})
	if err == nil {
		l.t.Cleanup(func() { _ = client.Close() })
	}
	return client, err
}

func (l *fakeEngineLauncher) Restart(ctx context.Context, account identity.Account) (*omorpc.Client, error) {
	return l.DialAttach(ctx, account)
}

func (l *fakeEngineLauncher) Stop(_ context.Context, account identity.Account) error {
	l.mu.Lock()
	l.stops = append(l.stops, account.UserID)
	l.mu.Unlock()
	l.stopped <- account.UserID
	return nil
}

func (l *fakeEngineLauncher) stoppedUsers() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.stops)
}

func receiveWithin[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(userEngineTimeout):
		t.Fatalf("%s did not happen", what)
		var zero T
		return zero
	}
}
