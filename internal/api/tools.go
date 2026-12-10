package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"path"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/accounts"
	"github.com/DevNewbie1826/omo-webchat/internal/auth"
)

const (
	maxToolFormFieldBytes = 4 << 10
	// Covers multipart framing around a MaxToolBytes file.
	maxToolUploadBytes = accounts.MaxToolBytes + 1<<20
	toolFetchTimeout   = 5 * time.Minute
	maxToolRedirects   = 5
)

type ToolController interface {
	ListTools(context.Context, string) ([]accounts.Tool, error)
	InstallTool(context.Context, string, string, io.Reader) (accounts.Tool, error)
	RemoveTool(context.Context, string, string) error
}

type toolFetchRequest struct {
	URL  string `json:"url"`
	Name string `json:"name"`
}

func (s *Server) toolRoutes() []route {
	return []route{
		{method: http.MethodGet, pattern: "/api/me/tools", policy: authenticatedPolicy, handler: s.handleListTools},
		{method: http.MethodPost, pattern: "/api/me/tools", policy: authenticatedPolicy, handler: s.handleUploadTool},
		{method: http.MethodPost, pattern: "/api/me/tools/fetch", policy: authenticatedPolicy, handler: s.handleFetchTool},
		{method: http.MethodDelete, pattern: "/api/me/tools/{name}", policy: authenticatedPolicy, handler: s.handleRemoveTool},
	}
}

func (s *Server) handleListTools(w http.ResponseWriter, r *http.Request) {
	userID, ok := s.toolUser(w, r)
	if !ok {
		return
	}
	tools, err := s.tools.ListTools(r.Context(), userID)
	if err != nil {
		writeToolError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string][]accounts.Tool{"tools": tools})
}

// handleUploadTool streams the file part straight to staging; send "name"
// before "file", or the file name is used.
func (s *Server) handleUploadTool(w http.ResponseWriter, r *http.Request) {
	userID, ok := s.toolUser(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxToolUploadBytes)
	reader, err := r.MultipartReader()
	if err != nil {
		writeToolCode(w, http.StatusBadRequest, "invalid_request")
		return
	}
	name := ""
	for {
		part, err := reader.NextPart()
		if err != nil {
			writeToolCode(w, http.StatusBadRequest, "invalid_request")
			return
		}
		switch part.FormName() {
		case "name":
			if name, err = readToolField(part); err != nil {
				writeToolCode(w, http.StatusBadRequest, "invalid_request")
				return
			}
		case "file":
			if name == "" {
				name = part.FileName()
			}
			s.installTool(w, r.Context(), toolInstall{userID: userID, name: name, content: part, sourceStatus: http.StatusBadRequest, sourceFailure: "upload_failed"})
			return
		}
	}
}

func (s *Server) handleFetchTool(w http.ResponseWriter, r *http.Request) {
	userID, ok := s.toolUser(w, r)
	if !ok {
		return
	}
	var request toolFetchRequest
	if !decodeSSHKeyBody(w, r, &request) {
		return
	}
	source, err := parseToolURL(request.URL)
	if err != nil {
		writeToolCode(w, http.StatusBadRequest, "invalid_url")
		return
	}
	name := request.Name
	if name == "" {
		name = path.Base(source.Path)
	}
	if !accounts.ValidToolName(name) {
		writeToolCode(w, http.StatusBadRequest, "invalid_name")
		return
	}
	fetch, err := http.NewRequestWithContext(r.Context(), http.MethodGet, source.String(), nil)
	if err != nil {
		writeToolCode(w, http.StatusBadRequest, "invalid_url")
		return
	}
	response, err := s.toolFetchClient().Do(fetch)
	if err != nil {
		s.logger.Warn("tool download failed", "host", source.Host, "err", err)
		writeToolCode(w, http.StatusBadGateway, "fetch_failed")
		return
	}
	defer response.Body.Close()
	switch {
	case response.StatusCode != http.StatusOK:
		writeToolCode(w, http.StatusBadGateway, "fetch_failed")
	case response.ContentLength > accounts.MaxToolBytes:
		writeToolCode(w, http.StatusRequestEntityTooLarge, "tool_too_large")
	default:
		s.installTool(w, r.Context(), toolInstall{userID: userID, name: name, content: response.Body, sourceStatus: http.StatusBadGateway, sourceFailure: "fetch_failed"})
	}
}

func (s *Server) handleRemoveTool(w http.ResponseWriter, r *http.Request) {
	userID, ok := s.toolUser(w, r)
	if !ok {
		return
	}
	if err := s.tools.RemoveTool(r.Context(), userID, r.PathValue("name")); err != nil {
		writeToolError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type toolInstall struct {
	userID, name string
	content      io.Reader
	// Answers a content read failure: upstream for a fetch, client for an upload.
	sourceStatus  int
	sourceFailure string
}

func (s *Server) installTool(w http.ResponseWriter, ctx context.Context, install toolInstall) {
	if !accounts.ValidToolName(install.name) {
		writeToolCode(w, http.StatusBadRequest, "invalid_name")
		return
	}
	tool, err := s.tools.InstallTool(ctx, install.userID, install.name, install.content)
	var tooLarge *http.MaxBytesError
	switch {
	case err == nil:
		writeJSON(w, http.StatusCreated, tool)
	case !errors.As(err, &tooLarge) && errors.Is(err, accounts.ErrToolSource):
		writeToolCode(w, install.sourceStatus, install.sourceFailure)
	default:
		writeToolError(w, err)
	}
}

func (s *Server) toolUser(w http.ResponseWriter, r *http.Request) (string, bool) {
	if s.cfg == nil || !s.cfg.MultiUser {
		writeError(w, http.StatusConflict, "requires_multi_user")
		return "", false
	}
	if s.tools == nil {
		writeError(w, http.StatusServiceUnavailable, "tool management unavailable")
		return "", false
	}
	principal, ok := auth.PrincipalFrom(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return "", false
	}
	return principal.UserID, true
}

func (s *Server) toolFetchClient() *http.Client {
	if s.toolHTTP != nil {
		return s.toolHTTP
	}
	return newToolFetchClient(http.DefaultTransport)
}

// newToolFetchClient follows only https redirects without credentials.
func newToolFetchClient(transport http.RoundTripper) *http.Client {
	return &http.Client{
		Transport: transport,
		Timeout:   toolFetchTimeout,
		CheckRedirect: func(next *http.Request, via []*http.Request) error {
			if len(via) >= maxToolRedirects {
				return errors.New("too many redirects")
			}
			if _, err := parseToolURL(next.URL.String()); err != nil {
				return fmt.Errorf("redirect refused: %w", err)
			}
			return nil
		},
	}
}

func parseToolURL(raw string) (*url.URL, error) {
	parsed, err := url.Parse(raw)
	switch {
	case err != nil:
		return nil, err
	case parsed.Scheme != "https" || parsed.Host == "" || parsed.Hostname() == "":
		return nil, errors.New("url must be https with a host")
	case parsed.User != nil:
		return nil, errors.New("url must not carry credentials")
	}
	return parsed, nil
}

func readToolField(part *multipart.Part) (string, error) {
	data, err := io.ReadAll(io.LimitReader(part, maxToolFormFieldBytes+1))
	if err != nil || len(data) > maxToolFormFieldBytes {
		return "", errors.New("invalid form field")
	}
	return string(data), nil
}

func writeToolError(w http.ResponseWriter, err error) {
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge), errors.Is(err, accounts.ErrToolTooLarge):
		writeToolCode(w, http.StatusRequestEntityTooLarge, "tool_too_large")
	case errors.Is(err, accounts.ErrToolInvalid):
		writeToolCode(w, http.StatusBadRequest, "invalid_tool")
	case errors.Is(err, accounts.ErrToolExists):
		writeToolCode(w, http.StatusConflict, "tool_exists")
	case errors.Is(err, accounts.ErrToolMissing):
		writeToolCode(w, http.StatusNotFound, "tool_not_found")
	case errors.Is(err, accounts.ErrProvisioning):
		writeToolCode(w, http.StatusConflict, "account_not_ready")
	default:
		writeError(w, http.StatusInternalServerError, "tool operation failed")
	}
}

func writeToolCode(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]string{"error": code, "code": code})
}
