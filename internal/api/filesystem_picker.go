package api

import (
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
)

func (s *Server) handlePickerBrowse(w http.ResponseWriter, r *http.Request) {
	target, err := openScopedFS(s.cfg.Root, r.URL.Query().Get("path"))
	if err != nil {
		s.writeScopedPathError(w, err)
		return
	}
	defer target.root.Close()
	principal := principalFromRequest(r)
	if !s.pickerCanBrowse(principal, target.displayPath()) {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	entries, err := fs.ReadDir(target.root.FS(), target.relative)
	if err != nil {
		s.writeFsError(w, err)
		return
	}
	dirs := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() && s.pickerCanBrowse(principal, filepath.Join(target.displayPath(), entry.Name())) {
			dirs = append(dirs, entry.Name())
		}
	}
	sort.Strings(dirs)
	var parent any
	if target.relative != "." {
		parent = filepath.Dir(target.displayPath())
	}
	writeJSON(w, http.StatusOK, map[string]any{"path": target.displayPath(), "parent": parent, "dirs": dirs})
}

func (s *Server) handlePickerMakeDir(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Path string `json:"path"`
		Name string `json:"name"`
	}
	if err := decodeJSON(r, &request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	parent, err := openScopedFS(s.cfg.Root, request.Path)
	if err != nil {
		s.writeScopedPathError(w, err)
		return
	}
	defer parent.root.Close()
	targetRoot, allowed := s.pickerMkdirTarget(parent.root, parent.relative)
	if !allowed {
		writeForbidden(w)
		return
	}
	defer targetRoot.Close()
	leaf, err := newLeafName(request.Name)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := targetRoot.Mkdir(leaf, 0o755); err != nil {
		switch {
		case errors.Is(err, os.ErrExist):
			writeError(w, http.StatusConflict, "directory already exists")
		case errors.Is(err, os.ErrNotExist):
			writeError(w, http.StatusNotFound, "parent directory not found")
		default:
			s.writeFsError(w, err)
		}
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"path": filepath.Join(parent.displayPath(), leaf)})
}
