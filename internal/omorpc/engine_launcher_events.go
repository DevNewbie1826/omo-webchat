package omorpc

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

func (l *EngineLauncher) watchExits() {
	defer close(l.done)
	events := l.supervisor.Events()
	for {
		select {
		case <-l.ctx.Done():
			return
		case event, ok := <-events:
			if !ok {
				return
			}
			if event.Event != privproto.EventEngineExited {
				continue
			}
			var exited privproto.EngineExited
			if err := json.Unmarshal(event.Data, &exited); err != nil {
				l.disconnectEngines()
				return
			}
			l.disconnectExited(exited)
		}
	}
}

func (l *EngineLauncher) disconnectExited(exited privproto.EngineExited) {
	l.mu.Lock()
	engine := l.engines[exited.Username]
	if engine == nil || engine.id != exited.EngineID {
		l.mu.Unlock()
		return
	}
	if engine.restarting {
		engine.replacedExited = true
		l.mu.Unlock()
		return
	}
	delete(l.engines, exited.Username)
	client := engine.client
	l.mu.Unlock()
	if client != nil {
		if err := client.Close(); err != nil {
			l.mu.Lock()
			l.closeErr = errors.Join(l.closeErr, fmt.Errorf("omorpc: close exited engine client: %w", err))
			l.mu.Unlock()
		}
	}
}

func (l *EngineLauncher) disconnectEngines() {
	l.mu.Lock()
	clients := make([]*Client, 0, len(l.engines))
	for _, engine := range l.engines {
		if engine.client != nil {
			clients = append(clients, engine.client)
		}
	}
	clear(l.engines)
	l.mu.Unlock()
	var closeErr error
	for _, client := range clients {
		closeErr = errors.Join(closeErr, client.Close())
	}
	if closeErr != nil {
		l.mu.Lock()
		l.closeErr = errors.Join(l.closeErr, fmt.Errorf("omorpc: close clients after malformed supervisor event: %w", closeErr))
		l.mu.Unlock()
	}
}
