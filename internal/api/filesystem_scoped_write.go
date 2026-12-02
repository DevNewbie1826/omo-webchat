package api

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
)

func (s *Server) handleProjectWriteFile(w http.ResponseWriter, r *http.Request) {
	project := projectFrom(r.Context()).workspace
	target, err := openScopedFS(project.Path, r.URL.Query().Get("path"))
	if err != nil {
		s.writeScopedPathError(w, err)
		return
	}
	defer target.root.Close()
	r.Body = http.MaxBytesReader(w, r.Body, 6*maxWriteBytes+4096)
	var request struct {
		Content string `json:"content"`
	}
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			writeError(w, http.StatusRequestEntityTooLarge, "content too large to save")
			return
		}
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if len(request.Content) > maxWriteBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "content too large to save")
		return
	}
	if err := writeFileAtomicScoped(target.root, target.relative, []byte(request.Content)); err != nil {
		s.writeFsError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func writeFileAtomicScoped(root *os.Root, path string, data []byte) error {
	parent, err := root.OpenRoot(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer parent.Close()
	leaf := filepath.Base(path)
	mode := os.FileMode(0o644)
	if info, err := parent.Stat(leaf); err == nil {
		mode = info.Mode().Perm()
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return err
	}
	tempName := ".th-edit-" + hex.EncodeToString(nonce[:])
	temp, err := parent.OpenFile(tempName, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		if tempName != "" {
			_ = parent.Remove(tempName)
		}
	}()
	if _, err := temp.Write(data); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Sync(); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Chmod(mode); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	if err := parent.Rename(tempName, leaf); err != nil {
		return err
	}
	tempName = ""
	if dir, err := parent.Open("."); err == nil {
		_ = dir.Sync()
		_ = dir.Close()
	}
	return nil
}

func (s *Server) handleProjectMakeDir(w http.ResponseWriter, r *http.Request) {
	project := projectFrom(r.Context()).workspace
	var request struct {
		Path string `json:"path"`
		Name string `json:"name"`
	}
	if err := decodeJSON(r, &request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	parent, err := openScopedFS(project.Path, request.Path)
	if err != nil {
		s.writeScopedPathError(w, err)
		return
	}
	defer parent.root.Close()
	leaf, err := newLeafName(request.Name)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	relative := filepath.Join(parent.relative, leaf)
	if err := parent.root.Mkdir(relative, 0o755); err != nil {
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
	writeJSON(w, http.StatusCreated, map[string]string{"path": filepath.Join(parent.base, relative)})
}

func saveUploadScoped(root *os.Root, header *multipart.FileHeader) error {
	source, err := header.Open()
	if err != nil {
		return err
	}
	defer source.Close()
	name := filepath.Base(filepath.Clean(header.Filename))
	if name == "" || name == "." || name == ".." {
		return errors.New("invalid filename")
	}
	target, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	defer target.Close()
	_, err = io.Copy(target, source)
	return err
}
