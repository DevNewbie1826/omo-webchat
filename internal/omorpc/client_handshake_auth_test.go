package omorpc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"testing"
	"time"
)

func TestClientRejectsRPCChallengeWithInvalidServerProof(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	clientConn, serverConn := net.Pipe()
	serverResult := make(chan error, 1)
	releaseServer := make(chan struct{})
	serverDone := make(chan struct{})
	t.Cleanup(func() {
		close(releaseServer)
		if err := serverConn.Close(); err != nil {
			t.Errorf("close test auth peer: %v", err)
		}
		<-serverDone
	})
	key := bytes.Repeat([]byte{0x5a}, 32)
	go func() {
		defer close(serverDone)
		reader := bufio.NewReader(serverConn)
		line, err := reader.ReadBytes('\n')
		if err != nil {
			serverResult <- err
			return
		}
		var request struct {
			ID   string `json:"id"`
			Auth struct {
				ClientNonce string `json:"client_nonce"`
			} `json:"auth"`
		}
		if err := json.Unmarshal(line, &request); err != nil {
			serverResult <- err
			return
		}
		transcript := RPCAuthTranscript{
			LaunchID:    "123e4567-e89b-12d3-a456-426614174000",
			ClientNonce: request.Auth.ClientNonce,
			ServerNonce: strings.Repeat("cd", 32),
		}
		serverProof := rpcServerProof(key, transcript)
		serverProof[0] ^= 0xff
		info, err := json.Marshal(ProtocolInfo{
			ProtocolVersion: 1,
			ServerVersion:   "1.0.0",
			Capabilities:    []string{"multi_session", "extension_events"},
			Mode:            "multi",
			Auth: &RPCAuthChallenge{LaunchID: transcript.LaunchID, ServerNonce: transcript.ServerNonce,
				ServerProof: hex.EncodeToString(serverProof)},
		})
		if err != nil {
			serverResult <- err
			return
		}
		if err := writeRPCHandshakeResponse(serverConn, rpcHandshakeResponse{
			ID: request.ID, Command: CmdGetProtocolInfo, Data: json.RawMessage(info),
		}); err != nil {
			serverResult <- err
			return
		}
		line, err = reader.ReadBytes('\n')
		if err != nil {
			serverResult <- nil
			return
		}
		var next struct {
			ID   string `json:"id"`
			Type string `json:"type"`
		}
		if err := json.Unmarshal(line, &next); err != nil {
			serverResult <- err
			return
		}
		if next.Type != CmdAuthenticate {
			serverResult <- errors.New("client sent an unexpected command despite invalid server proof")
			return
		}
		if err := writeRPCHandshakeResponse(serverConn, rpcHandshakeResponse{
			ID: next.ID, Command: CmdAuthenticate, Data: map[string]any{},
		}); err != nil {
			serverResult <- err
			return
		}
		line, err = reader.ReadBytes('\n')
		if err != nil {
			serverResult <- err
			return
		}
		if err := json.Unmarshal(line, &next); err != nil {
			serverResult <- err
			return
		}
		if next.Type != CmdSetClientInfo {
			serverResult <- errors.New("client sent an unexpected command after authenticate")
			return
		}
		if err := writeRPCHandshakeResponse(serverConn, rpcHandshakeResponse{
			ID: next.ID, Command: CmdSetClientInfo, Data: map[string]any{},
		}); err != nil {
			serverResult <- err
			return
		}
		serverResult <- nil
		<-releaseServer
	}()

	client, err := DialWithConfig(ctx, "brokered", Config{
		Dial: func(context.Context) (net.Conn, error) { return clientConn, nil },
		AuthKey: func(context.Context, string) ([]byte, bool, error) {
			return key, true, nil
		},
	})
	if client != nil {
		if err := client.Close(); err != nil {
			t.Fatalf("close rejected client: %v", err)
		}
	}
	if err == nil {
		t.Fatal("DialWithConfig accepted a server challenge with an invalid proof")
	}
	select {
	case err := <-serverResult:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatalf("peer did not observe rejected connection: %v", ctx.Err())
	}
}

type rpcHandshakeResponse struct {
	ID      string
	Command string
	Data    any
}

func writeRPCHandshakeResponse(conn net.Conn, reply rpcHandshakeResponse) error {
	response, err := json.Marshal(map[string]any{
		"id": reply.ID, "type": "response", "command": reply.Command, "success": true, "data": reply.Data,
	})
	if err != nil {
		return err
	}
	_, err = conn.Write(append(response, '\n'))
	return err
}
