package sendqueue

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
)

// ImportFiltered copies queue state to a new file, excluding chats the caller
// did not import. The source is loaded and never written.
func ImportFiltered(sourcePath, destinationPath string, keep func(string) bool) ([]string, error) {
	source, err := filepath.Abs(filepath.Clean(sourcePath))
	if err != nil {
		return nil, fmt.Errorf("resolve source send queue: %w", err)
	}
	destination, err := filepath.Abs(filepath.Clean(destinationPath))
	if err != nil {
		return nil, fmt.Errorf("resolve destination send queue: %w", err)
	}
	if source == destination {
		return nil, errors.New("sendqueue: import source and destination must differ")
	}
	if keep == nil {
		return nil, errors.New("sendqueue: queue import filter is required")
	}
	sourceInfo, sourceErr := os.Stat(sourcePath)
	destinationInfo, destinationErr := os.Stat(destinationPath)
	if sourceErr == nil && destinationErr == nil && os.SameFile(sourceInfo, destinationInfo) {
		return nil, errors.New("sendqueue: import source and destination are the same file")
	}
	if sourceErr != nil && !errors.Is(sourceErr, os.ErrNotExist) {
		return nil, fmt.Errorf("inspect source send queue: %w", sourceErr)
	}
	if destinationErr != nil && !errors.Is(destinationErr, os.ErrNotExist) {
		return nil, fmt.Errorf("inspect destination send queue: %w", destinationErr)
	}
	queue, err := Load(sourcePath)
	if err != nil {
		return nil, fmt.Errorf("load source send queue: %w", err)
	}
	queue.mu.Lock()
	defer queue.mu.Unlock()
	dropped := make([]string, 0)
	for chatID := range queue.chats {
		if !keep(chatID) {
			delete(queue.chats, chatID)
			dropped = append(dropped, chatID)
		}
	}
	slices.Sort(dropped)
	queue.path = destinationPath
	if err := queue.persistLocked(); err != nil {
		return nil, fmt.Errorf("write imported send queue: %w", err)
	}
	return dropped, nil
}
