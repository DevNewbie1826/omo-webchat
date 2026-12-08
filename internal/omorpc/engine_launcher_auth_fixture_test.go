//go:build darwin || linux

package omorpc_test

import (
	"bufio"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"net"
)

type rpcAuthRequest struct {
	ID          string `json:"id"`
	Type        string `json:"type"`
	ClientProof string `json:"client_proof"`
	Auth        struct {
		ClientNonce string `json:"client_nonce"`
	} `json:"auth"`
}

type rpcTestTranscript struct {
	LaunchID    string
	ClientNonce string
	ServerNonce string
}

func readRPCAuthRequest(reader *bufio.Reader) (rpcAuthRequest, error) {
	line, err := reader.ReadBytes('\n')
	if err != nil {
		return rpcAuthRequest{}, err
	}
	var request rpcAuthRequest
	if err := json.Unmarshal(line, &request); err != nil {
		return rpcAuthRequest{}, err
	}
	return request, nil
}

type rpcTestResponse struct {
	ID      string
	Command string
	Data    any
}

func writeRPCResponse(conn net.Conn, response rpcTestResponse) error {
	encoded, err := json.Marshal(map[string]any{
		"id": response.ID, "type": "response", "command": response.Command, "success": true, "data": response.Data,
	})
	if err != nil {
		return err
	}
	_, err = conn.Write(append(encoded, '\n'))
	return err
}

// rpcTestServerProof and rpcTestClientProof spell out the rpc.md transcripts
// independently of production: the server proof covers clientNonce then
// serverNonce, the client proof serverNonce then clientNonce.
func rpcTestServerProof(key []byte, transcript rpcTestTranscript) []byte {
	return rpcTestHMAC(key, "senpi-rpc-server\n"+transcript.LaunchID+"\n"+transcript.ClientNonce+"\n"+transcript.ServerNonce)
}

func rpcTestClientProof(key []byte, transcript rpcTestTranscript) []byte {
	return rpcTestHMAC(key, "senpi-rpc-client\n"+transcript.LaunchID+"\n"+transcript.ServerNonce+"\n"+transcript.ClientNonce)
}

func rpcTestHMAC(key []byte, message string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(message))
	return mac.Sum(nil)
}
