package api

import (
	"net/http"
	"path/filepath"
	"strings"

	"github.com/DevNewbie1826/omo-webchat/internal/auth"
	"github.com/DevNewbie1826/omo-webchat/internal/cursorstore"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
)

func (s *Server) handleCreateWorkspace(w http.ResponseWriter, r *http.Request) {
	principal, ok := auth.PrincipalFrom(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "authentication required")
		return
	}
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
	multiUser := s.cfg != nil && s.cfg.MultiUser
	cloneURL := strings.TrimSpace(req.CloneURL)
	if cloneURL != "" && !s.validCloneRequest(w, principal.UserID, cloneURL) {
		return
	}
	if multiUser {
		symlink, err := s.projectPathIsSymlink(req.Path)
		if err != nil {
			s.writeStoreError(w, err)
			return
		}
		if symlink {
			writeJSON(w, http.StatusConflict, map[string]string{
				"error": "project path cannot be a symlink",
				"code":  "path_overlap",
			})
			return
		}
	}
	s.adoptionMu.Lock()
	defer s.adoptionMu.Unlock()
	if multiUser {
		candidate := filepath.Clean(req.Path)
		if strings.TrimSpace(req.Path) == "" {
			candidate = s.cfg.Root
		} else if !filepath.IsAbs(candidate) {
			candidate = filepath.Join(s.cfg.Root, candidate)
		}
		overlaps, err := s.projectPathOverlaps(candidate)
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
	var (
		path string
		err  error
	)
	if multiUser {
		path, err = s.resolveProjectFolderPath(req.Path)
	} else {
		path, err = s.resolvePath(req.Path)
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if cloneURL != "" && !s.validCloneTarget(w, path) {
		return
	}
	if s.strictProjectPaths() && !multiUser {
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
	if cloneURL != "" {
		if err = s.identities.SetProjectPendingClone(ws.ID, identity.ProjectClone{URL: cloneURL, UserID: principal.UserID}); err != nil {
			if rollbackErr := s.cursors.DeleteWorkspace(ws.ID); rollbackErr != nil {
				s.logger.Error("rolling back workspace after pending clone failure", "workspaceId", ws.ID, "err", rollbackErr)
			}
			if cleanupErr := s.identities.DeleteProject(ws.ID); cleanupErr != nil {
				s.logger.Error("cleaning identity records after pending clone failure", "workspaceId", ws.ID, "err", cleanupErr)
			}
			s.logger.Error("recording pending project clone failed", "workspaceId", ws.ID, "err", err)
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
	response := s.projectWorkspaceFor(ws, principal.UserID, identity.RoleOwner)
	if s.cfg != nil && s.cfg.MultiUser {
		response.Status = string(identity.ProjectProvisioning)
	}
	writeJSON(w, http.StatusCreated, response)
}
