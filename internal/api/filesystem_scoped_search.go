package api

import (
	"io/fs"
	"net/http"
	"path"
	"path/filepath"
	"sort"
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
		results = recentProjectFiles(target.root.FS(), target.relative)
	} else {
		results = searchProjectFiles(target.root.FS(), target.relative, query)
	}
	writeJSON(w, http.StatusOK, map[string]any{"path": target.displayPath(), "results": results})
}

func searchProjectFiles(root fs.FS, start, query string) []fileSearchResult {
	results := make([]fileSearchResult, 0, searchMaxResults)
	walked := 0
	_ = fs.WalkDir(root, start, func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if entry.IsDir() {
			if name != start && searchIgnoreDirs[entry.Name()] {
				return fs.SkipDir
			}
			return nil
		}
		walked++
		if walked > searchMaxWalked {
			return fs.SkipAll
		}
		if !strings.Contains(strings.ToLower(entry.Name()), query) {
			return nil
		}
		rel, err := filepath.Rel(start, name)
		if err != nil {
			return nil
		}
		results = append(results, fileSearchResult{Path: filepath.ToSlash(rel), Name: entry.Name()})
		if len(results) >= searchMaxResults {
			return fs.SkipAll
		}
		return nil
	})
	sort.Slice(results, func(i, j int) bool {
		if len(results[i].Path) != len(results[j].Path) {
			return len(results[i].Path) < len(results[j].Path)
		}
		return results[i].Path < results[j].Path
	})
	return results
}

func recentProjectFiles(root fs.FS, start string) []fileSearchResult {
	type recentEntry struct {
		path  string
		name  string
		mtime int64
	}
	found := make([]recentEntry, 0, searchMaxResults*2)
	walked := 0
	_ = fs.WalkDir(root, start, func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if entry.IsDir() {
			if name != start && searchIgnoreDirs[entry.Name()] {
				return fs.SkipDir
			}
			return nil
		}
		walked++
		if walked > searchMaxWalked {
			return fs.SkipAll
		}
		info, err := entry.Info()
		if err != nil {
			return nil
		}
		rel, err := filepath.Rel(start, name)
		if err != nil {
			return nil
		}
		found = append(found, recentEntry{path: path.Clean(rel), name: entry.Name(), mtime: info.ModTime().UnixNano()})
		if len(found) == searchMaxResults*2 {
			sort.Slice(found, func(i, j int) bool { return found[i].mtime > found[j].mtime })
			found = found[:searchMaxResults]
		}
		return nil
	})
	sort.Slice(found, func(i, j int) bool { return found[i].mtime > found[j].mtime })
	if len(found) > searchMaxResults {
		found = found[:searchMaxResults]
	}
	results := make([]fileSearchResult, 0, len(found))
	for _, entry := range found {
		results = append(results, fileSearchResult{Path: filepath.ToSlash(entry.path), Name: entry.name})
	}
	return results
}
