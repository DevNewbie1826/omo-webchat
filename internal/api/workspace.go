package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"sort"
	"strings"

	"github.com/DevNewbie1826/omo-webchat/internal/auth"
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
	CanDelete   bool   `json:"canDelete,omitempty"`
	createdBy   string `json:"-"`
}
type workspaceResponse struct {
	ID                    string         `json:"id"`
	Name                  string         `json:"name"`
	Path                  string         `json:"path"`
	Role                  string         `json:"role,omitempty"`
	Status                string         `json:"status,omitempty"`
	ProvisioningError     string         `json:"provisioningError,omitempty"`
	FollowersCanReadFiles bool           `json:"followersCanReadFiles,omitempty"`
	Chats                 []chatResponse `json:"chats"`
}

func projectChat(c cursorstore.Chat) chatResponse {
	identity := c.SessionFile
	if identity == "" {
		identity = c.DurableSessionID
	}
	createdAt := cursorstore.RecencyMillis(cursorstore.Chat{CreatedAt: c.CreatedAt})
	lastUsedAt := cursorstore.RecencyMillis(cursorstore.Chat{LastUsedAt: c.LastUsedAt})
	return chatResponse{
		ID: c.ID, Name: c.Name, NameSource: c.NameSource, WsID: c.WorkspaceID, CWD: c.CWD,
		PiSessionID: identity, Provider: "omo", CreatedAt: createdAt, LastUsedAt: lastUsedAt,
		createdBy: c.CreatedBy,
	}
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

func (s *Server) projectWorkspaceFor(ws cursorstore.Workspace, userID string, role identity.Role) workspaceResponse {
	response := s.projectWorkspace(ws)
	response.Role = role.String()
	if s.identities != nil {
		if settings, ok := s.identities.ProjectSettings(ws.ID); ok {
			response.FollowersCanReadFiles = settings.FollowersCanReadFiles
			response.Status = string(settings.Provisioning)
			response.ProvisioningError = settings.ProvisioningError
		}
	}
	for i := range response.Chats {
		chat := &response.Chats[i]
		chat.CanDelete = role == identity.RoleOwner || role == identity.RoleEditor && chat.createdBy == userID
	}
	return response
}

func (s *Server) projectReady(wsID string) bool {
	if s.cfg == nil || !s.cfg.MultiUser || s.identities == nil {
		return true
	}
	settings, ok := s.identities.ProjectSettings(wsID)
	return ok && settings.Provisioning == identity.ProjectProvisioningReady
}

func (s *Server) writeProjectProvisioning(w http.ResponseWriter) {
	writeJSON(w, http.StatusConflict, map[string]string{
		"error": "project provisioning is incomplete",
		"code":  "project_provisioning",
	})
}

func (s *Server) handleRetryProjectProvisioning(w http.ResponseWriter, r *http.Request) {
	ws := projectFrom(r.Context()).workspace
	if s.cfg == nil || !s.cfg.MultiUser {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "requires_multi_user", "code": "requires_multi_user"})
		return
	}
	if err := s.projectLifecycle.Retry(r.Context(), ws); err != nil {
		s.logger.Error("retrying project provisioning", "workspaceId", ws.ID, "err", err)
		writeError(w, http.StatusInternalServerError, "failed to start project provisioning")
		return
	}
	writeJSON(w, http.StatusAccepted, s.projectWorkspaceFor(ws, "", projectFrom(r.Context()).role))
}

func (s *Server) handleListWorkspaces(w http.ResponseWriter, r *http.Request) {
	s.adoptionMu.Lock()
	defer s.adoptionMu.Unlock()
	rows := s.cursors.ListWorkspaces()
	visible := s.visibleProjects(r)
	principal, _ := auth.PrincipalFrom(r.Context())
	out := make([]workspaceResponse, 0, len(rows))
	for _, ws := range rows {
		role, ok := visible[ws.ID]
		if !ok {
			continue
		}
		out = append(out, s.projectWorkspaceFor(ws, principal.UserID, role))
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
	principal, _ := auth.PrincipalFrom(r.Context())
	response := s.projectWorkspaceFor(ws, principal.UserID, projectFrom(r.Context()).role)
	writeJSON(w, http.StatusOK, response)
}
