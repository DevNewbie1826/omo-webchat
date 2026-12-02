package sendqueue

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
)

func Load(path string) (*Store, error) {
	s := &Store{path: path, chats: make(map[string]chatQueue)}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read send queue: %w", err)
	}
	var state diskState
	if err := json.Unmarshal(data, &state); err != nil {
		return nil, fmt.Errorf("decode send queue: %w", err)
	}
	if state.Version != 1 {
		return nil, fmt.Errorf("decode send queue: unsupported version %d", state.Version)
	}
	if state.Chats != nil {
		s.chats = state.Chats
	}
	for chatID, queue := range s.chats {
		migratePreparedText := func(item *Item) {
			if item.DispatchText != "" {
				return
			}
			line, text, hasLine := strings.Cut(item.Text, "\n")
			if hasLine && strings.HasPrefix(line, "⟦from:") && strings.HasSuffix(line, "⟧") {
				item.Text = text
			}
		}
		for i := range queue.Items {
			migratePreparedText(&queue.Items[i])
		}
		if queue.Dispatching != nil && queue.Dispatching.DispatchState != DispatchAttempted {
			migratePreparedText(queue.Dispatching)
		}
		queue.Items = cloneItems(queue.Items)
		queue.Dispatching = cloneItemPtr(queue.Dispatching)
		s.chats[chatID] = queue
	}
	return s, nil
}
