package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"path/filepath"
	"sort"
	"strings"

	"github.com/DevNewbie1826/omo-webchat/internal/cursorstore"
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
	writeJSON(w, http.StatusCreated, s.projectWorkspace(ws))
}
func (s *Server) handleDeleteWorkspace(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("wsId")

	// Serialize the complete stop-first transaction with chat opens. Metadata
	// must remain available until every provider route has reached a definitive
	// close outcome, so a transient stop failure can be retried safely.
	s.chatLifecycleMu.Lock()
	defer s.chatLifecycleMu.Unlock()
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
	w.WriteHeader(http.StatusNoContent)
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
