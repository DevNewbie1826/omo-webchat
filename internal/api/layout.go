package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/DevNewbie1826/omo-webchat/internal/auth"
	"github.com/DevNewbie1826/omo-webchat/internal/cursorstore"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
)

const maxLayoutBytes = 1 << 20

// legacyLayoutUser is the synthetic password-mode principal whose document
// predates the identity store and still lives in state-v2.json.
const legacyLayoutUser = "local"

func (s *Server) handleGetLayout(w http.ResponseWriter, r *http.Request) {
	principal, _ := auth.PrincipalFrom(r.Context())
	writeLayout(w, s.layoutFor(principal.UserID))
}

// writeLayout answers with the stored document verbatim. Routing it through
// encoding/json would rewrite HTML-escaped characters and line separators
// inside opaque strings, so the response is assembled from the bytes itself.
func writeLayout(w http.ResponseWriter, layout json.RawMessage) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(`{"layout":`))
	if len(layout) > 0 {
		_, _ = w.Write(layout)
	} else {
		_, _ = w.Write([]byte("null"))
	}
	_, _ = w.Write([]byte("}\n"))
}

// layoutFor returns the caller's own document; the server never parses the
// pane tree, so stored bytes go back untouched.
func (s *Server) layoutFor(userID string) json.RawMessage {
	if s.identities != nil {
		if layout := s.identities.Layout(userID); len(layout) > 0 {
			return layout
		}
	}
	if userID == legacyLayoutUser {
		return s.cursors.GetLayout()
	}
	return nil
}

func (s *Server) handleSetLayout(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxLayoutBytes)
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, "layout too large")
		return
	}
	if len(raw) == 0 || !json.Valid(raw) {
		writeError(w, http.StatusBadRequest, "invalid layout")
		return
	}
	principal, _ := auth.PrincipalFrom(r.Context())
	if err = s.setLayout(principal.UserID, raw); err != nil {
		if errors.Is(err, identity.ErrInvalid) || errors.Is(err, cursorstore.ErrInvalidLayout) {
			writeError(w, http.StatusBadRequest, "invalid layout")
			return
		}
		s.logger.Error("storing layout", "err", err)
		writeError(w, http.StatusInternalServerError, "internal server error")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// setLayout writes the caller's document. A server built without an identity
// store is the password-only single-user stack, whose one layout is the legacy
// document.
func (s *Server) setLayout(userID string, raw []byte) error {
	if s.identities == nil {
		return s.cursors.SetLayout(raw)
	}
	return s.identities.SetLayout(userID, raw)
}
