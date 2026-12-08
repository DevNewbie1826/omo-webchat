package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/DevNewbie1826/omo-webchat/internal/credentials"
)

type sharedCredentialRequest struct {
	APIKey   string          `json:"apiKey"`
	BaseURL  string          `json:"baseUrl"`
	Audience json.RawMessage `json:"audience"`
}

func (s *Server) handleGetSharedCredential(w http.ResponseWriter, r *http.Request) {
	provider := credentials.ProviderID(r.PathValue("provider"))
	view, err := s.sharedCredentials.AdminView(provider)
	if errors.Is(err, credentials.ErrInvalid) {
		writeError(w, http.StatusBadRequest, "invalid provider")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal server error")
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) handlePutSharedCredential(w http.ResponseWriter, r *http.Request) {
	var request sharedCredentialRequest
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil || decoder.Decode(new(any)) != io.EOF {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	var audience credentials.Audience
	switch {
	case len(request.Audience) == 0:
		writeError(w, http.StatusBadRequest, "invalid audience")
		return
	case request.Audience[0] == '"':
		var selection string
		if err := json.Unmarshal(request.Audience, &selection); err != nil || selection != "all" {
			writeError(w, http.StatusBadRequest, "invalid audience")
			return
		}
		audience.All = true
	case request.Audience[0] == '{':
		var selection struct {
			Teams []string `json:"teams"`
		}
		decoder := json.NewDecoder(bytes.NewReader(request.Audience))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&selection); err != nil ||
			decoder.Decode(new(any)) != io.EOF || len(selection.Teams) == 0 {
			writeError(w, http.StatusBadRequest, "invalid audience")
			return
		}
		seen := make(map[string]struct{}, len(selection.Teams))
		for _, teamID := range selection.Teams {
			if strings.TrimSpace(teamID) != teamID {
				writeError(w, http.StatusBadRequest, "invalid audience")
				return
			}
			if _, duplicate := seen[teamID]; duplicate {
				writeError(w, http.StatusBadRequest, "invalid audience")
				return
			}
			if _, exists := s.identities.Team(teamID); !exists {
				writeError(w, http.StatusBadRequest, "invalid audience")
				return
			}
			seen[teamID] = struct{}{}
		}
		audience.TeamIDs = selection.Teams
	default:
		writeError(w, http.StatusBadRequest, "invalid audience")
		return
	}
	credential, err := credentials.NewCredential(
		credentials.ProviderID(r.PathValue("provider")), request.APIKey, request.BaseURL, audience,
	)
	if errors.Is(err, credentials.ErrInvalid) {
		writeError(w, http.StatusBadRequest, "invalid credential")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal server error")
		return
	}
	if err := s.sharedCredentials.Set(r.Context(), credential); errors.Is(err, credentials.ErrInvalid) {
		writeError(w, http.StatusBadRequest, "invalid credential")
		return
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, "internal server error")
		return
	}
	if err := s.recomposeAllUserSettings(r.Context()); err != nil {
		writeError(w, http.StatusInternalServerError, "internal server error")
		return
	}
	view, err := s.sharedCredentials.AdminView(credential.Provider)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal server error")
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) handleDeleteSharedCredential(w http.ResponseWriter, r *http.Request) {
	provider := credentials.ProviderID(r.PathValue("provider"))
	err := s.sharedCredentials.Delete(r.Context(), provider)
	if errors.Is(err, credentials.ErrInvalid) {
		writeError(w, http.StatusBadRequest, "invalid provider")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal server error")
		return
	}
	if err := s.recomposeAllUserSettings(r.Context()); err != nil {
		writeError(w, http.StatusInternalServerError, "internal server error")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
