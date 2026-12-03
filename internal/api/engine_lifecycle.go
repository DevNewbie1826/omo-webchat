package api

import (
	"context"
	"log/slog"
	"sync"

	"github.com/DevNewbie1826/omo-webchat/internal/engines"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
)

// engineLifecycle applies identity changes to the engine pool. Identity
// subscribers run on the writer's goroutine, and that writer may be a
// Pool.Get provisioning the same user, so changed never waits on the pool:
// it closes admission at once (the Get's post-start check then refuses its
// engine) and leaves stopping the engine to a per-user goroutine.
//
// Lock order: engineLifecycle.mu, then identity reads and Pool.mu; neither
// calls back into the lifecycle.
type engineLifecycle struct {
	ctx        context.Context
	cancel     context.CancelFunc
	pool       *engines.Pool
	identities *identity.Store
	logger     *slog.Logger
	wg         sync.WaitGroup

	mu      sync.Mutex
	closed  bool
	pending map[string]engineUpdate
	running map[string]bool
}

// engineUpdate is what a user's reconcile goroutine still has to apply.
type engineUpdate struct {
	// stop is set once any change since the last reconcile found the user
	// locked, disabled or deleted, so a later change cannot skip the stop.
	stop  bool
	admit bool
}

func newEngineLifecycle(ctx context.Context, pool *engines.Pool, deps userEngineDeps) *engineLifecycle {
	ctx, cancel := context.WithCancel(ctx)
	return &engineLifecycle{
		ctx: ctx, cancel: cancel, pool: pool, identities: deps.identities, logger: deps.logger,
		pending: map[string]engineUpdate{}, running: map[string]bool{},
	}
}

func (l *engineLifecycle) changed(change identity.Change) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return
	}
	for _, userID := range change.UserIDs {
		admit := l.admits(change.Kind, userID)
		update := engineUpdate{stop: l.pending[userID].stop || !admit, admit: admit}
		if !update.stop && !l.running[userID] {
			l.pool.Enable(userID)
			continue
		}
		if !admit {
			l.pool.Disable(userID)
		}
		l.pending[userID] = update
		if !l.running[userID] {
			l.running[userID] = true
			l.wg.Add(1)
			go l.reconcile(userID)
		}
	}
}

// admits reports whether userID may run an engine. An account change that
// finds no account means the account was deleted.
func (l *engineLifecycle) admits(kind, userID string) bool {
	user, userExists := l.identities.User(userID)
	account, accountExists := l.identities.Account(userID)
	locked := !userExists || user.Disabled || (accountExists && account.Locked) ||
		(kind == "account" && !accountExists)
	return !locked
}

func (l *engineLifecycle) reconcile(userID string) {
	defer l.wg.Done()
	for {
		l.mu.Lock()
		update, ok := l.pending[userID]
		delete(l.pending, userID)
		if !ok {
			delete(l.running, userID)
			l.mu.Unlock()
			return
		}
		l.mu.Unlock()
		if update.stop {
			if err := l.pool.Stop(l.ctx, userID); err != nil {
				l.logger.Warn("stopping the engine of a locked or deleted user", "user_id", userID, "err", err)
			}
		}
		if update.admit {
			l.mu.Lock()
			if _, newer := l.pending[userID]; !newer {
				l.pool.Enable(userID)
			}
			l.mu.Unlock()
		}
	}
}

// close stops taking changes, cancels in-flight stops and waits for every
// reconcile goroutine to return.
func (l *engineLifecycle) close() {
	l.mu.Lock()
	l.closed = true
	l.mu.Unlock()
	l.cancel()
	l.wg.Wait()
}
