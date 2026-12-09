package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/DevNewbie1826/omo-webchat/internal/accounts"
	"github.com/DevNewbie1826/omo-webchat/internal/auth"
)

const maxSSHKeyBodyBytes = 64 << 10

type SSHKeyController interface {
	ListSSHKeys(context.Context, string) ([]accounts.SSHKey, error)
	GenerateSSHKey(context.Context, string, accounts.SSHKeyGenerate) (accounts.SSHKey, error)
	ImportSSHKey(context.Context, string, accounts.SSHKeyImport) (accounts.SSHKey, error)
	DeleteSSHKey(context.Context, string, string) error
}

type sshKeyGenerateRequest struct {
	Name    string `json:"name"`
	Comment string `json:"comment"`
}

type sshKeyImportRequest struct {
	Name       string `json:"name"`
	PrivateKey string `json:"privateKey"`
	Passphrase string `json:"passphrase"`
	Comment    string `json:"comment"`
}

func (s *Server) sshKeyRoutes() []route {
	return []route{
		{method: http.MethodGet, pattern: "/api/me/ssh-keys", policy: authenticatedPolicy, handler: s.handleListSSHKeys},
		{method: http.MethodPost, pattern: "/api/me/ssh-keys/generate", policy: authenticatedPolicy, handler: s.handleGenerateSSHKey},
		{method: http.MethodPost, pattern: "/api/me/ssh-keys/import", policy: authenticatedPolicy, handler: s.handleImportSSHKey},
		{method: http.MethodDelete, pattern: "/api/me/ssh-keys/{name}", policy: authenticatedPolicy, handler: s.handleDeleteSSHKey},
	}
}

func (s *Server) handleListSSHKeys(w http.ResponseWriter, r *http.Request) {
	userID, ok := s.sshKeyUser(w, r)
	if !ok {
		return
	}
	keys, err := s.sshKeys.ListSSHKeys(r.Context(), userID)
	if err != nil {
		writeSSHKeyError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string][]accounts.SSHKey{"keys": keys})
}

func (s *Server) handleGenerateSSHKey(w http.ResponseWriter, r *http.Request) {
	userID, ok := s.sshKeyUser(w, r)
	if !ok {
		return
	}
	var request sshKeyGenerateRequest
	if !decodeSSHKeyBody(w, r, &request) {
		return
	}
	key, err := s.sshKeys.GenerateSSHKey(r.Context(), userID, accounts.SSHKeyGenerate{Name: request.Name, Comment: request.Comment})
	if err != nil {
		writeSSHKeyError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, key)
}

func (s *Server) handleImportSSHKey(w http.ResponseWriter, r *http.Request) {
	userID, ok := s.sshKeyUser(w, r)
	if !ok {
		return
	}
	var request sshKeyImportRequest
	if !decodeSSHKeyBody(w, r, &request) {
		return
	}
	if request.PrivateKey == "" {
		writeSSHKeyCode(w, http.StatusBadRequest, "invalid_key")
		return
	}
	key, err := s.sshKeys.ImportSSHKey(r.Context(), userID, accounts.SSHKeyImport{
		Name: request.Name, PrivateKey: request.PrivateKey, Passphrase: request.Passphrase, Comment: request.Comment,
	})
	if err != nil {
		writeSSHKeyError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, key)
}

func (s *Server) handleDeleteSSHKey(w http.ResponseWriter, r *http.Request) {
	userID, ok := s.sshKeyUser(w, r)
	if !ok {
		return
	}
	if err := s.sshKeys.DeleteSSHKey(r.Context(), userID, r.PathValue("name")); err != nil {
		writeSSHKeyError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) sshKeyUser(w http.ResponseWriter, r *http.Request) (string, bool) {
	if s.cfg == nil || !s.cfg.MultiUser {
		writeError(w, http.StatusConflict, "requires_multi_user")
		return "", false
	}
	if s.sshKeys == nil {
		writeError(w, http.StatusServiceUnavailable, "ssh key management unavailable")
		return "", false
	}
	principal, ok := auth.PrincipalFrom(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return "", false
	}
	return principal.UserID, true
}

func decodeSSHKeyBody(w http.ResponseWriter, r *http.Request, target any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxSSHKeyBodyBytes)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var trailing json.RawMessage
	if decoder.Decode(target) != nil || decoder.Decode(&trailing) != io.EOF {
		writeSSHKeyCode(w, http.StatusBadRequest, "invalid_request")
		return false
	}
	return true
}

func writeSSHKeyError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, accounts.ErrSSHKeyInvalid):
		writeSSHKeyCode(w, http.StatusBadRequest, "invalid_key")
	case errors.Is(err, accounts.ErrSSHKeyPassphraseRequired):
		writeSSHKeyCode(w, http.StatusBadRequest, "passphrase_required")
	case errors.Is(err, accounts.ErrSSHKeyPassphraseWrong):
		writeSSHKeyCode(w, http.StatusBadRequest, "passphrase_incorrect")
	case errors.Is(err, accounts.ErrSSHKeyExists):
		writeSSHKeyCode(w, http.StatusConflict, "key_exists")
	case errors.Is(err, accounts.ErrSSHKeyMissing):
		writeSSHKeyCode(w, http.StatusNotFound, "key_not_found")
	case errors.Is(err, accounts.ErrProvisioning):
		writeSSHKeyCode(w, http.StatusConflict, "account_not_ready")
	default:
		writeError(w, http.StatusInternalServerError, "ssh key operation failed")
	}
}

func writeSSHKeyCode(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]string{"error": code, "code": code})
}
