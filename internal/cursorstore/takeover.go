package cursorstore

import (
	"fmt"
	"path/filepath"
)

// IsOwnedSession reports whether chat carries adopted-copy provenance and its
// file is under the cursor store or a direct child of an owner sessions dir.
func IsOwnedSession(chat Chat, ownedDirs ...string) bool {
	if chat.SessionProvenance != SessionProvenanceAdopted || chat.SessionFile == "" {
		return false
	}
	sessionFile, err := filepath.Abs(filepath.Clean(chat.SessionFile))
	if err != nil {
		return false
	}
	for _, dir := range ownedDirs {
		ownedDir, err := filepath.Abs(filepath.Clean(dir))
		if err == nil && filepath.Dir(sessionFile) == ownedDir {
			return true
		}
	}
	if chat.EngineOwner == "" {
		return false
	}
	sessionDir := filepath.Dir(sessionFile)
	agentDir := filepath.Dir(sessionDir)
	return filepath.Base(sessionDir) == "sessions" &&
		filepath.Base(agentDir) == "agent" &&
		filepath.Base(filepath.Dir(agentDir)) == ".omo"
}

// GetChatForOpen returns only identities safe to pass to the provider. The
// caller supplies any per-user sessions directory that owns an adopted copy.
func (s *Store) GetChatForOpen(id string, ownedDirs ...string) (Chat, error) {
	chat, err := s.GetChat(id)
	if err != nil {
		return Chat{}, err
	}
	if chat.SessionFile != "" && !IsOwnedSession(chat, append([]string{s.OwnedSessionDir()}, ownedDirs...)...) &&
		!IsInPlaceSession(chat) && !IsNativeSession(chat) {
		return Chat{}, fmt.Errorf("%w: chat %q", ErrAdoptionRequired, id)
	}
	return chat, nil
}

// CompareAndSwapChat installs an updated chat only when its persisted cursor
// still equals expected. Adopted destinations must be owned by an allowed dir.
func (s *Store) CompareAndSwapChat(expected, updated Chat, ownedDirs ...string) (bool, error) {
	if expected.ID == "" || updated.ID != expected.ID || updated.WorkspaceID != expected.WorkspaceID {
		return false, ErrNotFound
	}
	if err := validateNameSource(updated.NameSource); err != nil {
		return false, err
	}
	if updated.SessionProvenance == SessionProvenanceAdopted &&
		!IsOwnedSession(updated, ownedDirs...) {
		return false, fmt.Errorf("%w: invalid owned session destination", ErrAdoptionRequired)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current, ok := s.data.Chats[expected.ID]
	if !ok {
		return false, ErrNotFound
	}
	if current != expected {
		return false, nil
	}
	candidate := cloneState(s.data)
	candidate.Chats[updated.ID] = updated
	if err := s.flushLocked(candidate); err != nil {
		return false, err
	}
	return true, nil
}
