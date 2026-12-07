package omorpc

const (
	CmdAttachSession    = "attach_session"
	CmdDetachConnection = "detach_connection"
)

// AttachSession adds this connection as an attachment to a live session.
type AttachSession struct {
	SessionID        string `json:"sessionId"`
	DurableSessionID string `json:"durableSessionId"`
}

func (AttachSession) commandName() string { return CmdAttachSession }

// DetachConnection releases every session attachment held by this connection.
type DetachConnection struct{}

func (DetachConnection) commandName() string { return CmdDetachConnection }
