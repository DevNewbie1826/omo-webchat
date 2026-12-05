package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"

	"github.com/DevNewbie1826/omo-webchat/internal/auth"
	"github.com/DevNewbie1826/omo-webchat/internal/credentials"
)

const maxProviderAPIKeyBodyBytes = 16 << 10

type providerAPIKeyRequest struct {
	Key    *string `json:"key"`
	Region string  `json:"region"`
}

type providerRouteError struct {
	Error          string `json:"error"`
	Code           string `json:"code"`
	APIKeyEndpoint string `json:"apiKeyEndpoint,omitempty"`
}

func (s *Server) providerRoutes() []route {
	return []route{
		{method: http.MethodGet, pattern: "/api/me/providers", policy: authenticatedPolicy, handler: s.handleListUserProviders},
		{method: http.MethodPost, pattern: "/api/me/providers/{provider}/login", policy: authenticatedPolicy, handler: s.handleStartProviderLogin},
		{method: http.MethodPost, pattern: "/api/me/provider-login/cancel", policy: authenticatedPolicy, handler: s.handleCancelProviderLogin},
		{method: http.MethodPost, pattern: "/api/me/providers/{provider}/api-key", policy: authenticatedPolicy, handler: s.handleProviderAPIKeyLogin},
		{method: http.MethodDelete, pattern: "/api/me/providers/{provider}", policy: authenticatedPolicy, handler: s.handleProviderLogout},
	}
}

func (s *Server) providerLoginEnabled(w http.ResponseWriter) bool {
	if s.cfg != nil && s.cfg.MultiUser {
		return true
	}
	writeError(w, http.StatusConflict, "requires_multi_user")
	return false
}

func (s *Server) providerManager(w http.ResponseWriter) *ProviderLoginManager {
	if s.providerLogins != nil {
		return s.providerLogins
	}
	writeError(w, http.StatusInternalServerError, "internal server error")
	return nil
}

func (s *Server) handleListUserProviders(w http.ResponseWriter, r *http.Request) {
	if !s.providerLoginEnabled(w) {
		return
	}
	manager := s.providerManager(w)
	if manager == nil {
		return
	}
	principal, _ := auth.PrincipalFrom(r.Context())
	providers, err := manager.List(r.Context(), principal)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal server error")
		return
	}
	var data map[string]json.RawMessage
	if err := json.Unmarshal(providers, &data); err != nil {
		writeError(w, http.StatusInternalServerError, "internal server error")
		return
	}
	var rows []map[string]json.RawMessage
	if err := json.Unmarshal(data["providers"], &rows); err != nil {
		writeError(w, http.StatusInternalServerError, "internal server error")
		return
	}
	for _, row := range rows {
		if row == nil {
			writeError(w, http.StatusInternalServerError, "internal server error")
			return
		}
		var providerID string
		if err := json.Unmarshal(row["id"], &providerID); err != nil {
			providerID = ""
		}
		var authStatus struct {
			Configured bool   `json:"configured"`
			Source     string `json:"source"`
		}
		if rawStatus := row["status"]; len(rawStatus) > 0 {
			if err := json.Unmarshal(rawStatus, &authStatus); err != nil {
				writeError(w, http.StatusInternalServerError, "internal server error")
				return
			}
		}
		sharedAvailable := false
		if s.sharedCredentials != nil {
			_, err := s.sharedCredentials.PublicView(principal.UserID, credentials.ProviderID(providerID))
			sharedAvailable = err == nil
		}
		row["sharedAvailable"] = json.RawMessage("false")
		row["usingSharedKey"] = json.RawMessage("false")
		if sharedAvailable {
			row["sharedAvailable"] = json.RawMessage("true")
			if authStatus.Configured && authStatus.Source == "environment" {
				row["usingSharedKey"] = json.RawMessage("true")
			}
		}
	}
	data["providers"], err = json.Marshal(rows)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal server error")
		return
	}
	response, err := json.Marshal(data)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal server error")
		return
	}
	writeJSON(w, http.StatusOK, json.RawMessage(response))
}

func (s *Server) handleStartProviderLogin(w http.ResponseWriter, r *http.Request) {
	if !s.providerLoginEnabled(w) {
		return
	}
	manager := s.providerManager(w)
	if manager == nil {
		return
	}
	principal, _ := auth.PrincipalFrom(r.Context())
	provider := r.PathValue("provider")
	loginURL, err := manager.LoginStart(r.Context(), principal, provider)
	switch {
	case errors.Is(err, ErrLoginUnsupportedRemote):
		writeJSON(w, http.StatusConflict, providerRouteError{
			Error: "provider login requires a local callback", Code: "login_unsupported_remote",
			APIKeyEndpoint: providerAPIKeyEndpoint(provider),
		})
	case errors.Is(err, ErrProviderLoginConflict):
		writeJSON(w, http.StatusConflict, providerRouteError{Error: "provider login already in progress", Code: "login_in_progress"})
	case err != nil:
		writeError(w, http.StatusInternalServerError, "internal server error")
	default:
		writeJSON(w, http.StatusOK, map[string]string{
			"url": loginURL, "apiKeyEndpoint": providerAPIKeyEndpoint(provider),
		})
	}
}

func (s *Server) handleCancelProviderLogin(w http.ResponseWriter, r *http.Request) {
	if !s.providerLoginEnabled(w) {
		return
	}
	manager := s.providerManager(w)
	if manager == nil {
		return
	}
	principal, _ := auth.PrincipalFrom(r.Context())
	if err := manager.Cancel(r.Context(), principal); err != nil && !errors.Is(err, ErrProviderPromptRefused) {
		writeError(w, http.StatusInternalServerError, "internal server error")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleProviderAPIKeyLogin(w http.ResponseWriter, r *http.Request) {
	if !s.providerLoginEnabled(w) {
		return
	}
	var request providerAPIKeyRequest
	r.Body = http.MaxBytesReader(w, r.Body, maxProviderAPIKeyBodyBytes)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil || request.Key == nil || *request.Key == "" {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); err != io.EOF {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	manager := s.providerManager(w)
	if manager == nil {
		return
	}
	principal, _ := auth.PrincipalFrom(r.Context())
	if err := manager.LoginAPIKey(r.Context(), principal, ProviderAPIKeyLogin{
		Provider: r.PathValue("provider"), Key: *request.Key, Region: request.Region,
	}); err != nil {
		writeError(w, http.StatusInternalServerError, "internal server error")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleProviderLogout(w http.ResponseWriter, r *http.Request) {
	if !s.providerLoginEnabled(w) {
		return
	}
	manager := s.providerManager(w)
	if manager == nil {
		return
	}
	principal, _ := auth.PrincipalFrom(r.Context())
	if err := manager.Logout(r.Context(), principal, ProviderLogoutRequest{Provider: r.PathValue("provider")}); err != nil {
		writeError(w, http.StatusInternalServerError, "internal server error")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func providerAPIKeyEndpoint(provider string) string {
	return "/api/me/providers/" + url.PathEscape(provider) + "/api-key"
}
