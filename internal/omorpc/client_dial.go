package omorpc

import (
	"context"
	"fmt"
	"net"
)

func (c *Client) establish(ctx context.Context, flight *connectFlight) (*connectionEpoch, error) {
	var conn net.Conn
	var err error
	if c.cfg.Dial == nil {
		conn, err = dialEndpoint(ctx, c.socketPath)
	} else {
		conn, err = c.cfg.Dial(ctx)
	}
	if err != nil {
		return nil, fmt.Errorf("%w: dial %s: %w", ErrDisconnected, c.socketPath, err)
	}

	c.mu.Lock()
	if c.closed || (flight != nil && c.connecting != flight) {
		c.mu.Unlock()
		_ = conn.Close()
		return nil, ErrDisconnected
	}
	c.epoch++
	prev := c.current
	ep := &connectionEpoch{number: c.epoch, conn: conn, events: newEventStream(c.cfg.EventBuffer, &c.dropped), previous: prev}
	c.current = ep
	c.info = nil
	c.wg.Add(1)
	c.mu.Unlock()

	go func() {
		defer c.wg.Done()
		c.readLoop(ep)
	}()
	return ep, nil
}
