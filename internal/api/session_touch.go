package api

import (
	"net/http"

	"github.com/DevNewbie1826/omo-webchat/internal/cursorstore"
)

// handleTouchChat records explicit UI activation only. Binding, recovery and
// reconnect do not imply user intent, and this route never opens an engine.
func (s *Server) handleTouchChat(w http.ResponseWriter, r *http.Request) {
	chat := chatFrom(r.Context())
	if !cursorstore.IsLaunchableProvider(chat.Provider) {
		s.writeStoreError(w, cursorstore.ErrNotFound)
		return
	}
	s.chatLifecycleMu.Lock()
	defer s.chatLifecycleMu.Unlock()
	if s.chatDeleting[chat.ID] {
		writeError(w, http.StatusConflict, "chat deletion is already in progress")
		return
	}
	if err := s.cursors.TouchLastUsed(chat.ID); err != nil {
		s.writeStoreError(w, err)
		return
	}
	chat, err := s.cursors.GetChat(chat.ID)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	agentDir, err := s.agentDirForChat(chat)
	if err != nil {
		s.logger.Error("resolving chat owner agent directory failed", "chat_id", chat.ID, "err", err)
		writeError(w, http.StatusInternalServerError, "internal server error")
		return
	}
	disk, err := listDiskSessions(agentDir, chat.CWD)
	if err != nil {
		s.logger.Error("reading chat session history failed", "chat_id", chat.ID, "err", err)
		writeError(w, http.StatusInternalServerError, "internal server error")
		return
	}
	recency := chatRecencyMs(chat, disk)
	writeJSON(w, http.StatusOK, struct {
		RecencyMs int64 `json:"recencyMs"`
	}{recency})
}
