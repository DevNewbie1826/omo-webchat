package omorpc

const (
	CmdGetAuthProviders = "get_auth_providers"
	CmdLoginStart       = "login_start"
	CmdLoginAPIKey      = "login_api_key"
	CmdLogout           = "logout"
	CmdLoginCancel      = "login_cancel"
)

// GetAuthProviders lists configured providers without exposing credential
// values.
type GetAuthProviders struct {
	SessionID string `json:"sessionId"`
}

func (GetAuthProviders) commandName() string { return CmdGetAuthProviders }

// LoginStart begins an OAuth login for a provider.
type LoginStart struct {
	SessionID string `json:"sessionId"`
	Provider  string `json:"provider"`
	SlotID    string `json:"slotId,omitempty"`
}

func (LoginStart) commandName() string { return CmdLoginStart }

// LoginAPIKey stores a provider API key.
type LoginAPIKey struct {
	SessionID string `json:"sessionId"`
	Provider  string `json:"provider"`
	Key       string `json:"key"`
	Region    string `json:"region,omitempty"`
}

func (LoginAPIKey) commandName() string { return CmdLoginAPIKey }

// Logout removes or revokes a provider login.
type Logout struct {
	SessionID string `json:"sessionId"`
	Provider  string `json:"provider"`
	SlotID    string `json:"slotId,omitempty"`
}

func (Logout) commandName() string { return CmdLogout }

// LoginCancel aborts the provider's in-flight login.
type LoginCancel struct {
	SessionID string `json:"sessionId"`
	Provider  string `json:"provider"`
}

func (LoginCancel) commandName() string { return CmdLoginCancel }
