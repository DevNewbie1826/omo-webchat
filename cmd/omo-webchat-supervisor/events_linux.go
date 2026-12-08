//go:build linux

package main

import (
	"sync"

	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

type eventHub struct {
	mu   sync.Mutex
	subs map[*frameWriter]struct{}
}

func newEventHub() *eventHub { return &eventHub{subs: map[*frameWriter]struct{}{}} }

func (h *eventHub) add(w *frameWriter) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.subs[w] = struct{}{}
}

func (h *eventHub) remove(w *frameWriter) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.subs, w)
}

func (h *eventHub) publish(event privproto.Event) {
	h.mu.Lock()
	subs := make([]*frameWriter, 0, len(h.subs))
	for w := range h.subs {
		subs = append(subs, w)
	}
	h.mu.Unlock()
	for _, w := range subs {
		if err := w.write(event, nil); err != nil {
			h.remove(w)
			w.conn.Close()
		}
	}
}
