package engines

import (
	"context"
	"slices"
)

func (p *Pool) RequestRestart(ctx context.Context, userID string) (pending bool, running bool, err error) {
	p.mu.Lock()
	running = p.engines[userID] != nil
	p.mu.Unlock()
	if !running {
		return false, false, nil
	}
	restarted, err := p.restart(ctx, userID, true)
	if err != nil || restarted {
		return false, true, err
	}
	p.mu.Lock()
	running = p.engines[userID] != nil
	if running {
		p.pendingRestart[userID] = true
	}
	p.mu.Unlock()
	return running, running, nil
}

func (p *Pool) applyPendingResourceRestarts(ctx context.Context) {
	p.mu.Lock()
	pending := make([]string, 0, len(p.pendingRestart))
	for userID := range p.pendingRestart {
		pending = append(pending, userID)
	}
	p.mu.Unlock()
	slices.Sort(pending)
	for _, userID := range pending {
		if _, err := p.restart(ctx, userID, true); err != nil {
			p.cfg.Logger.WarnContext(ctx, "applying pending resource restart", "user_id", userID, "err", err)
		}
	}
}
