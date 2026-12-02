package omorpc

// SetClientInfo is the session-less client handshake record. It advertises
// supported capabilities and optionally authenticates a private engine.
type SetClientInfo struct {
	Width        int      `json:"width"`
	Capabilities []string `json:"capabilities"`
}

func (SetClientInfo) commandName() string { return CmdSetClientInfo }
