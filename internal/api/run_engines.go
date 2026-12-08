package api

import (
	"context"
	"log/slog"
	"path/filepath"

	"github.com/DevNewbie1826/omo-webchat/internal/accounts"
	"github.com/DevNewbie1826/omo-webchat/internal/config"
	"github.com/DevNewbie1826/omo-webchat/internal/credentials"
	"github.com/DevNewbie1826/omo-webchat/internal/cursorstore"
	"github.com/DevNewbie1826/omo-webchat/internal/engines"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/omorpc"
	"github.com/DevNewbie1826/omo-webchat/internal/privhelper"
	"github.com/DevNewbie1826/omo-webchat/internal/session"
)

type userEngineDeps struct {
	accounts          *accounts.Manager
	supervisor        privhelper.Client
	identities        *identity.Store
	cursors           *cursorstore.Store
	sharedCredentials *credentials.Store
	// active reports server-side work on an engine; it is first called once
	// an engine exists, after the session manager is built.
	active        func(*omorpc.Client) bool
	engineChanged func(string, *engines.Engine)
	logger        *slog.Logger
}

// startUserEngines runs one engine per user in multi-user mode and returns
// the resolver that routes each chat to its owner's engine, plus teardown.
func startUserEngines(ctx context.Context, cfg *config.Config, deps userEngineDeps) (func(context.Context, string) (session.Engine, error), *engines.Pool, func()) {
	launcher := omorpc.NewEngineLauncher(ctx, omorpc.EngineLauncherConfig{
		Supervisor: deps.supervisor, Client: omorpc.Config{EventBuffer: 1024},
		ProviderKeyPlaceholders: providerKeyPlaceholders(deps.sharedCredentials, deps.logger),
	})
	pool, stopPool := deps.startPool(ctx, cfg, launcher)
	go pool.Run(ctx)
	stop := func() {
		stopPool()
		if err := launcher.Close(); err != nil {
			deps.logger.Error("closing engine launcher", "err", err)
		}
	}
	return pool.SessionEngines(deps.cursors.GetChat), pool, stop
}

// startPool builds the engine pool over launcher and keeps it in step with
// identity changes: locking or deleting a user stops that user's engine.
func (deps userEngineDeps) startPool(ctx context.Context, cfg *config.Config, launcher engines.Launcher) (*engines.Pool, func()) {
	pool := engines.NewPool(engines.Config{
		Accounts: deps.accounts, Launcher: launcher, MaxEngines: cfg.MaxEngines, IdleAfter: cfg.EngineIdle, Logger: deps.logger,
		AgentDirForUser: func(userID string) (string, error) {
			account, ok := deps.identities.Account(userID)
			if !ok || !account.Provisioned || account.Locked {
				return "", engines.ErrAgentDirectoryUnavailable
			}
			return filepath.Join(account.Home, ".omo", "agent"), nil
		},
		OnChange:        deps.engineChanged,
		Active:          func(_ string, client *omorpc.Client) bool { return deps.active(client) },
		SchedulesActive: engines.SupervisorSchedules(deps.supervisor),
	})
	lifecycle := newEngineLifecycle(ctx, pool, deps)
	cancelChanges := deps.identities.Subscribe(lifecycle.changed)
	return pool, func() {
		cancelChanges()
		lifecycle.close()
		pool.Close()
	}
}
