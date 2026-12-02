package api

import (
	"errors"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"path/filepath"
	"sort"
	"syscall"
)

func (s *Server) handleProjectBrowse(w http.ResponseWriter, r *http.Request) {
	project := projectFrom(r.Context()).workspace
	target, err := openScopedFS(project.Path, r.URL.Query().Get("path"))
	if err != nil {
		s.writeScopedPathError(w, err)
		return
	}
	defer target.root.Close()
	entries, err := fs.ReadDir(target.root.FS(), target.relative)
	if err != nil {
		s.writeFsError(w, err)
		return
	}
	dirs := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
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

func (s *Server) handleProjectList(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Has("cwd") {
		s.handleProjectListMention(w, r)
		return
	}
	project := projectFrom(r.Context()).workspace
	target, err := openScopedFS(project.Path, r.URL.Query().Get("path"))
	if err != nil {
		s.writeScopedPathError(w, err)
		return
	}
	defer target.root.Close()
	entries, err := fs.ReadDir(target.root.FS(), target.relative)
	if err != nil {
		s.writeFsError(w, err)
		return
	}
	list := make([]dirEntry, 0, len(entries))
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			continue
		}
		list = append(list, dirEntry{Name: entry.Name(), IsDir: entry.IsDir(), Size: info.Size(), ModTime: info.ModTime()})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].IsDir != list[j].IsDir {
			return list[i].IsDir
		}
		return list[i].Name < list[j].Name
	})
	var parent any
	if target.relative != "." {
		parent = filepath.Dir(target.displayPath())
	}
	writeJSON(w, http.StatusOK, map[string]any{"path": target.displayPath(), "parent": parent, "entries": list})
}

func (s *Server) handleProjectDownload(w http.ResponseWriter, r *http.Request) {
	project := projectFrom(r.Context()).workspace
	target, err := openScopedFS(project.Path, r.URL.Query().Get("path"))
	if err != nil {
		s.writeScopedPathError(w, err)
		return
	}
	defer target.root.Close()
	info, err := target.root.Stat(target.relative)
	if err != nil {
		s.writeFsError(w, err)
		return
	}
	if info.IsDir() {
		writeError(w, http.StatusBadRequest, "path is a directory")
		return
	}
	file, err := target.root.Open(target.relative)
	if err != nil {
		s.writeFsError(w, err)
		return
	}
	defer file.Close()
	name := filepath.Base(target.displayPath())
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	w.Header().Set("Content-Type", "application/octet-stream")
	http.ServeContent(w, r, name, info.ModTime(), file)
}

func (s *Server) handleProjectReadFile(w http.ResponseWriter, r *http.Request) {
	project := projectFrom(r.Context()).workspace
	target, err := openScopedFS(project.Path, r.URL.Query().Get("path"))
	if err != nil {
		s.writeScopedPathError(w, err)
		return
	}
	defer target.root.Close()

	info, err := target.root.Stat(target.relative)
	if err != nil {
		s.writeFsError(w, err)
		return
	}
	if info.IsDir() {
		writeError(w, http.StatusBadRequest, "path is a directory")
		return
	}
	file, err := target.root.Open(target.relative)
	if err != nil {
		s.writeFsError(w, err)
		return
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxReadBytes+1))
	if err != nil {
		s.writeFsError(w, err)
		return
	}
	if len(data) > maxReadBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "file too large to edit")
		return
	}
	if isBinary(data) {
		writeError(w, http.StatusUnsupportedMediaType, "binary file cannot be edited")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"content": string(data), "size": len(data)})
}

func (s *Server) writeScopedPathError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errOutsideRoot):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, syscall.EINVAL), errors.Is(err, syscall.ENAMETOOLONG):
		// The OS rejects the raw input before any project path is touched; a
		// client error must not surface as a 500 or echo the host path.
		writeError(w, http.StatusBadRequest, "invalid path")
	default:
		s.writeFsError(w, err)
	}
}
