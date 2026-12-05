package omorpc

import (
	"context"
	"errors"
	"fmt"

	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

// Stop terminates the account engine through the supervisor.
func (l *EngineLauncher) Stop(ctx context.Context, account identity.Account) error {
	l.mu.Lock()
	engine := l.engines[account.Username]
	var client *Client
	if engine != nil {
		client = engine.client
	}
	l.mu.Unlock()
	if engine == nil {
		return ErrDaemonNotOwned
	}
	if err := l.stopEngine(ctx, engine.id); err != nil {
		return err
	}
	l.mu.Lock()
	if l.engines[account.Username] == engine {
		delete(l.engines, account.Username)
	}
	l.mu.Unlock()
	if client != nil {
		return client.Close()
	}
	return nil
}

// Restart replaces the account engine through the supervisor and redials it.
func (l *EngineLauncher) Restart(ctx context.Context, account identity.Account) (*Client, error) {
	l.mu.Lock()
	engine := l.engines[account.Username]
	var previous *Client
	engineID := ""
	if engine != nil {
		previous = engine.client
		engine.client = nil
		engineID = engine.id
		engine.restarting = true
	}
	l.mu.Unlock()
	if engine == nil {
		return nil, ErrDaemonNotOwned
	}
	if previous != nil {
		if err := previous.Close(); err != nil {
			l.abandonRestart(account.Username, engine)
			return nil, fmt.Errorf("omorpc: close engine client before restart: %w", err)
		}
	}
	var placeholders []privproto.ProviderKeyPlaceholder
	if l.providerKeyPlaceholders != nil {
		placeholders = l.providerKeyPlaceholders(account)
	}
	result, err := l.supervisor.RestartEngine(ctx, privproto.EngineArgs{
		EngineID:                engineID,
		ProviderKeyPlaceholders: placeholders,
	})
	if err != nil {
		l.abandonRestart(account.Username, engine)
		return nil, fmt.Errorf("omorpc: restart engine for %s: %w", account.Username, err)
	}
	l.mu.Lock()
	engine.restarting, engine.replacedExited = false, false
	engine.id = result.EngineID
	engine.pid = result.PID
	l.mu.Unlock()
	client, err := l.connect(ctx, engine)
	if err != nil {
		stopErr := l.stopEngine(ctx, result.EngineID)
		l.mu.Lock()
		if l.engines[account.Username] == engine {
			delete(l.engines, account.Username)
		}
		l.mu.Unlock()
		return nil, errors.Join(fmt.Errorf("omorpc: reconnect restarted engine: %w", err), stopErr)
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

// abandonRestart ends a failed restart: the engine keeps its entry unless its
// exit was observed while the restart was in flight.
func (l *EngineLauncher) abandonRestart(username string, engine *launchedEngine) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if engine.replacedExited && l.engines[username] == engine {
		delete(l.engines, username)
	}
	engine.restarting, engine.replacedExited = false, false
}

// Close shuts down the event watcher and closes clients without stopping engines.
func (l *EngineLauncher) Close() error {
	l.cancel()
	<-l.done
	l.mu.Lock()
	clients := make([]*Client, 0, len(l.engines))
	for _, engine := range l.engines {
		if engine.client != nil {
			clients = append(clients, engine.client)
		}
	}
	eventErr := l.closeErr
	clear(l.engines)
	l.mu.Unlock()
	errs := []error{eventErr}
	for _, client := range clients {
		errs = append(errs, client.Close())
	}
	return errors.Join(errs...)
}

func (l *EngineLauncher) stopEngine(ctx context.Context, engineID string) error {
	if err := l.supervisor.StopEngine(ctx, privproto.StopEngineArgs{EngineID: engineID, Graceful: true}); err != nil {
		return fmt.Errorf("omorpc: stop engine %s: %w", engineID, err)
	}
	return nil
}
