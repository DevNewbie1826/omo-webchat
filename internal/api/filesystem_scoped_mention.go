package api

import (
	"io/fs"
	"net/http"
	"path/filepath"
	"strings"
)

func (s *Server) handleProjectListMention(w http.ResponseWriter, r *http.Request) {
	project := projectFrom(r.Context()).workspace
	cwd, err := resolvePathWithin(project.Path, r.URL.Query().Get("cwd"))
	if err != nil {
		s.writeScopedPathError(w, err)
		return
	}
	query := r.URL.Query().Get("path")
	if !strings.HasPrefix(query, "/") {
		query = strings.TrimRight(query, "/")
	}
	if query == "" {
		query = "."
	}
	var targetPath string
	if strings.HasPrefix(query, "/") {
		targetPath = strings.TrimLeft(query, "/")
	} else {
		targetPath = filepath.Join(cwd, query)
	}
	target, err := openScopedFS(project.Path, targetPath)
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
	cwdPath := filepath.Join(target.base, cwd)
	targetAbs := target.displayPath()
	out, capped := listMentionDir(target.base, cwdPath, targetAbs, entries)
	writeJSON(w, http.StatusOK, map[string]any{
		"path": filepath.ToSlash(mustRel(cwdPath, targetAbs)), "entries": out, "capped": capped,
	})
}
