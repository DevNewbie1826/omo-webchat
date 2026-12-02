package wsbridge

import (
	"errors"

	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/wscontract"
)

// Frame authorization: the project role every client frame needs. The role
// itself always comes from Config.Authorize at decision time, never from the
// attach, so a grant change applies to the next frame on a live socket.

var errAttachOnly = errors.New("followers can only attach to a running chat")

// frameMinRole is the permission table for frames acting on the socket's bound
// chat. bound is false for frames dispatched before any binding exists (hello,
// ping, chat.create, sessions.subscribe), which authorize themselves.
func frameMinRole(frame wscontract.ClientFrame) (minRole identity.Role, bound bool) {
	switch frame.(type) {
	case *wscontract.ChatSendFrame, *wscontract.ChatAbortFrame, *wscontract.ChatSetFrame, *wscontract.ChatCompactFrame,
		*wscontract.ChatQueueRemoveFrame, *wscontract.ChatQueueMoveFrame, *wscontract.ChatQueueClearFrame,
		*wscontract.ApprovalRespondFrame, *wscontract.ApprovalProgressFrame, *wscontract.ChatDisconnectFrame:
		return identity.RoleEditor, true
	case *wscontract.ChatCommandsFrame, *wscontract.ChatModelsFrame, *wscontract.ChatStatsFrame,
		*wscontract.ActivityRefreshFrame, *wscontract.ChatResumeFrame, *wscontract.ChatCloseFrame:
		return identity.RoleFollower, true
	}
	return identity.RoleNone, false
}

func (c *connection) role(wsID string) identity.Role {
	if c.bridge.cfg.Authorize == nil {
		return identity.RoleNone
	}
	return c.bridge.cfg.Authorize(c.principal.UserID, wsID)
}

// authorizeBoundFrame re-checks the caller's role on the bound chat's project
// for one frame. Lost access detaches the chat binding of generation but keeps
// the socket; a binding an earlier revocation already detached answers like
// any frame on an unbound socket.
func (c *connection) authorizeBoundFrame(wsID string, generation uint64, typ string, frame wscontract.ClientFrame) bool {
	minRole, bound := frameMinRole(frame)
	role := c.role(wsID)
	switch {
	case role == identity.RoleNone:
		if !c.revokeBinding(generation, typ, requestID(frame)) {
			c.sendError("session_mismatch", "no chat is bound to this socket", "", requestID(frame))
		}
		return false
	case !bound || role < minRole:
		c.sendError("forbidden", "insufficient role", typ, requestID(frame))
		return false
	}
	return true
}

// followerMayAttach: a follower only joins a provider route that is already
// live; opening, resuming, forcing or recovering one needs an editor.
func (c *connection) followerMayAttach(f *wscontract.ChatCreateFrame) bool {
	return (f.Force == nil || !*f.Force) && (f.Recovery == nil || !*f.Recovery) && c.bridge.cfg.Manager.Live(f.ChatID)
}
