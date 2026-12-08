package identity

import (
	"encoding/hex"
	"strings"
	"testing"
)

func TestGeneratedIDsUseTypedPrefixesAnd128RandomBits(t *testing.T) {
	for _, generate := range []struct {
		prefix string
		makeID func() (string, error)
	}{
		{prefix: "u-", makeID: NewUserID},
		{prefix: "t-", makeID: NewTeamID},
		{prefix: "inv-", makeID: NewInviteID},
	} {
		id, err := generate.makeID()
		if err != nil {
			t.Fatal(err)
		}
		suffix := strings.TrimPrefix(id, generate.prefix)
		if !strings.HasPrefix(id, generate.prefix) || len(suffix) != 32 {
			t.Fatalf("generated ID %q does not have prefix %q and 32 hex digits", id, generate.prefix)
		}
		if _, err := hex.DecodeString(suffix); err != nil {
			t.Fatalf("generated ID %q has invalid hex suffix: %v", id, err)
		}
	}
}
