package api

import (
	"net/http"
	"strings"
)

func (s *Server) handleProjectSearch(w http.ResponseWriter, r *http.Request) {
	project := projectFrom(r.Context()).workspace
	target, err := openScopedFS(project.Path, r.URL.Query().Get("path"))
	if err != nil {
		s.writeScopedPathError(w, err)
		return
	}
	defer target.root.Close()
	query := strings.TrimSpace(strings.ToLower(r.URL.Query().Get("q")))
	var results []fileSearchResult
	if query == "" {
		results = recentFilesFS(target.root.FS(), target.relative)
	} else {
		results = searchFilesInFS(target.root.FS(), target.relative, query)
	}
	writeJSON(w, http.StatusOK, map[string]any{"path": target.displayPath(), "results": results})
}
