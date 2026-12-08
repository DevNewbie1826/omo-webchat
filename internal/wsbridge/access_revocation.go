package wsbridge

import (
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/wscontract"
)

// Live access revocation: identity changes and revoked session tokens reach
// connected sockets without waiting for the client's next frame.

// closeUnauthorized is the WebSocket close code for a socket whose session
// token was revoked or whose user was disabled or deleted.
const closeUnauthorized uint16 = 4401

// IdentityChanges is the identity store's change feed. A change is only a
// wake-up: every connection recomputes its role from current state, because a
// change's user list can omit someone who lost access (a removed team member).
type IdentityChanges interface {
	Subscribe(func(identity.Change)) (cancel func())
}

// identityChanged runs on the identity writer's goroutine, outside the store
// lock. It only signals each connection; the role is recomputed on the
// connection's own run loop, ordered with its frame dispatch.
func (h *Handler) identityChanged(identity.Change) {
	h.conns.Range(func(_, value any) bool {
		conn := value.(*connection)
		select {
		case conn.accessCheck <- struct{}{}:
		default: // a check is already pending and will read current state
		}
		return true
	})
}

// CloseTokens closes, with code 4401, every socket opened with one of the
// revoked session tokens. Closing runs asynchronously so a wedged socket never
// delays the logout or user revocation that triggered it.
func (h *Handler) CloseTokens(tokens []string) {
	revoked := make(map[string]struct{}, len(tokens))
	for _, token := range tokens {
		revoked[token] = struct{}{}
	}
	h.conns.Range(func(_, value any) bool {
		conn := value.(*connection)
		if _, ok := revoked[conn.principal.Token]; ok && conn.principal.Token != "" {
			go conn.closeWith(closeUnauthorized, "session revoked")
		}
		return true
	})
}

// recheckAccess applies the caller's current access to this socket: an
// inactive user gets an error frame and the socket closes; a bound chat whose
// project is no longer visible is detached with one access_revoked; a changed
// role that still grants access is announced with access.changed.
func (c *connection) recheckAccess() {
	if c.bridge.cfg.UserActive == nil || !c.bridge.cfg.UserActive(c.principal.UserID) {
		chatID, _ := c.unbind()
		c.sendErrorFor(chatID, "access_revoked", "account is no longer active", "", "")
		c.closeWith(closeUnauthorized, "account is no longer active")
		return
	}
	c.stateMu.Lock()
	wsID, chatID, generation, previous := c.wsID, c.chatID, c.bindingGeneration, c.boundRole
	c.stateMu.Unlock()
	if chatID == "" {
		return
	}
	role := c.role(wsID)
	switch {
	case role == identity.RoleNone:
		c.revokeBinding(generation, "", "")
	case role != previous:
		c.stateMu.Lock()
		current := c.bindingGeneration == generation
		if current {
			c.boundRole = role
		}
		c.stateMu.Unlock()
		if current {
			_ = c.write(wscontract.AccessChangedFrame{Type: "access.changed", WsID: wsID, Role: role.String()})
		}
	}
}

// revokeBinding detaches the chat binding of generation and reports whether it
// was still current. Only the caller that detaches sends access_revoked, so
// concurrent revocations produce one frame; detaching first means no frame of
// that chat can follow it, because chat writes require the current binding.
func (c *connection) revokeBinding(generation uint64, command, requestID string) bool {
	chatID, _, sub := c.detachBindingIf(func() bool { return c.chatID != "" && c.bindingGeneration == generation })
	if chatID == "" {
		return false
	}
	sub.releaseTransfer()
	c.sendErrorFor(chatID, "access_revoked", "project access was removed", command, requestID)
	return true
}
