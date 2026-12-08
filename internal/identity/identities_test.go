package identity

import (
	"path/filepath"
	"testing"
)

func TestIdentityKeyKeepsDistinctIssuerSubjectPairsDistinct(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "identity-v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, userID := range []string{"u-first", "u-second"} {
		if err := store.PutUser(User{ID: userID}); err != nil {
			t.Fatal(err)
		}
	}
	pairs := []Identity{
		{Issuer: "issuer\x00part", Subject: "subject", UserID: "u-first"},
		{Issuer: "issuer", Subject: "part\x00subject", UserID: "u-second"},
	}
	for _, identity := range pairs {
		if err := store.PutIdentity(identity); err != nil {
			t.Fatalf("PutIdentity(%q, %q): %v", identity.Issuer, identity.Subject, err)
		}
		if got, ok := store.Identity(identity.Issuer, identity.Subject); !ok || got != identity {
			t.Fatalf("Identity lookup = %#v, %v; want %#v", got, ok, identity)
		}
	}
}
