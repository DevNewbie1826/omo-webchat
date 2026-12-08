package omorpc

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	defaultClientWidth       = 80
	clientInfoResponseBudget = 5 * time.Second
)

// clientHandshakeCapabilities is the single source of client capabilities for
// set_client_info and the spawn environment. The handshake replaces the
// connection's capability view, so both paths must advertise the full set.
func clientHandshakeCapabilities() []string {
	return []string{capExtensionEvents, capMediaPlaceholders, "question"}
}

type rpcAuthExchange struct {
	clientNonce string
	challenge   RPCAuthChallenge
}

func (c *Client) negotiate(ctx context.Context, ep *connectionEpoch) error {
	var clientNonce string
	var authRequest *RPCAuthRequest
	if c.cfg.AuthKey != nil {
		randomNonce := make([]byte, sha256.Size)
		if _, err := rand.Read(randomNonce); err != nil {
			return fmt.Errorf("omorpc: create RPC auth nonce: %w", err)
		}
		clientNonce = hex.EncodeToString(randomNonce)
		authRequest = &RPCAuthRequest{ClientNonce: clientNonce}
	}
	resp, err := c.callOnEpoch(ctx, ep, GetProtocolInfo{Auth: authRequest})
	if err != nil {
		return fmt.Errorf("%w: protocol handshake: %w", ErrDisconnected, err)
	}
	if !resp.Success {
		return fmt.Errorf("omorpc: protocol handshake: %w", resp.Err())
	}
	var info ProtocolInfo
	if err := json.Unmarshal(resp.Data, &info); err != nil {
		return fmt.Errorf("omorpc: decode protocol info: %w", err)
	}
	if info.Auth != nil {
		if err := c.authenticate(ctx, ep, rpcAuthExchange{clientNonce: clientNonce, challenge: *info.Auth}); err != nil {
			return err
		}
	}
	// Advertise capabilities and authentication before publishing the epoch.
	if err := c.advertiseClientInfo(ctx, ep); err != nil {
		return err
	}
	c.mu.Lock()
	if c.closed || c.current != ep {
		c.mu.Unlock()
		return ErrDisconnected
	}
	copyInfo := info
	copyInfo.Capabilities = append([]string(nil), info.Capabilities...)
	c.info = &copyInfo
	ep.negotiated = true
	prev := ep.previous
	c.mu.Unlock()
	c.notifyEpochChange(EpochToken{epoch: prev}, EpochToken{epoch: ep})
	return nil
}

func (c *Client) authenticate(ctx context.Context, ep *connectionEpoch, auth rpcAuthExchange) error {
	if c.cfg.AuthKey == nil || auth.clientNonce == "" {
		return errors.New("omorpc: server requires RPC authentication but no key resolver is configured")
	}
	if !validRPCLaunchID(auth.challenge.LaunchID) {
		return errors.New("omorpc: malformed RPC authentication challenge")
	}
	serverNonce, err := decodeRPCNonce(auth.challenge.ServerNonce)
	if err != nil {
		return errors.New("omorpc: malformed RPC server nonce")
	}
	serverProof, err := decodeRPCNonce(auth.challenge.ServerProof)
	if err != nil {
		return errors.New("omorpc: malformed RPC server proof")
	}
	key, found, err := c.cfg.AuthKey(ctx, auth.challenge.LaunchID)
	if err != nil {
		return fmt.Errorf("omorpc: read RPC authentication key: %w", err)
	}
	if !found {
		return nil
	}
	key = bytes.Clone(key)
	defer clear(key)
	transcript := RPCAuthTranscript{
		LaunchID:    auth.challenge.LaunchID,
		ClientNonce: auth.clientNonce,
		ServerNonce: hex.EncodeToString(serverNonce),
	}
	if !hmac.Equal(rpcServerProof(key, transcript), serverProof) {
		return errors.New("omorpc: RPC server proof did not match its launch key")
	}
	clientProof := hex.EncodeToString(rpcClientProof(key, transcript))
	response, err := c.callOnEpoch(ctx, ep, Authenticate{ClientProof: clientProof})
	if err != nil {
		return fmt.Errorf("omorpc: authenticate RPC server: %w", err)
	}
	if !response.Success {
		return fmt.Errorf("omorpc: authenticate RPC server: %w", response.Err())
	}
	return nil
}

func validRPCLaunchID(launchID string) bool {
	if len(launchID) != 36 || launchID[8] != '-' || launchID[13] != '-' || launchID[18] != '-' || launchID[23] != '-' {
		return false
	}
	compact := strings.ReplaceAll(launchID, "-", "")
	if len(compact) != 32 {
		return false
	}
	for _, digit := range compact {
		if (digit < '0' || digit > '9') && (digit < 'a' || digit > 'f') {
			return false
		}
	}
	return true
}

func decodeRPCNonce(nonce string) ([]byte, error) {
	if len(nonce) != 2*sha256.Size {
		return nil, errors.New("invalid nonce size")
	}
	for _, digit := range nonce {
		if (digit < '0' || digit > '9') && (digit < 'a' || digit > 'f') {
			return nil, errors.New("nonce is not lower-case hexadecimal")
		}
	}
	decoded, err := hex.DecodeString(nonce)
	if err != nil {
		return nil, fmt.Errorf("decode nonce: %w", err)
	}
	return decoded, nil
}

// rpcServerProof is the host's proof per rpc.md: HMAC over
// senpi-rpc-server, launchId, clientNonce, serverNonce.
func rpcServerProof(key []byte, transcript RPCAuthTranscript) []byte {
	return rpcAuthMAC(key, "senpi-rpc-server", transcript.LaunchID, transcript.ClientNonce, transcript.ServerNonce)
}

// rpcClientProof is the client's proof per rpc.md. Its nonce order is the
// reverse of the server proof: senpi-rpc-client, launchId, serverNonce, clientNonce.
func rpcClientProof(key []byte, transcript RPCAuthTranscript) []byte {
	return rpcAuthMAC(key, "senpi-rpc-client", transcript.LaunchID, transcript.ServerNonce, transcript.ClientNonce)
}

func rpcAuthMAC(key []byte, fields ...string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(strings.Join(fields, "\n"))) // hash.Hash writes never fail
	return mac.Sum(nil)
}

func (c *Client) advertiseClientInfo(ctx context.Context, ep *connectionEpoch) error {
	ctx, cancel := context.WithTimeout(ctx, clientInfoResponseBudget)
	defer cancel()
	_, err := c.callOnEpoch(ctx, ep, SetClientInfo{
		Width:        defaultClientWidth,
		Capabilities: clientHandshakeCapabilities(),
	})
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrDisconnected) || errors.Is(err, context.Canceled) {
		return err
	}
	return nil
}
