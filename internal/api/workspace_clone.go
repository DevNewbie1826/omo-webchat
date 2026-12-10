package api

import (
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"

	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

// validCloneRequest allows clones only in multi-user mode, where they run as
// the caller's own OS account.
func (s *Server) validCloneRequest(w http.ResponseWriter, userID, cloneURL string) bool {
	if s.cfg == nil || !s.cfg.MultiUser || s.identities == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "cloning a repository requires multi-user mode", "code": "requires_multi_user"})
		return false
	}
	if userID == "local" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "the local admin has no account to clone as", "code": "clone_requires_account"})
		return false
	}
	if err := privproto.ValidateCloneURL(cloneURL); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error(), "code": "invalid_clone_url"})
		return false
	}
	return true
}

// validCloneTarget requires a new or empty folder below the projects root.
func (s *Server) validCloneTarget(w http.ResponseWriter, path string) bool {
	if filepath.Clean(path) == filepath.Clean(s.cfg.Root) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "choose a folder for the cloned project", "code": "clone_target_root"})
		return false
	}
	dir, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return true
	}
	if err == nil {
		_, err = dir.Readdirnames(1)
		dir.Close()
		if errors.Is(err, io.EOF) {
			return true
		}
	}
	if err != nil {
		s.logger.Warn("inspecting clone target failed", "path", path, "err", err)
	}
	writeJSON(w, http.StatusConflict, map[string]string{"error": "the project folder must be new or empty to clone into", "code": "clone_target_not_empty"})
	return false
}
