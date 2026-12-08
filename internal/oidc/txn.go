package oidc

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"time"
)

var (
	ErrTxnInvalid = errors.New("oidc: login transaction invalid")
	ErrTxnExpired = errors.New("oidc: login transaction expired")
)

const maxReturnToBytes = 2048

// Txn is the per-login state carried between the login redirect and the
// callback, sealed into a short-lived cookie instead of server memory.
type Txn struct {
	State       string    `json:"state"`
	Nonce       string    `json:"nonce"`
	Verifier    string    `json:"verifier"`
	ReturnTo    string    `json:"returnTo"`
	InviteToken string    `json:"inviteToken,omitempty"`
	ExpiresAt   time.Time `json:"exp"`
}

// Sealer encrypts transactions with AES-256-GCM under a key that lives only
// in this process, so a restart invalidates every in-flight login. The cookie
// name is the additional data: a value cannot be moved to another cookie.
type Sealer struct {
	aead cipher.AEAD
}

func NewSealer() (*Sealer, error) {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("oidc: generate transaction key: %w", err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("oidc: transaction cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("oidc: transaction cipher: %w", err)
	}
	return &Sealer{aead: aead}, nil
}

func (s *Sealer) Seal(name string, txn Txn) (string, error) {
	plaintext, err := json.Marshal(txn)
	if err != nil {
		return "", fmt.Errorf("oidc: encode transaction: %w", err)
	}
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", fmt.Errorf("oidc: transaction nonce: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(s.aead.Seal(nonce, nonce, plaintext, []byte(name))), nil
}

func (s *Sealer) Open(name, value string, now time.Time) (Txn, error) {
	raw, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil || len(raw) < s.aead.NonceSize()+s.aead.Overhead() {
		return Txn{}, ErrTxnInvalid
	}
	nonceSize := s.aead.NonceSize()
	plaintext, err := s.aead.Open(nil, raw[:nonceSize], raw[nonceSize:], []byte(name))
	if err != nil {
		return Txn{}, ErrTxnInvalid
	}
	var txn Txn
	if err := json.Unmarshal(plaintext, &txn); err != nil {
		return Txn{}, ErrTxnInvalid
	}
	if !now.Before(txn.ExpiresAt) {
		return Txn{}, ErrTxnExpired
	}
	return txn, nil
}

// RandomToken returns 32 random bytes as unpadded base64url (43 characters).
func RandomToken() string {
	raw := make([]byte, 32)
	_, _ = rand.Read(raw) // crypto/rand.Read never returns an error since Go 1.24.
	return base64.RawURLEncoding.EncodeToString(raw)
}

// SanitizeReturnTo keeps a post-login target only when it is a same-origin
// path; anything else becomes "/". Every percent-decoding layer is checked
// too, because browsers and proxies may decode before resolving a redirect.
func SanitizeReturnTo(raw string) string {
	candidate := raw
	for range 4 {
		if !sameOriginPath(candidate) {
			return "/"
		}
		decoded, err := url.PathUnescape(candidate)
		if err != nil {
			return "/"
		}
		if decoded == candidate {
			return raw
		}
		candidate = decoded
	}
	return "/"
}

func sameOriginPath(p string) bool {
	if p == "" || len(p) > maxReturnToBytes || p[0] != '/' {
		return false
	}
	if len(p) > 1 && (p[1] == '/' || p[1] == '\\') {
		return false
	}
	for _, r := range p {
		// Browsers strip tabs and newlines and treat '\' as '/', so any of them
		// could turn "/x" into a scheme-relative URL.
		if r < 0x20 || r == 0x7f || r == '\\' {
			return false
		}
	}
	u, err := url.Parse(p)
	return err == nil && u.Scheme == "" && u.Host == "" && u.User == nil && u.Opaque == ""
}
