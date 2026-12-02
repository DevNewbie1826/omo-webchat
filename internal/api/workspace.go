package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/DevNewbie1826/omo-webchat/internal/cursorstore"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
)

type createWorkspaceRequest struct {
	Name string `json:"name"`
	Path string `json:"path"`
}
type renameRequest struct {
	Name string `json:"name"`
}
type chatResponse struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	NameSource  string `json:"nameSource,omitempty"`
	WsID        string `json:"wsId"`
	CWD         string `json:"cwd"`
	PiSessionID string `json:"piSessionId,omitempty"`
	Provider    string `json:"provider"`
	CreatedAt   int64  `json:"createdAt"`
	LastUsedAt  int64  `json:"lastUsedAt,omitempty"`
}
type workspaceResponse struct {
	ID    string         `json:"id"`
	Name  string         `json:"name"`
	Path  string         `json:"path"`
	Role  string         `json:"role,omitempty"`
	Chats []chatResponse `json:"chats"`
}

func projectChat(c cursorstore.Chat) chatResponse {
	identity := c.SessionFile
	if identity == "" {
		identity = c.DurableSessionID
	}
	createdAt := cursorstore.RecencyMillis(cursorstore.Chat{CreatedAt: c.CreatedAt})
	lastUsedAt := cursorstore.RecencyMillis(cursorstore.Chat{LastUsedAt: c.LastUsedAt})
	return chatResponse{ID: c.ID, Name: c.Name, NameSource: c.NameSource, WsID: c.WorkspaceID, CWD: c.CWD, PiSessionID: identity, Provider: "omo", CreatedAt: createdAt, LastUsedAt: lastUsedAt}
}
func (s *Server) projectWorkspace(ws cursorstore.Workspace) workspaceResponse {
	rows := s.cursors.ListChats(ws.ID)
	sort.SliceStable(rows, func(i, j int) bool {
		ai, aj := cursorstore.RecencyMillis(rows[i]), cursorstore.RecencyMillis(rows[j])
		if ai != aj {
			return ai > aj
		}
		return rows[i].ID < rows[j].ID
	})
	chats := make([]chatResponse, len(rows))
	for i, c := range rows {
		chats[i] = projectChat(c)
	}
	return workspaceResponse{ID: ws.ID, Name: ws.Name, Path: ws.Path, Chats: chats}
}
func (s *Server) handleListWorkspaces(w http.ResponseWriter, r *http.Request) {
	s.adoptionMu.Lock()
	defer s.adoptionMu.Unlock()
	rows := s.cursors.ListWorkspaces()
	visible := s.visibleProjects(r)
	out := make([]workspaceResponse, 0, len(rows))
	for _, ws := range rows {
		role, ok := visible[ws.ID]
		if !ok {
			continue
		}
		project := s.projectWorkspace(ws)
		project.Role = role.String()
		out = append(out, project)
	}
	writeJSON(w, http.StatusOK, out)
}
func newID(prefix string) (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return prefix + hex.EncodeToString(b), nil
}
func (s *Server) handleCreateWorkspace(w http.ResponseWriter, r *http.Request) {
	var req createWorkspaceRequest
	if decodeJSON(r, &req) != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		writeError(w, http.StatusBadRequest, "name is required")
		return
	}
	path, err := s.resolvePath(req.Path)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.adoptionMu.Lock()
	defer s.adoptionMu.Unlock()
	if s.strictProjectPaths() {
		overlaps, err := s.projectPathOverlaps(path)
		if err != nil {
			s.writeStoreError(w, err)
			return
		}
		if overlaps {
			writeJSON(w, http.StatusConflict, map[string]string{
				"error": "path overlaps an existing project",
				"code":  "path_overlap",
			})
			return
		}
	}
	id, err := newID("ws-")
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	ws := cursorstore.Workspace{ID: id, Name: name, Path: path}
	if err = s.cursors.SaveWorkspace(ws); err != nil {
		s.writeStoreError(w, err)
		return
	}
	principal := principalFromRequest(r)
	if s.identities != nil {
		if err = s.identities.PutGrant(identity.Grant{
			ProjectID: ws.ID,
			Principal: "user:" + principal.UserID,
			Role:      identity.RoleOwner,
		}); err != nil {
			if rollbackErr := s.cursors.DeleteWorkspace(ws.ID); rollbackErr != nil {
				s.logger.Error("rolling back workspace after owner grant failure", "workspaceId", ws.ID, "err", rollbackErr)
			}
			if cleanupErr := s.identities.DeleteProject(ws.ID); cleanupErr != nil {
				s.logger.Error("cleaning identity records after owner grant failure", "workspaceId", ws.ID, "err", cleanupErr)
			}
			s.logger.Error("creating workspace owner grant failed", "workspaceId", ws.ID, "err", err)
			writeError(w, http.StatusInternalServerError, "internal server error")
			return
		}
	}
	if s.projectLifecycle != nil {
		if err = s.projectLifecycle.Created(r.Context(), ws); err != nil {
			if rollbackErr := s.cursors.DeleteWorkspace(ws.ID); rollbackErr != nil {
				s.logger.Error("rolling back workspace after project lifecycle failure", "workspaceId", ws.ID, "err", rollbackErr)
			}
			if s.identities != nil {
				if cleanupErr := s.identities.DeleteProject(ws.ID); cleanupErr != nil {
					s.logger.Error("cleaning identity records after project lifecycle failure", "workspaceId", ws.ID, "err", cleanupErr)
				}
			}
			if cleanupErr := s.projectLifecycle.Deleted(r.Context(), ws); cleanupErr != nil {
				s.logger.Error("cleaning project lifecycle after creation failure", "workspaceId", ws.ID, "err", cleanupErr)
			}
			s.logger.Error("creating project lifecycle failed", "workspaceId", ws.ID, "err", err)
			writeError(w, http.StatusInternalServerError, "internal server error")
			return
		}
	}
	response := s.projectWorkspace(ws)
	response.Role = s.projectRole(principal, ws.ID).String()
	writeJSON(w, http.StatusCreated, response)
}
func (s *Server) handleDeleteWorkspace(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("wsId")
	ws := projectFrom(r.Context()).workspace
	if ws.ID == "" {
		var err error
		ws, err = s.cursors.GetWorkspace(id)
		if err != nil {
			s.writeStoreError(w, err)
			return
		}
	}

	// Serialize the complete stop-first transaction with chat opens. Metadata
	// must remain available until every provider route has reached a definitive
	// close outcome, so a transient stop failure can be retried safely.
	s.adoptionMu.Lock()
	defer s.adoptionMu.Unlock()
	s.chatLifecycleMu.Lock()
	chatLifecycleLocked := true
	unlockChatLifecycle := func() {
		if chatLifecycleLocked {
			s.chatLifecycleMu.Unlock()
			chatLifecycleLocked = false
		}
	}
	defer unlockChatLifecycle()
	chats := s.workspaceLifecycleChats(id)
	for _, c := range chats {
		s.chatDeleting[c.ID] = true
		s.bumpChatLifecycleVersion(c.ID)
	}
	clearDeleting := func() {
		for _, c := range chats {
			delete(s.chatDeleting, c.ID)
		}
	}

	var stopErr error
	if s.manager != nil {
		for _, c := range chats {
			stopCtx, cancel := newChatStopContext(context.Background(), chatStopTimeout)
			err := s.manager.StopContext(stopCtx, c.ID)
			cancel()
			if err != nil && stopErr == nil {
				stopErr = err
			}
		}
	}
	if stopErr != nil {
		clearDeleting()
		writeError(w, http.StatusInternalServerError, "failed to stop workspace chats")
		return
	}
	if s.queue != nil {
		for _, c := range chats {
			if err := s.queue.Delete(c.ID); err != nil {
				clearDeleting()
				s.writeStoreError(w, err)
				return
			}
		}
	}
	remove := func() error { return s.cursors.DeleteWorkspace(id) }
	var deleteErr error
	if s.manager != nil {
		// A stop can wait for an acquisition to persist a new cursor. Capture
		// every current durable before the workspace removes its owners.
		identities := make(map[string]string)
		for _, c := range s.workspaceLifecycleChats(id) {
			identities[c.ID] = c.DurableSessionID
		}
		deleteErr = s.manager.DeleteChatIdentities(identities, remove)
	} else {
		deleteErr = remove()
	}
	if deleteErr != nil {
		clearDeleting()
		s.writeStoreError(w, deleteErr)
		return
	}
	clearDeleting()
	unlockChatLifecycle()
	if s.identities != nil {
		if err := s.identities.DeleteProject(id); err != nil {
			s.logger.Error("deleting project identity records failed", "workspaceId", id, "err", err)
		}
	}
	if s.projectLifecycle != nil {
		if err := s.projectLifecycle.Deleted(r.Context(), ws); err != nil {
			s.logger.Error("deleting project lifecycle failed", "workspaceId", id, "err", err)
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) strictProjectPaths() bool {
	return s.cfg != nil && (s.cfg.OIDCIssuer != "" || s.cfg.MultiUser)
}

func (s *Server) projectPathOverlaps(path string) (bool, error) {
	candidate, err := filepath.Abs(filepath.Clean(path))
	if err != nil {
		return false, err
	}
	for _, workspace := range s.cursors.ListWorkspaces() {
		existing, err := filepath.Abs(filepath.Clean(workspace.Path))
		if err != nil {
			return false, err
		}
		candidateInfo, candidateErr := os.Stat(candidate)
		if candidateErr != nil && !os.IsNotExist(candidateErr) {
			return false, candidateErr
		}
		existingInfo, existingErr := os.Stat(existing)
		if existingErr != nil && !os.IsNotExist(existingErr) {
			return false, existingErr
		}
		if existingErr == nil {
			overlaps, err := pathHasFileIdentity(candidate, existingInfo)
			if err != nil {
				return false, err
			}
			if overlaps {
				return true, nil
			}
		}
		if candidateErr == nil {
			overlaps, err := pathHasFileIdentity(existing, candidateInfo)
			if err != nil {
				return false, err
			}
			if overlaps {
				return true, nil
			}
		}
	}
	return false, nil
}

func pathHasFileIdentity(path string, target os.FileInfo) (bool, error) {
	for current := filepath.Clean(path); ; current = filepath.Dir(current) {
		info, err := os.Stat(current)
		if err == nil && os.SameFile(info, target) {
			return true, nil
		}
		if err != nil && !os.IsNotExist(err) {
			return false, err
		}
		parent := filepath.Dir(current)
		if parent == current {
			return false, nil
		}
	}
}

// workspaceLifecycleChats uses raw metadata because resumable and retiring
// manager routes are intentionally absent from live/UI projections.
func (s *Server) workspaceLifecycleChats(workspaceID string) []cursorstore.Chat {
	return s.cursors.ListChatsRaw(workspaceID)
}

func (s *Server) handleRenameWorkspace(w http.ResponseWriter, r *http.Request) {
	var req renameRequest
	if decodeJSON(r, &req) != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		writeError(w, http.StatusBadRequest, "name is required")
		return
	}
	ws, err := s.cursors.RenameWorkspace(r.PathValue("wsId"), name)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	response := s.projectWorkspace(ws)
	response.Role = projectFrom(r.Context()).role.String()
	writeJSON(w, http.StatusOK, response)
}
func (s *Server) resolvePath(p string) (string, error) {
	if strings.TrimSpace(p) == "" {
		return s.cfg.Root, nil
	}
	cleaned := filepath.Clean(p)
	if !filepath.IsAbs(cleaned) {
		cleaned = filepath.Join(s.cfg.Root, cleaned)
	}
	resolved, err := filepath.EvalSymlinks(cleaned)
	if err != nil {
		return "", err
	}
	if resolved != s.cfg.Root && !strings.HasPrefix(resolved, s.cfg.Root+string(filepath.Separator)) {
		return "", errOutsideRoot
	}
	return resolved, nil
}

var errOutsideRoot = &pathError{msg: "path is outside the allowed root"}

type pathError struct{ msg string }

func (e *pathError) Error() string { return e.msg }
