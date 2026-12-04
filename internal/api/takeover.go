package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/DevNewbie1826/omo-webchat/internal/adoptcopy"
	"github.com/DevNewbie1826/omo-webchat/internal/auth"
	"github.com/DevNewbie1826/omo-webchat/internal/cursorstore"
	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

type takeoverFailure struct {
	status int
	code   string
}

func (e *takeoverFailure) Error() string { return e.code }

func (s *Server) handleTakeoverChat(w http.ResponseWriter, r *http.Request) {
	if s.cfg == nil || !s.cfg.MultiUser {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "chat takeover requires multi-user mode", "code": "requires_multi_user"})
		return
	}
	principal, _ := auth.PrincipalFrom(r.Context())
	chat, err := s.takeoverChat(r.Context(), principal.UserID, chatFrom(r.Context()).ID)
	if err != nil {
		if s.writeTakeoverError(w, err) {
			return
		}
		s.logger.Error("taking over chat", "chatId", r.PathValue("chatId"), "owner", principal.UserID, "err", err)
		writeError(w, http.StatusInternalServerError, "internal server error")
		return
	}
	writeJSON(w, http.StatusOK, projectChat(chat))
}

func (s *Server) writeTakeoverError(w http.ResponseWriter, err error) bool {
	var failure *takeoverFailure
	if !errors.As(err, &failure) {
		return false
	}
	writeJSON(w, failure.status, map[string]string{"error": failure.code, "code": failure.code})
	return true
}

func (s *Server) takeoverChat(ctx context.Context, ownerID, chatID string) (cursorstore.Chat, error) {
	if s.supervisor == nil || s.identities == nil || s.cursors == nil {
		return cursorstore.Chat{}, errors.New("chat takeover dependencies unavailable")
	}
	s.chatLifecycleMu.Lock()
	_, err := s.cursors.GetChat(chatID)
	if err != nil {
		s.chatLifecycleMu.Unlock()
		return cursorstore.Chat{}, cursorstore.ErrNotFound
	}
	if s.chatDeleting[chatID] {
		s.chatLifecycleMu.Unlock()
		return cursorstore.Chat{}, &takeoverFailure{status: http.StatusConflict, code: "chat_lifecycle_conflict"}
	}
	s.chatDeleting[chatID] = true
	stopCtx, cancel := newChatStopContext(ctx, chatStopTimeout)
	var chat cursorstore.Chat
	if s.manager != nil {
		err = s.manager.StopContext(stopCtx, chatID)
	}
	cancel()
	if err == nil {
		chat, err = s.cursors.GetChat(chatID)
	}
	s.chatLifecycleMu.Unlock()
	if err != nil {
		s.finishTakeover(chatID)
		return cursorstore.Chat{}, fmt.Errorf("stopping chat before takeover: %w", err)
	}

	account, ok := s.identities.Account(ownerID)
	if !ok || account.Deleted || account.Locked || account.Username == "" || account.Home == "" {
		s.finishTakeover(chatID)
		return cursorstore.Chat{}, errors.New("takeover owner has no available account")
	}
	agentDir, err := s.agentDirForUser(ownerID)
	if err != nil {
		s.finishTakeover(chatID)
		return cursorstore.Chat{}, fmt.Errorf("resolving takeover owner directory: %w", err)
	}
	if chat.SessionFile == "" {
		s.finishTakeover(chatID)
		return cursorstore.Chat{}, &takeoverFailure{status: http.StatusConflict, code: "takeover_source_unavailable"}
	}
	source, allowed := s.resolveTakeoverSource(chat.SessionFile)
	if !allowed {
		s.finishTakeover(chatID)
		return cursorstore.Chat{}, &takeoverFailure{status: http.StatusConflict, code: "takeover_source_unavailable"}
	}
	ownedDir := filepath.Join(agentDir, "sessions")
	destination := filepath.Join(ownedDir, adoptcopy.DestinationName(chat.ID))
	args := privproto.CopyFileAsArgs{Username: account.Username, Src: source, Dst: destination}
	if err := s.supervisor.CopyFileAs(ctx, args); err != nil {
		s.finishTakeover(chatID)
		return cursorstore.Chat{}, fmt.Errorf("copying takeover session: %w", err)
	}

	updated := chat
	updated.SessionFile = destination
	updated.SessionProvenance = cursorstore.SessionProvenanceAdopted
	updated.EngineOwner = ownerID
	s.chatLifecycleMu.Lock()
	swapped, err := s.cursors.CompareAndSwapChat(chat, updated, s.cursors.OwnedSessionDir(), ownedDir)
	if err == nil && swapped {
		s.bumpChatLifecycleVersion(chatID)
	}
	if err == nil && swapped {
		delete(s.chatDeleting, chatID)
		s.chatLifecycleMu.Unlock()
		if s.manager != nil {
			s.manager.RecordNotice(chatID, map[string]any{"kind": "chat_taken_over", "engineOwner": ownerID})
		}
		return updated, nil
	}
	s.chatLifecycleMu.Unlock()
	if cleanupErr := s.supervisor.RemoveAs(ctx, privproto.RemoveAsArgs{Username: account.Username, Path: destination}); cleanupErr != nil {
		s.logger.Error("removing uncommitted takeover copy", "chatId", chatID, "path", destination, "err", cleanupErr)
	}
	s.finishTakeover(chatID)
	if err != nil {
		return cursorstore.Chat{}, fmt.Errorf("installing takeover cursor: %w", err)
	}
	return cursorstore.Chat{}, &takeoverFailure{status: http.StatusConflict, code: "chat_cursor_changed"}
}

func (s *Server) finishTakeover(chatID string) {
	s.chatLifecycleMu.Lock()
	delete(s.chatDeleting, chatID)
	s.chatLifecycleMu.Unlock()
}

func (s *Server) resolveTakeoverSource(source string) (string, bool) {
	source, err := filepath.Abs(filepath.Clean(source))
	if err != nil {
		return "", false
	}
	resolvedSource, err := filepath.EvalSymlinks(source)
	if err != nil {
		return "", false
	}
	roots := []string{s.cursors.StateDir()}
	if s.cfg.LegacyAgentDir != "" {
		roots = append(roots, s.cfg.LegacyAgentDir)
	}
	for _, account := range s.identities.Accounts() {
		if account.Home != "" && !account.Deleted {
			roots = append(roots, filepath.Join(account.Home, ".omo", "agent", "sessions"))
		}
	}
	for _, root := range roots {
		root, err := filepath.Abs(filepath.Clean(root))
		if err != nil {
			continue
		}
		root, err = filepath.EvalSymlinks(root)
		if err != nil {
			continue
		}
		relative, err := filepath.Rel(root, resolvedSource)
		if err == nil && relative != "." && relative != ".." &&
			!strings.HasPrefix(relative, ".."+string(filepath.Separator)) && !filepath.IsAbs(relative) {
			return source, true
		}
	}
	return "", false
}
