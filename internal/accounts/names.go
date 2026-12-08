package accounts

import (
	"crypto/sha256"
	"encoding/base32"
	"strings"
)

func nameHash(id string) string {
	sum := sha256.Sum256([]byte(id))
	return strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(sum[:]))[:10]
}
