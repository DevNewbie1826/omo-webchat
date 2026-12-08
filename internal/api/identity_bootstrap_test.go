package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/auth"
	"github.com/DevNewbie1826/omo-webchat/internal/config"
	"github.com/DevNewbie1826/omo-webchat/internal/cursorstore"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
)

func TestAuthCheckReportsBootstrappedLocalAdmin(t *testing.T) {
	stateDir := t.TempDir()
	cursors, err := cursorstore.Open(filepath.Join(stateDir, "state-v2.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := cursors.SaveWorkspace(cursorstore.Workspace{ID: "ws-test", Name: "Test", Path: stateDir}); err != nil {
		t.Fatal(err)
	}
	identities, err := openIdentityStore(filepath.Join(stateDir, "identity-v1.json"), cursors)
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	sessions := auth.NewSessionStore(t.Context(), "dev123", logger)
	server := New(t.Context(), &config.Config{}, cursors, sessions, nil, http.NotFoundHandler(), logger,
		WithIdentity(identities, identity.NewAuthorizer(identities, func(string) bool { return true })))
	handler := server.Handler()

	login := httptest.NewRecorder()
	handler.ServeHTTP(login, httptest.NewRequest(http.MethodPost, "/api/login", bytes.NewBufferString(`{"password":"dev123"}`)))
	if login.Code != http.StatusOK {
		t.Fatalf("password login status = %d: %s", login.Code, login.Body.String())
	}
	cookies := login.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("password login returned %d cookies, want one", len(cookies))
	}
	check := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/auth/check", nil)
	request.AddCookie(cookies[0])
	handler.ServeHTTP(check, request)
	var got map[string]any
	if err := json.Unmarshal(check.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]any{
		"status": "ok", "userId": "local", "displayName": "Local admin",
		"admin": true, "mode": "password", "passwordLogin": true,
	} {
		if got[key] != want {
			t.Errorf("auth/check %s = %v, want %v", key, got[key], want)
		}
	}
	create := httptest.NewRecorder()
	createRequest := httptest.NewRequest(http.MethodPost, "/api/workspaces/ws-test/chats", bytes.NewBufferString(`{"name":"Authored chat"}`))
	createRequest.AddCookie(cookies[0])
	handler.ServeHTTP(create, createRequest)
	if create.Code != http.StatusCreated {
		t.Fatalf("create chat status = %d: %s", create.Code, create.Body.String())
	}
	var chat struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(create.Body.Bytes(), &chat); err != nil {
		t.Fatal(err)
	}
	created, err := cursors.GetChat(chat.ID)
	if err != nil || created.CreatedBy != "local" {
		t.Fatalf("created chat author = %q, error = %v; want local", created.CreatedBy, err)
	}
}

func TestOpenIdentityBootstrapsLegacyStateWithoutRewritingIt(t *testing.T) {
	stateDir := t.TempDir()
	statePath := filepath.Join(stateDir, "state-v2.json")
	cursors, err := cursorstore.Open(statePath)
	if err != nil {
		t.Fatal(err)
	}
	for _, workspace := range []cursorstore.Workspace{
		{ID: "ws-one", Name: "One", Path: filepath.Join(stateDir, "one")},
		{ID: "ws-two", Name: "Two", Path: filepath.Join(stateDir, "two")},
	} {
		if err := cursors.SaveWorkspace(workspace); err != nil {
			t.Fatal(err)
		}
	}
	for _, chat := range []cursorstore.Chat{
		{ID: "chat-one", WorkspaceID: "ws-one", Name: "One"},
		{ID: "chat-two", WorkspaceID: "ws-one", Name: "Two"},
		{ID: "chat-three", WorkspaceID: "ws-two", Name: "Three"},
	} {
		if err := cursors.SaveChat(chat); err != nil {
			t.Fatal(err)
		}
	}
	for _, chatID := range []string{"chat-one", "chat-two", "chat-three"} {
		chat, err := cursors.GetChat(chatID)
		if err != nil {
			t.Fatal(err)
		}
		if chat.CreatedBy != "" {
			t.Errorf("legacy chat %q createdBy = %q, want empty", chatID, chat.CreatedBy)
		}
	}
	legacyLayout := json.RawMessage(`{"panes":[{"id":"legacy"}]}`)
	if err := cursors.SetLayout(legacyLayout); err != nil {
		t.Fatal(err)
	}
	stateBefore, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	stateHash := sha256.Sum256(stateBefore)

	store, err := openIdentityStore(filepath.Join(stateDir, "identity-v1.json"), cursors)
	if err != nil {
		t.Fatal(err)
	}
	admin, ok := store.User("local")
	if !ok || admin.DisplayName != "Local admin" || !admin.Admin || admin.CreatedAt.IsZero() {
		t.Fatalf("bootstrap admin = %#v, %v", admin, ok)
	}
	for _, workspaceID := range []string{"ws-one", "ws-two"} {
		grant, ok := store.Grant(workspaceID, "user:local")
		if !ok || grant.Role != identity.RoleOwner {
			t.Fatalf("workspace %q grant = %#v, %v", workspaceID, grant, ok)
		}
	}
	if layout := store.Layout("local"); !bytes.Equal(layout, legacyLayout) {
		t.Fatalf("migrated layout = %s, want exact bytes %s", layout, legacyLayout)
	}
	if err := store.SetLayout("local", json.RawMessage(`{"panes":["changed"]}`)); err != nil {
		t.Fatal(err)
	}
	reopened, err := openIdentityStore(filepath.Join(stateDir, "identity-v1.json"), cursors)
	if err != nil {
		t.Fatal(err)
	}
	var layout bytes.Buffer
	if err := json.Compact(&layout, reopened.Layout("local")); err != nil {
		t.Fatal(err)
	}
	if layout.String() != `{"panes":["changed"]}` {
		t.Fatalf("existing identity layout was overwritten: %s", layout.String())
	}
	identityBytes, err := os.ReadFile(filepath.Join(stateDir, "identity-v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	var persisted struct {
		Grants map[string]identity.Grant `json:"grants"`
	}
	if err := json.Unmarshal(identityBytes, &persisted); err != nil {
		t.Fatal(err)
	}
	if len(persisted.Grants) != 2 {
		t.Fatalf("grants after second open = %d, want exactly 2", len(persisted.Grants))
	}

	stateAfter, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if got := sha256.Sum256(stateAfter); got != stateHash || !bytes.Equal(stateAfter, stateBefore) {
		t.Fatal("identity bootstrap changed state-v2.json")
	}
}

func TestOpenIdentityCopiesInvalidUTF8LegacyLayoutAndReopens(t *testing.T) {
	stateDir := t.TempDir()
	cursors, err := cursorstore.Open(filepath.Join(stateDir, "state-v2.json"))
	if err != nil {
		t.Fatal(err)
	}
	layout := []byte("{\"panes\":[{\"id\":\"pane-\xff\"}]}")
	if err := cursors.SetLayout(layout); err != nil {
		t.Fatal(err)
	}

	store, err := openIdentityStore(filepath.Join(stateDir, "identity-v1.json"), cursors)
	if err != nil {
		t.Fatalf("open identity store from legacy state: %v", err)
	}
	reopened, err := identity.Open(filepath.Join(stateDir, "identity-v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	if got := reopened.Layout("local"); !bytes.Equal(got, layout) {
		t.Fatalf("reopened local layout = %v, want byte-identical %v", got, layout)
	}
	if user, ok := store.User("local"); !ok || user.ID != "local" {
		t.Fatal("identity bootstrap did not create local admin")
	}
}

func TestOpenIdentityStoreRefusesCorruptExistingFile(t *testing.T) {
	stateDir := t.TempDir()
	path := filepath.Join(stateDir, "identity-v1.json")
	cursors, err := cursorstore.Open(filepath.Join(stateDir, "state-v2.json"))
	if err != nil {
		t.Fatal(err)
	}
	corrupt := []byte("{")
	if err := os.WriteFile(path, corrupt, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := openIdentityStore(path, cursors); err == nil || !strings.Contains(err.Error(), path) || !errors.Is(err, identity.ErrCorrupt) {
		t.Fatalf("open corrupt identity error = %v, want path and ErrCorrupt", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, corrupt) {
		t.Fatal("opening corrupt identity file rewrote it")
	}
}
