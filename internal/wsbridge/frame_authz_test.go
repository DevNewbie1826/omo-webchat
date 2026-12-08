package wsbridge

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lxzan/gws"

	"github.com/DevNewbie1826/omo-webchat/internal/auth"
	"github.com/DevNewbie1826/omo-webchat/internal/cursorstore"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/omorpc"
	"github.com/DevNewbie1826/omo-webchat/internal/omorpc/omorpctest"
	"github.com/DevNewbie1826/omo-webchat/internal/session"
	"github.com/DevNewbie1826/omo-webchat/internal/wscontract"
)

// roleTable is the harness Authorize: a mutable user -> project -> role map
// read on every call, so tests can change a role between two frames.
type roleTable struct {
	mu    sync.Mutex
	roles map[string]map[string]identity.Role
}

func (r *roleTable) set(userID, wsID string, role identity.Role) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.roles[userID] == nil {
		r.roles[userID] = make(map[string]identity.Role)
	}
	r.roles[userID][wsID] = role
}

func (r *roleTable) authorize(userID, wsID string) identity.Role {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.roles[userID][wsID]
}

type authzHarness struct {
	t        *testing.T
	daemon   *omorpctest.Daemon
	roles    *roleTable
	url      string
	tokens   map[string]string
	sessions *auth.SessionStore
}

// harnessAccess is the access wiring a harness bridge receives.
type harnessAccess struct {
	authorize  func(userID, wsID string) identity.Role
	identity   IdentityChanges
	userActive func(userID string) bool
}

// newAuthzHarness serves ws-a (chat-a, chat-a-idle) and ws-b (chat-b) over a
// real engine fixture behind the real session middleware. editor and follower
// hold those roles on ws-a; outsider only edits ws-b.
func newAuthzHarness(t *testing.T) *authzHarness {
	t.Helper()
	roles := &roleTable{roles: make(map[string]map[string]identity.Role)}
	roles.set("editor", "ws-a", identity.RoleEditor)
	roles.set("follower", "ws-a", identity.RoleFollower)
	roles.set("outsider", "ws-b", identity.RoleEditor)
	h := startAuthzHarness(t, harnessAccess{authorize: roles.authorize})
	h.roles = roles
	return h
}

// startAuthzHarness wires access like Run in sso-dev mode: revoked session
// tokens close their sockets.
func startAuthzHarness(t *testing.T, access harnessAccess) *authzHarness {
	t.Helper()
	dir, err := os.MkdirTemp("", "wsauthz-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	d := omorpctest.New(dir)
	if err := d.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Stop)
	d.SetDefaultPromptScript(
		map[string]any{"type": omorpctest.EventAgentStart},
		map[string]any{"type": "message_end", "message": map[string]any{"role": "assistant", "content": []any{map[string]any{"type": "text", "text": "ok"}}, "model": "mock-model"}},
		map[string]any{"type": omorpctest.EventAgentSettled, "reason": "end_turn"},
	)
	client, err := omorpc.Dial(t.Context(), d.SocketPath())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	store, err := cursorstore.Open(filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, ws := range []cursorstore.Workspace{{ID: "ws-a", Name: "a", Path: dir}, {ID: "ws-b", Name: "b", Path: dir}} {
		if err := store.SaveWorkspace(ws); err != nil {
			t.Fatal(err)
		}
	}
	for _, chat := range []cursorstore.Chat{
		{ID: "chat-a", WorkspaceID: "ws-a", CWD: dir, Name: "a", NameSource: cursorstore.NameSourceAuto},
		{ID: "chat-a-idle", WorkspaceID: "ws-a", CWD: dir, Name: "idle", NameSource: cursorstore.NameSourceAuto},
		{ID: "chat-b", WorkspaceID: "ws-b", CWD: dir, Name: "b", NameSource: cursorstore.NameSourceAuto},
	} {
		if err := store.SaveChat(chat); err != nil {
			t.Fatal(err)
		}
	}
	mgr := session.NewManager(session.Config{Client: client, Store: (*CursorStore)(store)})
	t.Cleanup(func() { _ = mgr.CloseAll(context.Background()) })
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	sessions := auth.NewSessionStore(t.Context(), "pw", logger)
	bridge := New(Config{
		Context: t.Context(), Manager: mgr, Store: store, ServerVersion: client.ServerVersion(), Logger: logger,
		Principal:  func(r *http.Request) (auth.Principal, bool) { return auth.PrincipalFrom(r.Context()) },
		Authorize:  access.authorize,
		Identity:   access.identity,
		UserActive: access.userActive,
	})
	sessions.OnRevoke(func(tokens []string, _ string) { bridge.CloseTokens(tokens) })
	handler := sessions.Middleware(func(userID string) (auth.Principal, bool) {
		return auth.Principal{UserID: userID}, true
	}, bridge)
	ts := httptest.NewServer(handler)
	t.Cleanup(ts.Close)
	tokens := make(map[string]string)
	for _, userID := range []string{"editor", "follower", "outsider"} {
		token, err := sessions.Create(t.Context(), userID)
		if err != nil {
			t.Fatal(err)
		}
		tokens[userID] = token
	}
	return &authzHarness{t: t, daemon: d, url: "ws" + strings.TrimPrefix(ts.URL, "http"), tokens: tokens, sessions: sessions}
}

func (h *authzHarness) dial(userID string, option gws.ClientOption) (*gws.Conn, *collector) {
	h.t.Helper()
	frames := &collector{notify: make(chan struct{}, 64)}
	option.Addr = h.url
	option.RequestHeader = http.Header{"Cookie": []string{auth.CookieName + "=" + h.tokens[userID]}}
	conn, _, err := gws.NewClient(frames, &option)
	if err != nil {
		h.t.Fatal(err)
	}
	go conn.ReadLoop()
	h.t.Cleanup(func() { _ = conn.WriteClose(1000, nil) })
	frames.next(h.t, "hello")
	writeClient(h.t, conn, map[string]any{"type": "hello", "version": 2})
	return conn, frames
}

func (h *authzHarness) connect(userID string) (*gws.Conn, *collector) {
	return h.dial(userID, gws.ClientOption{})
}

func (h *authzHarness) attach(userID, wsID, chatID string) (*gws.Conn, *collector) {
	h.t.Helper()
	conn, frames := h.connect(userID)
	writeClient(h.t, conn, map[string]any{"type": "chat.create", "wsId": wsID, "chatId": chatID})
	frames.next(h.t, "ready")
	return conn, frames
}

// fence returns once every frame written before it has been dispatched: a
// frame for a foreign session is answered in order with session_mismatch.
func fence(t *testing.T, conn *gws.Conn, frames *collector, label string) {
	t.Helper()
	id := "fence-" + label
	writeClient(t, conn, map[string]any{"type": "chat.queue.clear", "sessionId": "fence", "scope": "webchat", "requestId": id})
	frames.nextMatching(t, "error", 5*time.Second, func(frame map[string]any) bool { return frame["requestId"] == id })
}

// requireErrorCode waits for the next error frame with code; unrelated
// asynchronous errors (history replay diagnostics) stay buffered.
func requireErrorCode(t *testing.T, frames *collector, label, code string) map[string]any {
	t.Helper()
	got := frames.nextMatching(t, "error", 5*time.Second, func(frame map[string]any) bool { return frame["code"] == code })
	if got["code"] != code {
		t.Fatalf("%s: error = %v, want code %q", label, got, code)
	}
	return got
}

func prompt(sessionID, requestID string) map[string]any {
	return map[string]any{"type": "chat.send", "sessionId": sessionID, "requestId": requestID, "run": map[string]any{"kind": "prompt", "message": "hi"}}
}

func TestWSFollowerReadOnly(t *testing.T) {
	h := newAuthzHarness(t)
	editor, editorFrames := h.attach("editor", "ws-a", "chat-a")

	t.Run("follower attach to a live chat streams it", func(t *testing.T) {
		_, followerFrames := h.attach("follower", "ws-a", "chat-a")
		writeClient(t, editor, prompt("chat-a", "editor-1"))
		nextSuccessfulSendAcks(t, editorFrames, "editor-1")
		if done := followerFrames.next(t, "run.done"); done["sessionId"] != "chat-a" {
			t.Fatalf("follower stream run.done = %v", done)
		}
		if got := h.daemon.RequestCount(omorpc.CmdPrompt); got != 1 {
			t.Fatalf("engine prompts after the editor send = %d, want 1", got)
		}
	})

	t.Run("follower chat.send is forbidden and never reaches the engine", func(t *testing.T) {
		follower, followerFrames := h.attach("follower", "ws-a", "chat-a")
		writeClient(t, follower, prompt("chat-a", "follower-1"))
		got := requireErrorCode(t, followerFrames, "follower chat.send", "forbidden")
		if got["requestId"] != "follower-1" || got["sessionId"] != "chat-a" {
			t.Fatalf("forbidden frame lost its correlation: %v", got)
		}
		for _, kind := range []string{"steer", "follow_up", "followUp"} {
			writeClient(t, follower, map[string]any{"type": "chat.send", "sessionId": "chat-a", "requestId": kind, "run": map[string]any{"kind": kind, "message": "x"}})
			requireErrorCode(t, followerFrames, "follower "+kind, "forbidden")
		}
		fence(t, follower, followerFrames, "follower-send")
		if got := h.daemon.RequestCount(omorpc.CmdPrompt); got != 1 {
			t.Fatalf("engine prompts after refused follower sends = %d, want 1", got)
		}
	})

	t.Run("follower cannot open, force or recover a chat", func(t *testing.T) {
		follower, followerFrames := h.connect("follower")
		opens := h.daemon.OpenCount()
		for label, frame := range map[string]map[string]any{
			"open idle chat":  {"type": "chat.create", "wsId": "ws-a", "chatId": "chat-a-idle"},
			"force live chat": {"type": "chat.create", "wsId": "ws-a", "chatId": "chat-a", "force": true},
			"recover live":    {"type": "chat.create", "wsId": "ws-a", "chatId": "chat-a", "recovery": true},
		} {
			writeClient(t, follower, frame)
			requireErrorCode(t, followerFrames, label, "forbidden")
		}
		if got := h.daemon.OpenCount(); got != opens {
			t.Fatalf("engine opens after refused follower creates = %d, want %d", got, opens)
		}
	})

	t.Run("outsider create is indistinguishable from a missing project", func(t *testing.T) {
		outsider, outsiderFrames := h.connect("outsider")
		writeClient(t, outsider, map[string]any{"type": "chat.create", "wsId": "ws-a", "chatId": "chat-a"})
		hidden := requireErrorCode(t, outsiderFrames, "outsider create", "no_workspace")
		writeClient(t, outsider, map[string]any{"type": "chat.create", "wsId": "ws-absent", "chatId": "chat-a"})
		absent := requireErrorCode(t, outsiderFrames, "absent project create", "no_workspace")
		if !reflect.DeepEqual(hidden, absent) {
			t.Fatalf("outsider create %v differs from a missing project %v", hidden, absent)
		}
	})
}

func TestWSRoleRecheck(t *testing.T) {
	h := newAuthzHarness(t)
	conn, frames := h.attach("editor", "ws-a", "chat-a")
	writeClient(t, conn, prompt("chat-a", "first"))
	nextSuccessfulSendAcks(t, frames, "first")
	frames.next(t, "run.done")

	h.roles.set("editor", "ws-a", identity.RoleFollower)
	writeClient(t, conn, prompt("chat-a", "after-downgrade"))
	if got := requireErrorCode(t, frames, "send after downgrade", "forbidden"); got["requestId"] != "after-downgrade" {
		t.Fatalf("downgrade refusal = %v", got)
	}
	fence(t, conn, frames, "downgrade")
	if got := h.daemon.RequestCount(omorpc.CmdPrompt); got != 1 {
		t.Fatalf("engine prompts after the downgraded send = %d, want 1", got)
	}
	writeClient(t, conn, map[string]any{"type": "chat.stats", "sessionId": "chat-a"})
	frames.next(t, "stats")

	h.roles.set("editor", "ws-a", identity.RoleNone)
	writeClient(t, conn, map[string]any{"type": "chat.stats", "sessionId": "chat-a"})
	requireErrorCode(t, frames, "frame after revocation", "access_revoked")
	writeClient(t, conn, map[string]any{"type": "chat.stats", "sessionId": "chat-a"})
	if got := requireErrorCode(t, frames, "frame after revocation detached the chat", "session_mismatch"); got["sessionId"] != nil {
		t.Fatalf("revoked socket still bound: %v", got)
	}

	h.roles.set("editor", "ws-a", identity.RoleEditor)
	writeClient(t, conn, map[string]any{"type": "chat.create", "wsId": "ws-a", "chatId": "chat-a"})
	frames.next(t, "ready")
}

// TestWSFrameAuthorizationCoversEveryClientFrame fails when a contract frame
// type is added without a decision in the frame permission table.
func TestWSFrameAuthorizationCoversEveryClientFrame(t *testing.T) {
	unbound := map[string]bool{"hello": true, "ping": true, "chat.create": true, "sessions.subscribe": true, "provider.answer": true}
	editor := map[string]bool{
		"chat.send": true, "chat.abort": true, "chat.set": true, "chat.compact": true,
		"chat.queue.remove": true, "chat.queue.move": true, "chat.queue.clear": true,
		"approval.respond": true, "approval.progress": true, "chat.disconnect": true,
	}
	for _, typ := range wscontract.ClientFrameTypes() {
		minRole, bound := frameMinRole(wscontract.NewClientFrame(typ))
		switch {
		case unbound[typ]:
			if bound {
				t.Errorf("%s is dispatched before binding but has a bound-frame role", typ)
			}
		case !bound:
			t.Errorf("%s has no bound-frame role", typ)
		case editor[typ] && minRole != identity.RoleEditor:
			t.Errorf("%s min role = %d, want editor", typ, minRole)
		case !editor[typ] && minRole != identity.RoleFollower:
			t.Errorf("%s min role = %d, want follower", typ, minRole)
		}
	}
}

func TestWSOriginAcceptsPublicURLHost(t *testing.T) {
	h := New(Config{PublicURL: "https://chat.example.com", Principal: LocalAdminForTests, Authorize: AllowAllForTests})
	for _, tc := range []struct {
		origin string
		want   bool
	}{
		{"", true},
		{"http://127.0.0.1:8080", true},
		{"https://chat.example.com", true},
		{"https://CHAT.example.com", true},
		{"https://evil.example.com", false},
		{"https://chat.example.com.evil.com", false},
		{"https://chat.example.com:8443", false},
		{"null", false},
	} {
		r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/v2/ws", nil)
		if tc.origin != "" {
			r.Header.Set("Origin", tc.origin)
		}
		if got := h.originAllowed(r); got != tc.want {
			t.Errorf("origin %q allowed = %v, want %v", tc.origin, got, tc.want)
		}
	}
	if New(Config{Principal: LocalAdminForTests, Authorize: AllowAllForTests}).originAllowed(func() *http.Request {
		r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/v2/ws", nil)
		r.Header.Set("Origin", "https://chat.example.com")
		return r
	}()) {
		t.Error("public host accepted without a configured public URL")
	}
}

func TestWSFrameAdversarialProbes(t *testing.T) {
	h := newAuthzHarness(t)
	_, _ = h.attach("editor", "ws-a", "chat-a")

	t.Run("forged principal fields inside frames are ignored", func(t *testing.T) {
		follower, frames := h.attach("follower", "ws-a", "chat-a")
		forged := prompt("chat-a", "forged")
		forged["userId"] = "editor"
		forged["principal"] = map[string]any{"UserID": "editor", "Admin": true}
		forged["admin"] = true
		writeClient(t, follower, forged)
		requireErrorCode(t, frames, "forged follower send", "forbidden")

		outsider, outsiderFrames := h.connect("outsider")
		writeClient(t, outsider, map[string]any{"type": "chat.create", "wsId": "ws-a", "chatId": "chat-a", "userId": "editor", "role": "owner"})
		requireErrorCode(t, outsiderFrames, "forged outsider create", "no_workspace")
		fence(t, follower, frames, "forged")
	})

	t.Run("frames cannot target another project's chat", func(t *testing.T) {
		follower, frames := h.attach("follower", "ws-a", "chat-a")
		writeClient(t, follower, prompt("chat-b", "cross"))
		requireErrorCode(t, frames, "send to another project's chat", "session_mismatch")
		writeClient(t, follower, map[string]any{"type": "chat.create", "wsId": "ws-a", "chatId": "chat-b"})
		requireErrorCode(t, frames, "create another project's chat via own wsId", "bad_create")
		editor, editorFrames := h.attach("editor", "ws-a", "chat-a")
		writeClient(t, editor, map[string]any{"type": "chat.create", "wsId": "ws-b", "chatId": "chat-b"})
		requireErrorCode(t, editorFrames, "create in a project without access", "no_workspace")
	})

	t.Run("malformed frames are rejected before dispatch", func(t *testing.T) {
		follower, frames := h.attach("follower", "ws-a", "chat-a")
		for label, raw := range map[string]string{
			"not json":        `{"type":"chat.send",`,
			"no type":         `{"sessionId":"chat-a"}`,
			"array":           `[1,2]`,
			"run not object":  `{"type":"chat.send","sessionId":"chat-a","run":"prompt"}`,
			"unknown kind":    `{"type":"chat.send","sessionId":"chat-a","run":{"kind":"exec","message":"x"}}`,
			"null session":    `{"type":"chat.send","sessionId":null,"run":{"kind":"prompt","message":"x"}}`,
			"wsId wrong type": `{"type":"chat.create","wsId":7,"chatId":"chat-a"}`,
		} {
			if err := follower.WriteMessage(gws.OpcodeText, []byte(raw)); err != nil {
				t.Fatal(err)
			}
			requireErrorCode(t, frames, label, "bad_frame")
		}
		fence(t, follower, frames, "malformed")
	})

	t.Run("an oversized frame closes the socket without dispatch", func(t *testing.T) {
		editor, frames := h.dial("editor", gws.ClientOption{WriteMaxPayloadSize: 32 << 20})
		writeClient(t, editor, map[string]any{"type": "chat.create", "wsId": "ws-a", "chatId": "chat-a"})
		frames.next(t, "ready")
		huge := prompt("chat-a", "huge")
		huge["run"].(map[string]any)["message"] = strings.Repeat("x", 17<<20)
		raw, err := json.Marshal(huge)
		if err != nil {
			t.Fatal(err)
		}
		// The server may close mid-write; the closed socket is the asserted outcome.
		_ = editor.WriteMessage(gws.OpcodeText, raw)
		frames.mu.Lock()
		closed := frames.closed
		if closed == nil {
			frames.closed = make(chan struct{})
			closed = frames.closed
		}
		frames.mu.Unlock()
		select {
		case <-closed:
		case <-time.After(10 * time.Second):
			t.Fatal("oversized frame did not close the socket")
		}
	})

	if got := h.daemon.RequestCount(omorpc.CmdPrompt); got != 0 {
		t.Fatalf("engine prompts after adversarial frames = %d, want 0", got)
	}
}
