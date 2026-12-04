package api

import (
	"context"
	"fmt"

	"github.com/DevNewbie1826/omo-webchat/internal/accounts"
	"github.com/DevNewbie1826/omo-webchat/internal/cursorstore"
	"github.com/DevNewbie1826/omo-webchat/internal/engines"
)

type projectLifecycleRuntime struct {
	context    context.Context
	accounts   *accounts.Manager
	enginePool *engines.Pool
	cursors    *cursorstore.Store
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
	return lifecycle, nil
}
