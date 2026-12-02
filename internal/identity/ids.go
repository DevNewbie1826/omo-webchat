package identity

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
)

func NewUserID() (string, error)   { return newID("u-") }
func NewTeamID() (string, error)   { return newID("t-") }
func NewInviteID() (string, error) { return newID("inv-") }

func newID(prefix string) (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("identity: generate ID: %w", err)
	}
	return prefix + hex.EncodeToString(raw[:]), nil
}
