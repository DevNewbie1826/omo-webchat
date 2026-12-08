package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lxzan/gws"

	"github.com/DevNewbie1826/omo-webchat/internal/auth"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/omorpc"
	"github.com/DevNewbie1826/omo-webchat/internal/omorpc/omorpctest"
	"github.com/DevNewbie1826/omo-webchat/internal/session"
	"github.com/DevNewbie1826/omo-webchat/internal/wsbridge"
	"github.com/DevNewbie1826/omo-webchat/internal/wscontract"
)

const (
	wsAllowed   = "allowed"
	wsForbidden = "forbidden"
	wsRevoked   = "access_revoked"
	wsReady     = "ready"
	wsHidden    = "no_workspace"
)

type wsAuthzFixture struct {
	authzFixture
	daemon *omorpctest.Daemon
	bridge *wsbridge.Handler
	url    string
}

// newWSAuthzFixture serves the REST permission-matrix fixture through the
// real router, session middleware and a bridge wired exactly like Run.
func newWSAuthzFixture(t *testing.T) wsAuthzFixture {
	t.Helper()
	f := newAuthzFixture(t)
	daemonDir, err := os.MkdirTemp("", "ws-authz-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(daemonDir) })
	daemon := omorpctest.New(daemonDir)
	if err := daemon.Start(); err != nil {
		t.Fatal(err)
	}
	daemon.SetDefaultPromptScript(
		map[string]any{"type": omorpctest.EventAgentStart},
		map[string]any{"type": omorpctest.EventAgentSettled, "reason": "end_turn"},
	)
	client, err := omorpc.Dial(t.Context(), daemon.SocketPath())
	if err != nil {
		t.Fatal(err)
	}
	manager := session.NewManager(session.Config{Client: client, Store: (*wsbridge.CursorStore)(f.cursors)})
	server := f.server
	bridge := newRunWebSocketBridge(func() *Server { return server }, f.identities, wsbridge.Config{
		Context: t.Context(), Manager: manager, Store: f.cursors, ServerVersion: client.ServerVersion(), Logger: server.logger,
		PrepareChatVersion: server.prepareChatVersion, ChatVersion: server.chatLifecycleVersion,
	})
	server.bridge = bridge
	httpServer := httptest.NewServer(server.Handler())
	t.Cleanup(func() {
		httpServer.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = manager.CloseAll(ctx)
		_ = client.Close()
		daemon.Stop()
	})
	return wsAuthzFixture{authzFixture: f, daemon: daemon, bridge: bridge, url: "ws" + strings.TrimPrefix(httpServer.URL, "http") + "/api/v2/ws"}
}

func (f wsAuthzFixture) connect(t *testing.T, userID string) (*gws.Conn, *activityE2ECollector) {
	t.Helper()
	frames := &activityE2ECollector{notify: make(chan struct{}, 64), closed: make(chan struct{})}
	conn, response, err := gws.NewClient(frames, &gws.ClientOption{
		Addr:          f.url,
		RequestHeader: http.Header{"Cookie": []string{auth.CookieName + "=" + f.tokens[userID]}},
	})
	if err != nil {
		status := 0
		if response != nil {
			status = response.StatusCode
		}
		t.Fatalf("websocket handshake status = %d: %v", status, err)
	}
	go conn.ReadLoop()
	t.Cleanup(func() { _ = conn.WriteClose(1000, nil) })
	frames.next(t, "hello")
	writeActivityE2EFrame(t, conn, map[string]any{"type": "hello", "version": 2})
	return conn, frames
}

func (f wsAuthzFixture) create(t *testing.T, conn *gws.Conn, frames *activityE2ECollector, chatID string) string {
	t.Helper()
	writeActivityE2EFrame(t, conn, map[string]any{"type": "chat.create", "wsId": "ws-matrix", "chatId": chatID})
	got := frames.nextMatching(t, "", func(frame map[string]any) bool {
		return frame["type"] == wsReady || (frame["type"] == "error" && frame["code"] != "decode_failed")
	})
	if got["type"] == wsReady {
		return wsReady
	}
	code, _ := got["code"].(string)
	return code
}

// bind attaches userID to chat-owned and leaves it with its matrix role. A
// follower joins a route an owner keeps live; the outsider column is a user
// whose team grant is removed after the attach, the only way an outsider can
// hold a bound socket.
func (f wsAuthzFixture) bind(t *testing.T, userID string) (*gws.Conn, *activityE2ECollector) {
	t.Helper()
	switch userID {
	case "follower":
		anchor, anchorFrames := f.connect(t, "owner")
		if got := f.create(t, anchor, anchorFrames, "chat-owned"); got != wsReady {
			t.Fatalf("owner anchor create = %s", got)
		}
	case "outsider":
		f.setTeam(t, "outsider")
	}
	conn, frames := f.connect(t, userID)
	if got := f.create(t, conn, frames, "chat-owned"); got != wsReady {
		t.Fatalf("%s bind = %s", userID, got)
	}
	if userID == "outsider" {
		f.setTeam(t)
	}
	return conn, frames
}

func (f wsAuthzFixture) setTeam(t *testing.T, members ...string) {
	t.Helper()
	team := identity.Team{ID: "revocable", Name: "Revocable", OwnerID: "owner", Members: map[string]identity.TeamRole{}}
	for _, userID := range members {
		team.Members[userID] = identity.TeamMember
	}
	if err := f.identities.PutTeam(team); err != nil {
		t.Fatal(err)
	}
	if err := f.identities.PutGrant(identity.Grant{ProjectID: "ws-matrix", Principal: "team:revocable", Role: identity.RoleEditor}); err != nil {
		t.Fatal(err)
	}
}

// outcome sends frame, fences it with an in-order session_mismatch reply and
// classifies the authorization decision the bridge made for it.
func outcome(t *testing.T, conn *gws.Conn, frames *activityE2ECollector, frame map[string]any, fenceID string) string {
	t.Helper()
	writeActivityE2EFrame(t, conn, frame)
	writeActivityE2EFrame(t, conn, map[string]any{"type": "chat.queue.clear", "sessionId": "fence", "scope": "webchat", "requestId": fenceID})
	frames.nextMatching(t, "error", func(got map[string]any) bool { return got["requestId"] == fenceID })
	frames.mu.Lock()
	defer frames.mu.Unlock()
	decision := wsAllowed
	kept := frames.frames[:0]
	for _, got := range frames.frames {
		if got["type"] == "error" && (got["code"] == wsForbidden || got["code"] == wsRevoked) {
			if decision == wsAllowed {
				decision = got["code"].(string)
			}
			continue
		}
		kept = append(kept, got)
	}
	frames.frames = kept
	return decision
}

func boundFrame(typ string) map[string]any {
	frame := map[string]any{"type": typ, "sessionId": "chat-owned"}
	switch typ {
	case "chat.send":
		frame["requestId"] = "send"
		frame["run"] = map[string]any{"kind": "prompt", "message": "hi"}
	case "chat.set":
		frame["thinkingLevel"] = "low"
	case "chat.queue.remove":
		frame["itemId"] = "missing"
	case "chat.queue.move":
		frame["itemId"], frame["toIndex"] = "missing", 0
	case "chat.queue.clear":
		frame["scope"] = "webchat"
	case "approval.respond":
		frame["id"], frame["cancelled"] = "missing", true
	case "approval.progress":
		frame["id"], frame["answers"] = "missing", map[string]any{}
	}
	return frame
}

func TestWSFramePermissionMatrix(t *testing.T) {
	editors := [5]string{wsAllowed, wsAllowed, wsAllowed, wsForbidden, wsRevoked}
	followers := [5]string{wsAllowed, wsAllowed, wsAllowed, wsAllowed, wsRevoked}
	matrix := map[string][5]string{
		"chat.send":         editors,
		"chat.abort":        editors,
		"chat.set":          editors,
		"chat.compact":      editors,
		"chat.queue.remove": editors,
		"chat.queue.move":   editors,
		"chat.queue.clear":  editors,
		"approval.respond":  editors,
		"approval.progress": editors,
		"chat.disconnect":   editors,
		"chat.commands":     followers,
		"chat.models":       followers,
		"chat.stats":        followers,
		"activity.refresh":  followers,
		"chat.resume":       followers,
		"chat.close":        followers,
	}
	unbound := []string{"hello", "ping", "chat.create", "sessions.subscribe", "provider.answer"}
	for _, typ := range wscontract.ClientFrameTypes() {
		if _, listed := matrix[typ]; !listed && !slices.Contains(unbound, typ) {
			t.Errorf("client frame %s has no WS permission matrix row", typ)
		}
	}

	f := newWSAuthzFixture(t)
	types := make([]string, 0, len(matrix))
	for typ := range matrix {
		types = append(types, typ)
	}
	slices.Sort(types)
	for _, typ := range types {
		want := matrix[typ]
		var row [5]string
		for column, userID := range matrixUsers {
			conn, frames := f.bind(t, userID)
			row[column] = outcome(t, conn, frames, boundFrame(typ), typ+"-"+userID)
			_ = conn.WriteClose(1000, nil)
		}
		t.Logf("%-18s admin=%-14s owner=%-14s editor=%-14s follower=%-14s outsider=%s", typ, row[0], row[1], row[2], row[3], row[4])
		if row != want {
			t.Errorf("%s: outcomes %v, want %v", typ, row, want)
		}
	}

	t.Run("chat.create", func(t *testing.T) {
		// chat-editor has never been opened: following it would start a route.
		idle := map[string]string{}
		for _, userID := range []string{"follower", "outsider", "admin", "owner", "editor"} {
			conn, frames := f.connect(t, userID)
			idle[userID] = f.create(t, conn, frames, "chat-editor")
		}
		live := map[string]string{}
		for _, userID := range matrixUsers {
			conn, frames := f.connect(t, userID)
			live[userID] = f.create(t, conn, frames, "chat-editor")
		}
		t.Logf("chat.create idle  admin=%s owner=%s editor=%s follower=%s outsider=%s", idle["admin"], idle["owner"], idle["editor"], idle["follower"], idle["outsider"])
		t.Logf("chat.create live  admin=%s owner=%s editor=%s follower=%s outsider=%s", live["admin"], live["owner"], live["editor"], live["follower"], live["outsider"])
		wantIdle := map[string]string{"admin": wsReady, "owner": wsReady, "editor": wsReady, "follower": wsForbidden, "outsider": wsHidden}
		wantLive := map[string]string{"admin": wsReady, "owner": wsReady, "editor": wsReady, "follower": wsReady, "outsider": wsHidden}
		for _, userID := range matrixUsers {
			if idle[userID] != wantIdle[userID] || live[userID] != wantLive[userID] {
				t.Errorf("%s create idle=%s live=%s, want idle=%s live=%s", userID, idle[userID], live[userID], wantIdle[userID], wantLive[userID])
			}
		}
	})

	t.Run("sessions.subscribe stays open to every signed-in user", func(t *testing.T) {
		for _, userID := range matrixUsers {
			conn, frames := f.connect(t, userID)
			writeActivityE2EFrame(t, conn, map[string]any{"type": "sessions.subscribe", "mode": "all_live"})
			if ack := frames.next(t, "ack"); ack["command"] != "sessions.subscribe" {
				t.Errorf("%s subscribe ack = %v", userID, ack)
			}
		}
	})
}

func TestWSMintedFollowerSessionChatSendForbidden(t *testing.T) {
	f := newWSAuthzFixture(t)
	follower, frames := f.bind(t, "follower")
	writeActivityE2EFrame(t, follower, map[string]any{"type": "chat.send", "sessionId": "chat-owned", "requestId": "minted", "run": map[string]any{"kind": "prompt", "message": "hi"}})
	got := frames.nextMatching(t, "error", func(frame map[string]any) bool { return frame["requestId"] == "minted" })
	if got["code"] != wsForbidden {
		t.Fatalf("minted follower chat.send = %v, want code forbidden", got)
	}
	if outcome(t, follower, frames, boundFrame("chat.stats"), "after-forbidden") != wsAllowed {
		t.Fatal("follower read frame refused after a forbidden send")
	}
	if prompts := f.daemon.RequestCount(omorpc.CmdPrompt); prompts != 0 {
		t.Fatalf("engine prompts after the follower send = %d, want 0", prompts)
	}
}

func TestWSRoleChangesApplyWithoutReconnect(t *testing.T) {
	f := newWSAuthzFixture(t)
	editor, frames := f.bind(t, "editor")
	if got := outcome(t, editor, frames, boundFrame("chat.send"), "as-editor"); got != wsAllowed {
		t.Fatalf("editor send = %s", got)
	}
	if !f.daemon.AwaitRequestCount(omorpc.CmdPrompt, 1, 5*time.Second) {
		t.Fatal("editor prompt never reached the engine")
	}
	if err := f.identities.PutGrant(identity.Grant{ProjectID: "ws-matrix", Principal: "user:editor", Role: identity.RoleFollower}); err != nil {
		t.Fatal(err)
	}
	if got := outcome(t, editor, frames, boundFrame("chat.send"), "downgraded"); got != wsForbidden {
		t.Fatalf("send after downgrade = %s, want forbidden", got)
	}
	// Disabling the user revokes the socket itself, without waiting for a frame.
	if err := f.identities.PutUser(identity.User{ID: "editor", Disabled: true}); err != nil {
		t.Fatal(err)
	}
	frames.nextMatching(t, "error", func(got map[string]any) bool { return got["code"] == wsRevoked })
	select {
	case <-frames.closed:
	case <-time.After(5 * time.Second):
		t.Fatal("disabled user's socket stayed open")
	}
	var closeErr *gws.CloseError
	if !errors.As(frames.closeErr, &closeErr) || closeErr.Code != 4401 {
		t.Fatalf("disabled user close = %v, want code 4401", frames.closeErr)
	}
	if prompts := f.daemon.RequestCount(omorpc.CmdPrompt); prompts != 1 {
		t.Fatalf("engine prompts = %d, want only the editor's", prompts)
	}
}
