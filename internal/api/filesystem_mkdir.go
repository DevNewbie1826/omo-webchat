package api

import (
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// handleMakeDir creates one validated directory beneath the rooted filesystem.
func (s *Server) handleMakeDir(w http.ResponseWriter, r *http.Request) {
	if pickerRestricted(r.Context()) {
		s.handlePickerMakeDir(w, r)
		return
	}
	var req struct {
		Path string `json:"path"`
		Name string `json:"name"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	parent, err := openScopedFS(s.cfg.Root, req.Path)
	if err != nil {
		s.writeScopedPathError(w, err)
		return
	}
	defer parent.root.Close()
	leaf, err := newLeafName(req.Name)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	relative := filepath.Join(parent.relative, leaf)
	created := filepath.Join(parent.base, relative)
	mode := s.newDirectoryMode()
	if err := parent.root.Mkdir(relative, mode); err != nil {
		switch {
		case errors.Is(err, os.ErrExist):
			writeError(w, http.StatusConflict, "directory already exists")
		case errors.Is(err, fs.ErrNotExist):
			writeError(w, http.StatusNotFound, "parent directory not found")
		default:
			s.writeFsError(w, err)
		}
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"path": created})
}

// newLeafName validates a single new path segment: non-empty, not . or ..,
// and free of separators, so the created directory cannot escape the
// resolved parent.
func newLeafName(name string) (string, error) {
	leaf := strings.TrimSpace(name)
	if leaf == "" || leaf == "." || leaf == ".." {
		return "", errors.New("invalid folder name")
	}
	if strings.ContainsAny(leaf, string(os.PathSeparator)+`/\`+"\x00") {
		return "", errors.New("invalid folder name")
	}
	return leaf, nil
}
