package omorpc

// CmdAuthenticate is the challenge-response completion command.
const CmdAuthenticate = "authenticate"

// GetProtocolInfo is the initial handshake command and may carry an auth nonce.
type GetProtocolInfo struct {
	Auth *RPCAuthRequest `json:"auth,omitempty"`
}

func (GetProtocolInfo) commandName() string { return CmdGetProtocolInfo }

// RPCAuthRequest starts host authentication with a fresh client nonce.
type RPCAuthRequest struct {
	ClientNonce string `json:"client_nonce"`
}

// RPCAuthChallenge identifies the key record and proves the server knows it.
type RPCAuthChallenge struct {
	LaunchID    string `json:"launch_id"`
	ServerNonce string `json:"server_nonce"`
	ServerProof string `json:"server_proof"`
}

// RPCAuthTranscript binds both proofs to one launch and nonce pair.
type RPCAuthTranscript struct {
	LaunchID    string
	ClientNonce string
	ServerNonce string
}

// ProtocolInfo is the data payload of a get_protocol_info response.
type ProtocolInfo struct {
	ProtocolVersion int               `json:"protocolVersion"`
	ServerVersion   string            `json:"serverVersion"`
	Capabilities    []string          `json:"capabilities"`
	Mode            string            `json:"mode"`
	Auth            *RPCAuthChallenge `json:"auth,omitempty"`
}

// Authenticate completes a successful RPC challenge-response handshake.
type Authenticate struct {
	ClientProof string `json:"client_proof"`
}

func (Authenticate) commandName() string { return CmdAuthenticate }
