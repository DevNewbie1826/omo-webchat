package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"

	"github.com/DevNewbie1826/omo-webchat/internal/accounts"
	"github.com/DevNewbie1826/omo-webchat/internal/auth"
)

const maxResourceUploadBytes = 10 << 20

type ResourceController interface {
	ListResources(context.Context, string, accounts.ResourceRequest) ([]accounts.ResourceInfo, error)
	InstallResource(context.Context, string, accounts.ResourceRequest) error
	RemoveResource(context.Context, string, accounts.ResourceRequest) error
	SetResourceEnabled(context.Context, string, accounts.ResourceRequest) error
	ComposeSettings(context.Context, string) error
	RecomposeAll(context.Context) ([]string, error)
}

type ResourceRestarter interface {
	RequestRestart(context.Context, string) (pending bool, running bool, err error)
}

func (s *Server) resourceRoutes() []route {
	if s.identities == nil {
		return nil
	}
	return []route{
		{method: http.MethodGet, pattern: "/api/resources/{scope}/{kind}", policy: authenticatedPolicy, handler: s.handleListResources},
		{method: http.MethodPost, pattern: "/api/resources/{scope}/{kind}", policy: authenticatedPolicy, handler: s.handleInstallResource},
		{method: http.MethodDelete, pattern: "/api/resources/{scope}/{kind}/{name}", policy: authenticatedPolicy, handler: s.handleRemoveResource},
		{method: http.MethodPatch, pattern: "/api/resources/{scope}/{kind}/{name}", policy: authenticatedPolicy, handler: s.handleToggleResource},
	}
}

func (s *Server) handleListResources(w http.ResponseWriter, r *http.Request) {
	request, userID, ok := s.authorizedResourceRequest(w, r)
	if !ok {
		return
	}
	resources, err := s.resources.ListResources(r.Context(), userID, request)
	if err != nil {
		s.writeResourceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resources)
}

func (s *Server) handleInstallResource(w http.ResponseWriter, r *http.Request) {
	request, userID, ok := s.authorizedResourceRequest(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxResourceUploadBytes+(1<<20))
	if err := r.ParseMultipartForm(maxResourceUploadBytes + (1 << 20)); err != nil {
		writeError(w, http.StatusBadRequest, "invalid resource upload")
		return
	}
	request.Name = r.FormValue("name")
	request.Source = r.FormValue("source")
	request.URL = r.FormValue("url")
	request.Package = r.FormValue("package")
	if request.Source == "npm" && request.Scope != accounts.ScopeUser {
		writeError(w, http.StatusBadRequest, "npm packages are personal-scope only")
		return
	}
	if request.Source == "zip" {
		archive, err := readResourceUpload(r.MultipartForm)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid resource archive")
			return
		}
		request.Archive = archive
	}
	if err := s.resources.InstallResource(r.Context(), userID, request); err != nil {
		s.writeResourceError(w, err)
		return
	}
	s.respondAfterRecompose(w, r, userID, request.Scope)
}

func (s *Server) handleRemoveResource(w http.ResponseWriter, r *http.Request) {
	request, userID, ok := s.authorizedResourceRequest(w, r)
	if !ok {
		return
	}
	request.Name = r.PathValue("name")
	if err := s.resources.RemoveResource(r.Context(), userID, request); err != nil {
		s.writeResourceError(w, err)
		return
	}
	s.respondAfterRecompose(w, r, userID, request.Scope)
}

func (s *Server) handleToggleResource(w http.ResponseWriter, r *http.Request) {
	request, userID, ok := s.authorizedResourceRequest(w, r)
	if !ok {
		return
	}
	request.Name = r.PathValue("name")
	var body struct {
		Enabled *bool `json:"enabled"`
	}
	if err := decodeJSON(r, &body); err != nil || body.Enabled == nil {
		writeError(w, http.StatusBadRequest, "enabled is required")
		return
	}
	request.Enabled = body.Enabled
	if err := s.resources.SetResourceEnabled(r.Context(), userID, request); err != nil {
		s.writeResourceError(w, err)
		return
	}
	s.respondAfterRecompose(w, r, userID, request.Scope)
}

func (s *Server) respondAfterRecompose(
	w http.ResponseWriter,
	r *http.Request,
	userID string,
	scope accounts.ResourceScope,
) {
	if scope == accounts.ScopeGlobal {
		if err := s.recomposeAllUserSettings(r.Context()); err != nil {
			s.writeResourceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"engine": "recomposed"})
		return
	}
	if err := s.resources.ComposeSettings(r.Context(), userID); err != nil {
		s.writeResourceError(w, err)
		return
	}
	status := "next_start"
	if s.resourceRestarter != nil {
		pending, running, err := s.resourceRestarter.RequestRestart(r.Context(), userID)
		if err != nil {
			s.writeResourceError(w, err)
			return
		}
		switch {
		case pending:
			status = "restart_pending"
		case running:
			status = "restarted"
		}
	}
	writeJSON(w, http.StatusOK, map[string]string{"engine": status})
}

func readResourceUpload(form *multipart.Form) (data []byte, resultErr error) {
	if form == nil {
		return nil, errors.New("missing multipart form")
	}
	files := form.File["file"]
	if len(files) != 1 || files[0].Size > maxResourceUploadBytes {
		return nil, errors.New("file must be one zip under 10 MiB")
	}
	file, err := files[0].Open()
	if err != nil {
		return nil, err
	}
	defer func() { resultErr = errors.Join(resultErr, file.Close()) }()
	data, err = io.ReadAll(io.LimitReader(file, maxResourceUploadBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxResourceUploadBytes {
		return nil, fmt.Errorf("archive exceeds %d bytes", maxResourceUploadBytes)
	}
	return data, nil
}

func (s *Server) writeResourceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, accounts.ErrResourceInvalid):
		writeError(w, http.StatusBadRequest, "invalid resource")
	case errors.Is(err, accounts.ErrResourceMissing):
		writeError(w, http.StatusNotFound, "resource not found")
	case errors.Is(err, accounts.ErrResourceExists):
		writeError(w, http.StatusConflict, "resource already exists")
	default:
		s.logger.Error("resource operation failed", "err", err)
		writeError(w, http.StatusInternalServerError, "resource operation failed")
	}
}

func (s *Server) authorizedResourceRequest(w http.ResponseWriter, r *http.Request) (accounts.ResourceRequest, string, bool) {
	if s.cfg == nil || !s.cfg.MultiUser {
		writeError(w, http.StatusConflict, "requires_multi_user")
		return accounts.ResourceRequest{}, "", false
	}
	if s.resources == nil {
		writeError(w, http.StatusServiceUnavailable, "resource management unavailable")
		return accounts.ResourceRequest{}, "", false
	}
	principal, ok := auth.PrincipalFrom(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return accounts.ResourceRequest{}, "", false
	}
	request, err := parseResourceRequestScope(r.PathValue("scope"), r.PathValue("kind"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid resource scope")
		return accounts.ResourceRequest{}, "", false
	}
	if !s.authorizeResourceScope(principal, request, r.Method == http.MethodGet) {
		writeError(w, http.StatusForbidden, "insufficient role")
		return accounts.ResourceRequest{}, "", false
	}
	return request, principal.UserID, true
}

func parseResourceRequestScope(scope, kind string) (accounts.ResourceRequest, error) {
	request := accounts.ResourceRequest{Kind: kind}
	switch {
	case scope == "user":
		request.Scope = accounts.ScopeUser
	case scope == "global":
		request.Scope = accounts.ScopeGlobal
	case strings.HasPrefix(scope, "team:") && strings.TrimPrefix(scope, "team:") != "":
		request.Scope = accounts.ScopeTeam
		request.ScopeID = strings.TrimPrefix(scope, "team:")
	default:
		return accounts.ResourceRequest{}, accounts.ErrResourceInvalid
	}
	if kind != "skills" && kind != "extensions" {
		return accounts.ResourceRequest{}, accounts.ErrResourceInvalid
	}
	return request, nil
}
