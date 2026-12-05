package engines

import (
	"context"
	"sync"
)

// Acquire starts userID's engine if needed and holds it until release is called.
// The returned release function is safe to call more than once.
func (p *Pool) Acquire(ctx context.Context, userID string) (*Engine, func(), error) {
	engine, err := p.get(ctx, userID, true)
	if err != nil {
		return nil, nil, err
	}
	var once sync.Once
	return engine, func() {
		once.Do(func() { p.release(engine) })
	}, nil
}
