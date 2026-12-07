package omorpctest

import (
	"net"

	"github.com/DevNewbie1826/omo-webchat/internal/omorpc"
)

func (d *Daemon) handleSessionRequest(conn net.Conn, request map[string]any) {
	id, _ := request["id"].(string)
	command, _ := request["type"].(string)
	sessionID, _ := request["sessionId"].(string)
	if d.handleProviderAuth(conn, id, command, sessionID, request) {
		return
	}
	d.handle(conn, request)
}

func (d *Daemon) handleListSessions(conn net.Conn, id, command, sessionID string) {
	d.mu.Lock()
	sessions := make([]any, 0)
	for _, session := range d.registry {
		if session.live {
			sessions = append(sessions, map[string]any{
				"sessionId":        session.rpcID,
				"durableSessionId": session.durableID,
				"sessionPath":      session.path,
				"sessionFile":      session.path,
			})
		}
	}
	d.mu.Unlock()
	d.write(conn, d.resp(id, command, sessionID, map[string]any{"sessions": sessions}))
}

func (d *Daemon) handleProviderAuth(conn net.Conn, id, command, sessionID string, request map[string]any) bool {
	switch command {
	case omorpc.CmdAttachSession:
		d.mu.Lock()
		session := d.sessionByRPC(sessionID)
		durableID, _ := request["durableSessionId"].(string)
		if session == nil || !session.live || session.durableID != durableID {
			d.mu.Unlock()
			d.write(conn, map[string]any{
				"id": id, "type": "response", "command": command,
				"success": false, "error": omorpc.ErrCodeUnknownSession,
			})
			return true
		}
		d.attachLocked(conn, session)
		data := map[string]any{"sessionId": session.rpcID, "attached": true}
		d.mu.Unlock()
		d.write(conn, d.resp(id, command, sessionID, data))
		return true

	case omorpc.CmdDetachConnection:
		d.mu.Lock()
		d.detachConnectionLocked(conn)
		d.mu.Unlock()
		d.write(conn, d.resp(id, command, "", map[string]any{}))
		return true

	case omorpc.CmdGetAuthProviders, omorpc.CmdLoginStart, omorpc.CmdLoginAPIKey,
		omorpc.CmdLogout, omorpc.CmdLoginCancel, omorpc.CmdExtensionUIResponse:
	default:
		return false
	}

	if sessionID == "" {
		d.write(conn, map[string]any{
			"id": id, "type": "response", "command": command,
			"success": false, "error": omorpc.ErrCodeMissingSessionID,
		})
		return true
	}

	d.mu.Lock()
	session := d.sessionByRPC(sessionID)
	live := session != nil && session.live && !session.ghost
	attached := live && d.attachmentScope && d.connAttachedLocked(conn, session.path)
	d.mu.Unlock()
	if !live {
		d.write(conn, map[string]any{
			"id": id, "type": "response", "command": command,
			"success": false, "error": omorpc.ErrCodeUnknownSession,
		})
		return true
	}
	if command == omorpc.CmdExtensionUIResponse {
		if d.attachmentScope && !attached {
			d.write(conn, map[string]any{
				"id": id, "type": "response", "command": command,
				"success": false, "error": "session_not_attached",
			})
			return true
		}
		return false
	}
	if command != omorpc.CmdGetAuthProviders && !attached {
		d.write(conn, map[string]any{
			"id": id, "type": "response", "command": command,
			"success": false, "error": "session_not_attached",
		})
		return true
	}

	data := map[string]any{}
	if command == omorpc.CmdGetAuthProviders {
		data = map[string]any{
			"origin": "omo",
			"providers": []any{map[string]any{
				"id": "openai", "name": "OpenAI",
				"status": map[string]any{"configured": false},
			}},
		}
	}
	d.write(conn, d.resp(id, command, sessionID, data))
	return true
}
