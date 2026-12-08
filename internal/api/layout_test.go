package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/auth"
	"github.com/DevNewbie1826/omo-webchat/internal/config"
	"github.com/DevNewbie1826/omo-webchat/internal/cursorstore"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
)

const (
	layoutAlice = `{"kind":"split","id":"alice-root","ratio":0.5}`
	layoutBob   = `{"kind":"split","id":"bob-root","ratio":0.25}`
	// Duplicate keys and an invalid UTF-8 byte must survive untouched: the
	// server never parses the pane tree.
	layoutDuplicateKeys = `{"kind":"leaf","kind":"split","id":"dup"}`
	layoutInvalidUTF8   = "{\"panes\":[{\"id\":\"pane-\xff\"}]}"
	layoutHTMLEscaped   = `{"title":"<a&b>","sep":"` + "\u2028" + `"}`
)

// layoutStack is one running server over a state directory. Reopening the
// directory is exactly what a process restart does to layout storage, so the
// tests use it to prove persistence instead of trusting the in-memory copy.
type layoutStack struct {
	dir        string
	cursors    *cursorstore.Store
	identities *identity.Store
	sessions   *auth.SessionStore
	server     *Server
	tokens     map[string]string
}

func openLayoutStack(t *testing.T, dir string) *layoutStack {
	t.Helper()
	cursors, err := cursorstore.Open(filepath.Join(dir, "state-v2.json"))
	if err != nil {
		t.Fatalf("open cursor store: %v", err)
	}
	identities, err := openIdentityStore(filepath.Join(dir, "identity-v1.json"), cursors)
	if err != nil {
		t.Fatalf("open identity store: %v", err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	sessions := auth.NewSessionStore(t.Context(), "layout-password", logger)
	authorizer := identity.NewAuthorizer(identities, func(projectID string) bool {
		_, err := cursors.GetWorkspace(projectID)
		return err == nil
	})
	server := New(t.Context(), &config.Config{Root: dir}, cursors, sessions, nil, http.NotFoundHandler(), logger,
		WithIdentity(identities, authorizer))
	return &layoutStack{dir: dir, cursors: cursors, identities: identities, sessions: sessions, server: server, tokens: map[string]string{}}
}

func (s *layoutStack) token(t *testing.T, userID string) string {
	t.Helper()
	if token, ok := s.tokens[userID]; ok {
		return token
	}
	token, err := s.sessions.Create(t.Context(), userID)
	if err != nil {
		t.Fatalf("mint %s session: %v", userID, err)
	}
	s.tokens[userID] = token
	return token
}

func (s *layoutStack) call(t *testing.T, userID, method string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	request := httptest.NewRequest(method, "/api/layout", reader)
	request.AddCookie(&http.Cookie{Name: auth.CookieName, Value: s.token(t, userID)})
	recorder := httptest.NewRecorder()
	s.server.Handler().ServeHTTP(recorder, request)
	return recorder
}

func layoutOf(t *testing.T, recorder *httptest.ResponseRecorder) json.RawMessage {
	t.Helper()
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET /api/layout status = %d: %s", recorder.Code, recorder.Body.String())
	}
	var envelope struct {
		Layout json.RawMessage `json:"layout"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode layout response %q: %v", recorder.Body.String(), err)
	}
	return envelope.Layout
}

func putLayout(t *testing.T, s *layoutStack, userID string, layout []byte) {
	t.Helper()
	recorder := s.call(t, userID, http.MethodPut, layout)
	if recorder.Code != http.StatusNoContent {
		t.Fatalf("PUT /api/layout as %s status = %d: %s", userID, recorder.Code, recorder.Body.String())
	}
}

func assertLayout(t *testing.T, label string, got json.RawMessage, want []byte) {
	t.Helper()
	if !bytes.Equal(got, want) {
		t.Fatalf("%s layout = %q, want exact bytes %q", label, got, want)
	}
}

func compactBytes(t *testing.T, raw []byte) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := json.Compact(&out, raw); err != nil {
		t.Fatalf("compact %q: %v", raw, err)
	}
	return out.Bytes()
}

func seedLayoutUsers(t *testing.T, stack *layoutStack, userIDs ...string) {
	t.Helper()
	for _, userID := range userIDs {
		if err := stack.identities.PutUser(identity.User{ID: userID}); err != nil {
			t.Fatalf("seed user %s: %v", userID, err)
		}
	}
}

func TestPerUserLayout(t *testing.T) {
	t.Run("two_users_keep_independent_layouts_across_a_restart", func(t *testing.T) {
		dir := t.TempDir()
		stack := openLayoutStack(t, dir)
		seedLayoutUsers(t, stack, "alice", "bob", "carol")

		putLayout(t, stack, "alice", []byte(layoutAlice))
		putLayout(t, stack, "bob", []byte(layoutBob))
		assertLayout(t, "alice", layoutOf(t, stack.call(t, "alice", http.MethodGet, nil)), []byte(layoutAlice))
		assertLayout(t, "bob", layoutOf(t, stack.call(t, "bob", http.MethodGet, nil)), []byte(layoutBob))
		assertLayout(t, "carol", layoutOf(t, stack.call(t, "carol", http.MethodGet, nil)), []byte("null"))

		restarted := openLayoutStack(t, dir)
		restarted.tokens = map[string]string{}
		assertLayout(t, "alice after restart", layoutOf(t, restarted.call(t, "alice", http.MethodGet, nil)), []byte(layoutAlice))
		assertLayout(t, "bob after restart", layoutOf(t, restarted.call(t, "bob", http.MethodGet, nil)), []byte(layoutBob))
		assertLayout(t, "carol after restart", layoutOf(t, restarted.call(t, "carol", http.MethodGet, nil)), []byte("null"))
	})

	t.Run("opaque_bytes_round_trip_through_the_handler_and_a_restart", func(t *testing.T) {
		dir := t.TempDir()
		stack := openLayoutStack(t, dir)
		seedLayoutUsers(t, stack, "alice")

		for label, layout := range map[string]string{"duplicate keys": layoutDuplicateKeys, "invalid UTF-8": layoutInvalidUTF8, "HTML and line separators": layoutHTMLEscaped} {
			putLayout(t, stack, "alice", []byte(layout))
			assertLayout(t, label, layoutOf(t, stack.call(t, "alice", http.MethodGet, nil)), []byte(layout))
			restarted := openLayoutStack(t, dir)
			assertLayout(t, label+" after restart", layoutOf(t, restarted.call(t, "alice", http.MethodGet, nil)), []byte(layout))
		}
	})

	t.Run("local_falls_back_to_the_legacy_layout_without_rewriting_it", func(t *testing.T) {
		dir := t.TempDir()
		stack := openLayoutStack(t, dir)
		legacy := []byte(`{"panes":[{"id":"legacy"}]}`)
		if err := stack.cursors.SetLayout(legacy); err != nil {
			t.Fatalf("seed legacy layout: %v", err)
		}
		if got := stack.identities.Layout("local"); len(got) != 0 {
			t.Fatalf("fixture identity already holds a local layout: %s", got)
		}
		statePath := filepath.Join(dir, "state-v2.json")
		stateBefore, err := os.ReadFile(statePath)
		if err != nil {
			t.Fatalf("read legacy state file: %v", err)
		}
		assertLayout(t, "local legacy fallback", layoutOf(t, stack.call(t, "local", http.MethodGet, nil)), legacy)

		putLayout(t, stack, "local", []byte(layoutAlice))
		assertLayout(t, "local after PUT", layoutOf(t, stack.call(t, "local", http.MethodGet, nil)), []byte(layoutAlice))
		stateAfter, err := os.ReadFile(statePath)
		if err != nil {
			t.Fatalf("re-read legacy state file: %v", err)
		}
		if !bytes.Equal(stateAfter, stateBefore) {
			t.Fatalf("legacy state-v2.json changed after saving a local layout:\nbefore %s\nafter  %s", stateBefore, stateAfter)
		}

		restarted := openLayoutStack(t, dir)
		assertLayout(t, "local after restart", layoutOf(t, restarted.call(t, "local", http.MethodGet, nil)), []byte(layoutAlice))
		if got := restarted.cursors.GetLayout(); !bytes.Equal(compactBytes(t, got), compactBytes(t, legacy)) {
			t.Fatalf("legacy cursorstore layout = %q, want untouched %q", got, legacy)
		}
	})

	t.Run("oidc_user_never_sees_the_legacy_layout", func(t *testing.T) {
		dir := t.TempDir()
		stack := openLayoutStack(t, dir)
		if err := stack.cursors.SetLayout([]byte(`{"panes":[{"id":"legacy-local-only"}]}`)); err != nil {
			t.Fatalf("seed legacy layout: %v", err)
		}
		oidcUser, err := stack.identities.SignIn(identity.SignIn{Issuer: "https://idp.example", Subject: "oidc-sub", Admit: true, Now: time.Now().UTC()})
		if err != nil {
			t.Fatalf("sign in OIDC user: %v", err)
		}
		assertLayout(t, "OIDC user with a legacy layout present", layoutOf(t, stack.call(t, oidcUser.ID, http.MethodGet, nil)), []byte("null"))
	})

	t.Run("invalid_input_answers_400_and_leaves_the_layout_unchanged", func(t *testing.T) {
		dir := t.TempDir()
		stack := openLayoutStack(t, dir)
		seedLayoutUsers(t, stack, "alice")
		putLayout(t, stack, "alice", []byte(layoutAlice))

		identityPath := filepath.Join(dir, "identity-v1.json")
		identityBefore, err := os.ReadFile(identityPath)
		if err != nil {
			t.Fatalf("read identity file: %v", err)
		}
		identityHash := sha256.Sum256(identityBefore)

		for label, body := range map[string][]byte{
			"malformed JSON":              []byte(`{"panes":[`),
			"empty body":                  {},
			"duplicate trailing document": []byte(`{} {}`),
		} {
			recorder := stack.call(t, "alice", http.MethodPut, body)
			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("%s: status = %d, want 400: %s", label, recorder.Code, recorder.Body.String())
			}
			if strings.TrimSpace(recorder.Body.String()) != `{"error":"invalid layout"}` {
				t.Fatalf("%s: body = %q, want invalid layout error", label, recorder.Body.String())
			}
		}

		identityAfter, err := os.ReadFile(identityPath)
		if err != nil {
			t.Fatalf("re-read identity file: %v", err)
		}
		if got := sha256.Sum256(identityAfter); got != identityHash || !bytes.Equal(identityAfter, identityBefore) {
			t.Fatal("rejected layout PUT rewrote the identity state file")
		}
		assertLayout(t, "alice after rejected PUTs", layoutOf(t, stack.call(t, "alice", http.MethodGet, nil)), []byte(layoutAlice))
	})

	t.Run("oversized_body_is_rejected", func(t *testing.T) {
		dir := t.TempDir()
		stack := openLayoutStack(t, dir)
		seedLayoutUsers(t, stack, "alice")

		oversized := []byte(`{"pad":"` + strings.Repeat("a", maxLayoutBytes) + `"}`)
		recorder := stack.call(t, "alice", http.MethodPut, oversized)
		if recorder.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("oversized PUT status = %d, want 413: %s", recorder.Code, recorder.Body.String())
		}
		assertLayout(t, "alice after oversized PUT", layoutOf(t, stack.call(t, "alice", http.MethodGet, nil)), []byte("null"))
	})
}
