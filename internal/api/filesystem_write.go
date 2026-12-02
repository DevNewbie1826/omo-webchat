package api

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
)

const (
	maxUploadBytes = 100 << 20 // 100 MiB
	// The write limit must cover any file the editor can read.
	maxWriteBytes = maxReadBytes
)

func (s *Server) handleWriteFile(w http.ResponseWriter, r *http.Request) {
	target, err := s.resolvePath(r.URL.Query().Get("path"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	// The client sends content as JSON; escaping can inflate a max-size
	// payload to 6x (control chars become \u00XX). The body cap must absorb
	// that or valid editor-readable files fail to save; the post-decode
	// length check below is the real limit.
	r.Body = http.MaxBytesReader(w, r.Body, 6*maxWriteBytes+4096)
	var req struct {
		Content string `json:"content"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			writeError(w, http.StatusRequestEntityTooLarge, "content too large to save")
			return
		}
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if len(req.Content) > maxWriteBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "content too large to save")
		return
	}
	if err := writeFileAtomic(target, []byte(req.Content)); err != nil {
		s.writeFsError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func writeFileAtomic(path string, data []byte) error {
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer root.Close()
	mode := os.FileMode(0o644)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	return writeFileAtomicAt(atomicFileDestination{
		root: root, path: filepath.Base(path), mode: mode,
	}, data)
}

type atomicFileDestination struct {
	root *os.Root
	path string
	mode os.FileMode
}

func writeFileAtomicAt(destination atomicFileDestination, data []byte) error {
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return err
	}
	tempName := ".th-edit-" + hex.EncodeToString(nonce[:])
	tmp, err := destination.root.OpenFile(tempName, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		if tempName != "" {
			_ = destination.root.Remove(tempName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(destination.mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := destination.root.Rename(tempName, destination.path); err != nil {
		return err
	}
	tempName = ""
	if d, err := destination.root.Open("."); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}

func (s *Server) handleUpload(w http.ResponseWriter, r *http.Request) {
	ws := projectFrom(r.Context()).workspace
	target, err := openScopedFS(ws.Path, "")
	if err != nil {
		s.writeScopedPathError(w, err)
		return
	}
	defer target.root.Close()
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes)
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		writeError(w, http.StatusBadRequest, "invalid multipart form")
		return
	}
	files := r.MultipartForm.File["files"]
	if len(files) == 0 {
		writeError(w, http.StatusBadRequest, `no "files" field in multipart form`)
		return
	}
	uploaded := make([]string, 0, len(files))
	for _, fh := range files {
		if err := saveUploadScoped(target.root, fh); err != nil {
			s.logger.Error("saving upload", "file", fh.Filename, "err", err)
			writeError(w, http.StatusInternalServerError, "failed to save "+fh.Filename)
			return
		}
		uploaded = append(uploaded, filepath.Base(fh.Filename))
	}
	writeJSON(w, http.StatusOK, map[string]any{"uploaded": uploaded})
}
