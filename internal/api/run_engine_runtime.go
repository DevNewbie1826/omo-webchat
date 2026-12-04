package api

import (
	"context"
	"errors"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/config"
	"github.com/DevNewbie1826/omo-webchat/internal/engines"
	"github.com/DevNewbie1826/omo-webchat/internal/rpcwatch"
)

type engineRestartRuntime struct {
	budget  time.Duration
	restart func(context.Context) (string, string, <-chan struct{}, error)
	watcher rpcwatch.Caller
}

func (s *Server) configureEngineRuntime(cfg *config.Config, pool *engines.Pool, runtime engineRestartRuntime) func() {
	s.restartBudget = runtime.budget
	s.restartEngine = runtime.restart
	if !cfg.MultiUser {
		return s.startRPCWatcher(runtime.watcher)
	}
	s.runningEngineUsers = func() []string {
		running := pool.Running()
		users := make([]string, 0, len(running))
		for _, engine := range running {
			users = append(users, engine.UserID)
		}
		return users
	}
	s.restartUserEngine = func(ctx context.Context, userID string) (string, string, error) {
		engine, ok := pool.Engine(userID)
		if !ok {
			return "", "", errors.New("engine stopped before restart")
		}
		before := engine.Client.ServerVersion()
		if err := pool.Restart(ctx, userID); err != nil {
			return before, "", err
		}
		restarted, ok := pool.Engine(userID)
		if !ok {
			return before, "", errors.New("restarted engine was not published")
		}
		return before, restarted.Client.ServerVersion(), nil
	}
	return s.stopEngineWatchers
}
