package privhelper

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

func (c *SocketClient) runEvents(ctx context.Context, done chan<- struct{}) {
	defer close(done)
	delay := c.config.ReconnectInitial
	for ctx.Err() == nil {
		reconnected := c.consumeEvents(ctx)
		if ctx.Err() != nil {
			return
		}
		if reconnected {
			delay = c.config.ReconnectInitial
		}
		timer := c.config.clock.NewTimer(delay)
		select {
		case <-timer.C():
		case <-ctx.Done():
			timer.Stop()
			return
		}
		delay *= 2
		if delay > c.config.ReconnectMax {
			delay = c.config.ReconnectMax
		}
	}
}

func (c *SocketClient) consumeEvents(ctx context.Context) bool {
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", c.socketPath)
	if err != nil {
		return false
	}
	defer conn.Close()
	connClosed := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.Close()
		case <-connClosed:
		}
	}()
	defer close(connClosed)
	requestCtx, cancel := withDefaultDeadline(ctx)
	defer cancel()
	if deadline, ok := requestCtx.Deadline(); ok {
		if err := conn.SetDeadline(deadline); err != nil {
			return false
		}
	}
	id := fmt.Sprintf("event-%d", c.nextID.Add(1))
	request := privproto.Request{ID: id, Op: privproto.OpSubscribe, Args: json.RawMessage("{}"), TimeoutMs: requestTimeoutMs(requestCtx)}
	if err := json.NewEncoder(conn).Encode(request); err != nil {
		return false
	}
	reader := bufio.NewReaderSize(conn, 64<<10)
	response, err := readFrame(reader)
	if err != nil {
		return false
	}
	if response.ID != id {
		return false
	}
	if response.Error != nil {
		return false
	}
	if !response.OK {
		return false
	}
	if err := conn.SetDeadline(time.Time{}); err != nil {
		return false
	}
	for {
		line, err := readLine(reader)
		if err != nil {
			return true
		}
		event, err := decodeEvent(line)
		if err != nil {
			return true
		}
		select {
		case c.events <- event:
		case <-ctx.Done():
			return true
		}
	}
}
