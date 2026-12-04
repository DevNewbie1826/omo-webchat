package api

import (
	"errors"
	"net/http"

	"github.com/DevNewbie1826/omo-webchat/internal/cursorstore"
	"github.com/DevNewbie1826/omo-webchat/internal/session"
)

type chatGoalResponse struct {
	Goal *session.GoalState `json:"goal"`
}

// handleGetChatGoal serves the live goal state for one catalog chat. The chat
// must belong to the workspace and its cwd must resolve inside the workspace.
// The goal document is keyed by the encoded raw chat cwd and the chat's
// durable session id, so the raw cwd is what gets encoded — matching the path
// the engine wrote.
func (s *Server) handleGetChatGoal(w http.ResponseWriter, r *http.Request) {
	workspace, chat := projectFrom(r.Context()).workspace, chatFrom(r.Context())
	if _, err := validatedChatCWD(workspace.Path, chat.CWD); err != nil {
		s.logger.Warn("rejecting unconfined chat goal lookup", "chat_id", chat.ID, "err", err)
		s.writeStoreError(w, cursorstore.ErrNotFound)
		return
	}
	agentDir, err := s.agentDirForChat(chat)
	if err != nil {
		s.logger.Error("resolving chat owner agent directory failed", "chat_id", chat.ID, "err", err)
		writeError(w, http.StatusInternalServerError, "internal server error")
		return
	}
	goal, err := session.ReadGoalState(r.Context(), session.AgentDirScope{
		AgentDir: agentDir, CWD: chat.CWD, DurableSessionID: chat.DurableSessionID,
	})
	if err != nil {
		if errors.Is(err, r.Context().Err()) {
			return
		}
		s.logger.Error("reading chat goal state failed", "chat_id", chat.ID, "err", err)
		writeError(w, http.StatusInternalServerError, "internal server error")
		return
	}
	writeJSON(w, http.StatusOK, chatGoalResponse{Goal: goal})
}
