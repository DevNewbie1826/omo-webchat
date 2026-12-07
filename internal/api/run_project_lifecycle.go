package api

import (
	"context"
	"fmt"

	"github.com/DevNewbie1826/omo-webchat/internal/accounts"
	"github.com/DevNewbie1826/omo-webchat/internal/cursorstore"
	"github.com/DevNewbie1826/omo-webchat/internal/engines"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
)

type projectLifecycleRuntime struct {
	context    context.Context
	accounts   *accounts.Manager
	enginePool *engines.Pool
	cursors    *cursorstore.Store
	identities *identity.Store
}

func (runtime projectLifecycleRuntime) start() (*accounts.ProjectLifecycle, error) {
	lifecycle, err := accounts.NewProjectLifecycle(accounts.ProjectLifecycleConfig{
		Context: runtime.context, Manager: runtime.accounts,
		Workspaces: func() []cursorstore.Workspace { return runtime.cursors.ListWorkspaces() },
		RestartLost: func(ctx context.Context, userID string) error {
			return runtime.enginePool.Restart(ctx, userID)
		},
		RestartGained: func(ctx context.Context, userID string) (bool, error) {
			return runtime.enginePool.RestartIfIdle(ctx, userID)
		},
	})
	if err != nil {
		return nil, fmt.Errorf("configuring project lifecycle: %w", err)
	}
	if err := lifecycle.Startup(runtime.context); err != nil {
		return nil, fmt.Errorf("re-materializing project ACLs: %w", err)
	}
	// Implicit admin ownership and disabling change project roles without a
	// grant mutation; the sync runs off the identity flush path.
	cancel := runtime.identities.Subscribe(func(change identity.Change) {
		if change.Kind == "user" {
			go lifecycle.UsersChanged()
		}
	})
	context.AfterFunc(runtime.context, cancel)
	return lifecycle, nil
}
