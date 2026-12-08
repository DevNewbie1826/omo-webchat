package wsbridge

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/lxzan/gws"

	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/omorpc"
)

// newIdentityHarness is the authz harness with roles, users and the change
// feed served by a real identity store: editor and follower on ws-a, outsider
// editing ws-b.
func newIdentityHarness(t *testing.T) (*authzHarness, *identity.Store) {
	t.Helper()
	ids := newIdentityStore(t)
	return startAuthzHarness(t, identityAccess(ids)), ids
}

func newIdentityStore(t *testing.T) *identity.Store {
	t.Helper()
	ids, err := identity.Open(filepath.Join(t.TempDir(), "identity-v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, userID := range []string{"editor", "follower", "outsider"} {
		if err := ids.PutUser(identity.User{ID: userID, DisplayName: userID}); err != nil {
			t.Fatal(err)
		}
	}
	for _, grant := range []identity.Grant{
		{ProjectID: "ws-a", Principal: "user:editor", Role: identity.RoleEditor},
		{ProjectID: "ws-a", Principal: "user:follower", Role: identity.RoleFollower},
		{ProjectID: "ws-b", Principal: "user:outsider", Role: identity.RoleEditor},
	} {
		if err := ids.PutGrant(grant); err != nil {
			t.Fatal(err)
		}
	}
	return ids
}

func identityAccess(ids *identity.Store) harnessAccess {
	authorizer := identity.NewAuthorizer(ids, func(projectID string) bool { return projectID == "ws-a" || projectID == "ws-b" })
	return harnessAccess{
		authorize: authorizer.ProjectRole,
		identity:  ids,
		userActive: func(userID string) bool {
			user, ok := ids.User(userID)
			return ok && !user.Disabled
		},
	}
}

func isErrorCode(code string) func(map[string]any) bool {
	return func(frame map[string]any) bool { return frame["type"] == "error" && frame["code"] == code }
}

func receivedFrames(t *testing.T, frames *collector) []map[string]any {
	t.Helper()
	frames.mu.Lock()
	raws := append([]json.RawMessage(nil), frames.frames...)
	frames.mu.Unlock()
	decoded := make([]map[string]any, 0, len(raws))
	for _, raw := range raws {
		var frame map[string]any
		if err := json.Unmarshal(raw, &frame); err != nil {
			t.Fatal(err)
		}
		decoded = append(decoded, frame)
	}
	return decoded
}

// awaitFrame waits for a matching frame without consuming it, so the test can
// still check what arrived around it.
func awaitFrame(t *testing.T, frames *collector, label string, match func(map[string]any) bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		frames.mu.Lock()
		generation, closed := frames.generation, frames.streamClosed
		frames.mu.Unlock()
		for _, frame := range receivedFrames(t, frames) {
			if match(frame) {
				return
			}
		}
		if closed {
			t.Fatalf("%s: socket closed first; frames: %v", label, receivedFrames(t, frames))
		}
		if err := frames.waitAfter(generation, time.Until(deadline)); err != nil {
			t.Fatalf("%s: timed out; frames: %v", label, receivedFrames(t, frames))
		}
	}
}

func awaitCloseCode(t *testing.T, frames *collector, label string) uint16 {
	t.Helper()
	frames.mu.Lock()
	if frames.closed == nil {
		frames.closed = make(chan struct{})
	}
	closed := frames.closed
	frames.mu.Unlock()
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatalf("%s: socket was not closed", label)
	}
	frames.mu.Lock()
	defer frames.mu.Unlock()
	var closeErr *gws.CloseError
	if !errors.As(frames.closeErr, &closeErr) {
		t.Fatalf("%s: close = %v, want a close frame", label, frames.closeErr)
	}
	return closeErr.Code
}

func TestRevocationFanoutGrantRemovalMidStream(t *testing.T) {
	h, ids := newIdentityHarness(t)
	editor, editorFrames := h.attach("editor", "ws-a", "chat-a")
	follower, followerFrames := h.attach("follower", "ws-a", "chat-a")
	writeClient(t, editor, prompt("chat-a", "streamed"))
	nextSuccessfulSendAcks(t, editorFrames, "streamed")
	editorFrames.next(t, "run.done")
	followerFrames.next(t, "run.done")

	if err := ids.DeleteGrant("ws-a", "user:follower"); err != nil {
		t.Fatal(err)
	}
	awaitFrame(t, followerFrames, "grant removal", isErrorCode("access_revoked"))
	writeClient(t, editor, prompt("chat-a", "after-revoke"))
	nextSuccessfulSendAcks(t, editorFrames, "after-revoke")
	editorFrames.next(t, "run.done")
	// A later change that still leaves the follower without access must not
	// revoke a second time.
	if err := ids.PutUser(identity.User{ID: "follower", DisplayName: "renamed"}); err != nil {
		t.Fatal(err)
	}
	fence(t, follower, followerFrames, "after-revoke")

	revocations := 0
	for _, frame := range receivedFrames(t, followerFrames) {
		switch {
		case isErrorCode("access_revoked")(frame):
			revocations++
			if frame["sessionId"] != "chat-a" {
				t.Fatalf("access_revoked lost its chat: %v", frame)
			}
		case revocations > 0 && frame["sessionId"] == "chat-a":
			t.Fatalf("chat frame after access_revoked: %v", frame)
		}
	}
	if revocations != 1 {
		t.Fatalf("access_revoked frames = %d, want exactly 1", revocations)
	}
}

func TestRevocationFanoutKeepsInFlightRun(t *testing.T) {
	h, ids := newIdentityHarness(t)
	releasePrompt := h.daemon.BlockHandler(omorpc.CmdPrompt)
	defer releasePrompt()
	editor, editorFrames := h.attach("editor", "ws-a", "chat-a")
	_, followerFrames := h.attach("follower", "ws-a", "chat-a")
	writeClient(t, editor, prompt("chat-a", "in-flight"))
	if !h.daemon.AwaitRequestCount(omorpc.CmdPrompt, 1, 5*time.Second) {
		t.Fatal("prompt never reached the engine")
	}

	if err := ids.DeleteGrant("ws-a", "user:editor"); err != nil {
		t.Fatal(err)
	}
	requireErrorCode(t, editorFrames, "runner grant removal", "access_revoked")
	releasePrompt()
	if done := followerFrames.next(t, "run.done"); done["sessionId"] != "chat-a" {
		t.Fatalf("observer run.done = %v", done)
	}
	if aborts := h.daemon.RequestCount(omorpc.CmdAbort); aborts != 0 {
		t.Fatalf("engine aborts after revoking the runner = %d, want 0", aborts)
	}
}

func TestRevocationFanoutDemotionSendsAccessChanged(t *testing.T) {
	h, ids := newIdentityHarness(t)
	editor, frames := h.attach("editor", "ws-a", "chat-a")

	if err := ids.PutGrant(identity.Grant{ProjectID: "ws-a", Principal: "user:editor", Role: identity.RoleFollower}); err != nil {
		t.Fatal(err)
	}
	if changed := frames.next(t, "access.changed"); changed["wsId"] != "ws-a" || changed["role"] != "follower" {
		t.Fatalf("access.changed = %v, want ws-a follower", changed)
	}
	writeClient(t, editor, prompt("chat-a", "demoted"))
	if got := requireErrorCode(t, frames, "send after demotion", "forbidden"); got["requestId"] != "demoted" {
		t.Fatalf("demoted send refusal = %v", got)
	}
	if err := ids.PutUser(identity.User{ID: "editor", DisplayName: "renamed"}); err != nil {
		t.Fatal(err)
	}
	fence(t, editor, frames, "demoted")
	for _, frame := range receivedFrames(t, frames) {
		if frame["type"] == "access.changed" {
			t.Fatalf("unchanged role produced another access.changed: %v", frame)
		}
	}
	if prompts := h.daemon.RequestCount(omorpc.CmdPrompt); prompts != 0 {
		t.Fatalf("engine prompts after the demoted send = %d, want 0", prompts)
	}
}

func TestRevocationFanoutDisabledUserClosesSocket(t *testing.T) {
	h, ids := newIdentityHarness(t)
	_, editorFrames := h.attach("editor", "ws-a", "chat-a")
	follower, followerFrames := h.attach("follower", "ws-a", "chat-a")

	if err := ids.PutUser(identity.User{ID: "editor", Disabled: true}); err != nil {
		t.Fatal(err)
	}
	requireErrorCode(t, editorFrames, "disabled user", "access_revoked")
	if code := awaitCloseCode(t, editorFrames, "disabled user"); code != closeUnauthorized {
		t.Fatalf("disabled user close code = %d, want %d", code, closeUnauthorized)
	}
	fence(t, follower, followerFrames, "other-user")
}

func TestRevocationFanoutWithoutUserResolverFailsClosed(t *testing.T) {
	ids := newIdentityStore(t)
	access := identityAccess(ids)
	access.userActive = nil
	h := startAuthzHarness(t, access)
	_, frames := h.attach("editor", "ws-a", "chat-a")

	if err := ids.PutUser(identity.User{ID: "editor", DisplayName: "renamed"}); err != nil {
		t.Fatal(err)
	}
	requireErrorCode(t, frames, "unresolvable user", "access_revoked")
	if code := awaitCloseCode(t, frames, "unresolvable user"); code != closeUnauthorized {
		t.Fatalf("close code without a user resolver = %d, want %d", code, closeUnauthorized)
	}
}

func TestRevocationFanoutRevokedTokensCloseSockets(t *testing.T) {
	h, _ := newIdentityHarness(t)
	_, editorFrames := h.attach("editor", "ws-a", "chat-a")
	_, firstFollower := h.connect("follower")
	_, secondFollower := h.connect("follower")
	outsider, outsiderFrames := h.connect("outsider")

	h.sessions.Revoke(h.tokens["editor"])
	if code := awaitCloseCode(t, editorFrames, "logout"); code != closeUnauthorized {
		t.Fatalf("logout close code = %d, want %d", code, closeUnauthorized)
	}
	h.sessions.RevokeUser("follower")
	for label, frames := range map[string]*collector{"first follower": firstFollower, "second follower": secondFollower} {
		if code := awaitCloseCode(t, frames, label); code != closeUnauthorized {
			t.Fatalf("%s close code = %d, want %d", label, code, closeUnauthorized)
		}
	}
	fence(t, outsider, outsiderFrames, "unrevoked")
}
