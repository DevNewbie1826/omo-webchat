package engines

import (
	"context"
	"errors"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/omorpc"
)

// SweepIdle stops every engine unused for IdleAfter that has no hold and no
// server-side work.
func (p *Pool) SweepIdle(ctx context.Context) {
	now := p.cfg.Now()
	p.mu.Lock()
	victims := p.idleOrderLocked()
	p.mu.Unlock()
	p.applyPendingResourceRestarts(ctx)
	for _, victim := range victims {
		if now.Sub(victim.lastUsed) < p.cfg.IdleAfter || p.engineBusy(ctx, victim.engine) {
			continue
		}
		p.stopIfUnused(ctx, victim)
	}
}

// engineBusy reports server-side work or scheduled prompts on engine.
// Unknown schedule state, from no probe or a failed one, counts as busy.
func (p *Pool) engineBusy(ctx context.Context, engine *Engine) bool {
	if p.cfg.Active(engine.UserID, engine.Client) {
		return true
	}
	if p.cfg.SchedulesActive == nil {
		return true
	}
	scheduled, err := p.cfg.SchedulesActive(ctx, engine.account)
	if err != nil {
		p.cfg.Logger.WarnContext(ctx, "reading engine schedule state; keeping the engine", "user_id", engine.UserID, "err", err)
		return true
	}
	return scheduled
}

// Run sweeps idle engines until ctx ends.
func (p *Pool) Run(ctx context.Context) {
	ticker := time.NewTicker(max(p.cfg.IdleAfter/4, time.Second))
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			p.SweepIdle(ctx)
		}
	}
}

// stopIfUnused stops victim only if nobody used, held or claimed it since it
// was judged idle.
func (p *Pool) stopIfUnused(ctx context.Context, victim candidate) bool {
	engine := victim.engine
	p.mu.Lock()
	if p.engines[engine.UserID] != engine || p.ops[engine.UserID] != nil || engine.holds != 0 || !engine.lastUsed.Equal(victim.lastUsed) {
		p.mu.Unlock()
		return false
	}
	op := &operation{done: make(chan struct{})}
	p.ops[engine.UserID] = op
	p.mu.Unlock()
	err := p.stop(ctx, engine, op)
	if err != nil {
		p.cfg.Logger.WarnContext(ctx, "stopping idle engine", "user_id", engine.UserID, "err", err)
	}
	return err == nil
}

// stop ends engine through the launcher and retires it. A failed stop keeps
// the engine counted, since it may still be running.
func (p *Pool) stop(ctx context.Context, engine *Engine, op *operation) error {
	err := p.cfg.Launcher.Stop(ctx, engine.account)
	if errors.Is(err, omorpc.ErrDaemonNotOwned) {
		err = nil
	}
	p.mu.Lock()
	delete(p.ops, engine.UserID)
	delete(p.pendingRestart, engine.UserID)
	close(op.done)
	if err != nil {
		p.mu.Unlock()
		return err
	}
	delete(p.engines, engine.UserID)
	close(engine.done)
	p.mu.Unlock()
	if p.cfg.OnChange != nil {
		p.cfg.OnChange(engine.UserID, nil)
	}
	return nil
}

// claim reserves userID's slot for a lifecycle operation on its running
// engine; a nil engine means there is nothing to operate on.
func (p *Pool) claim(ctx context.Context, userID string) (*Engine, *operation, error) {
	for {
		p.mu.Lock()
		if op := p.ops[userID]; op != nil {
			p.mu.Unlock()
			select {
			case <-op.done:
				continue
			case <-ctx.Done():
				return nil, nil, ctx.Err()
			}
		}
		engine := p.engines[userID]
		if engine == nil {
			p.mu.Unlock()
			return nil, nil, nil
		}
		op := &operation{done: make(chan struct{})}
		p.ops[userID] = op
		p.mu.Unlock()
		return engine, op, nil
	}
}

// Stop stops userID's engine once any in-flight start or restart finishes,
// for example when the user is locked or deleted. It does not close
// admission: call Disable first so no new engine starts.
func (p *Pool) Stop(ctx context.Context, userID string) error {
	engine, op, err := p.claim(ctx, userID)
	if engine == nil {
		return err
	}
	return p.stop(ctx, engine, op)
}

// Restart replaces userID's running engine, so it picks up changed OS groups.
// A user without a running engine gets the change on its next start.
func (p *Pool) Restart(ctx context.Context, userID string) error {
	_, err := p.restart(ctx, userID, false)
	return err
}

func (p *Pool) RestartIfIdle(ctx context.Context, userID string) (bool, error) {
	return p.restart(ctx, userID, true)
}

func (p *Pool) restart(ctx context.Context, userID string, onlyIdle bool) (bool, error) {
	engine, op, err := p.claim(ctx, userID)
	if engine == nil {
		p.mu.Lock()
		delete(p.pendingRestart, userID)
		p.mu.Unlock()
		return true, err
	}
	if onlyIdle {
		p.mu.Lock()
		held := engine.holds != 0
		p.mu.Unlock()
		if held || p.engineBusy(ctx, engine) {
			p.mu.Lock()
			delete(p.ops, userID)
			close(op.done)
			p.mu.Unlock()
			return false, nil
		}
	}
	p.mu.Lock()
	delete(p.pendingRestart, userID)
	p.mu.Unlock()
	if p.cfg.OnChange != nil {
		p.cfg.OnChange(userID, nil)
	}
	client, err := p.cfg.Launcher.Restart(ctx, engine.account)
	p.mu.Lock()
	delete(p.ops, userID)
	close(op.done)
	delete(p.engines, userID)
	close(engine.done)
	if err != nil {
		p.mu.Unlock()
		return false, err
	}
	restarted := &Engine{UserID: userID, Client: client, account: engine.account, launcher: p.cfg.Launcher, done: make(chan struct{}), lastUsed: engine.lastUsed}
	p.engines[userID] = restarted
	p.mu.Unlock()
	if p.cfg.OnChange != nil {
		p.cfg.OnChange(userID, restarted)
	}
	return true, nil
}

// Close stops handing out engines and retires the ones it holds; the engines
// themselves keep running for the launcher to manage.
func (p *Pool) Close() {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.closed = true
	engines := make([]*Engine, 0, len(p.engines))
	for userID, engine := range p.engines {
		close(engine.done)
		delete(p.engines, userID)
		engines = append(engines, engine)
	}
	clear(p.pendingRestart)
	p.mu.Unlock()
	if p.cfg.OnChange != nil {
		for _, engine := range engines {
			p.cfg.OnChange(engine.UserID, nil)
		}
	}
}
