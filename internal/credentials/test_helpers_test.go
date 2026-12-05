package credentials

import (
	"path/filepath"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/identity"
)

func credentialTestIdentities(t *testing.T) *identity.Store {
	t.Helper()
	store, err := identity.Open(filepath.Join(t.TempDir(), "identity.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, userID := range []string{"alice", "bob"} {
		if err := store.PutUser(identity.User{ID: userID}); err != nil {
			t.Fatal(err)
		}
		if userID == "alice" {
			if _, err := store.ReserveAccount(identity.AccountAllocation{
				UserID: userID, Username: userID, Home: filepath.Join(t.TempDir(), userID),
			}, mustCredentialRange(t)); err != nil {
				t.Fatal(err)
			}
		}
		if userID == "alice" {
			account, ok := store.Account(userID)
			if !ok {
				t.Fatal("reserved account missing")
			}
			if _, err := store.MarkAccountProvisioned(account); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := store.PutTeam(identity.Team{
		ID: "team-a", OwnerID: "alice", Members: map[string]identity.TeamRole{"bob": identity.TeamMember},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ReserveAccount(identity.AccountAllocation{
		UserID: "bob", Username: "bob", Home: filepath.Join(t.TempDir(), "bob"),
	}, mustCredentialRange(t)); err != nil {
		t.Fatal(err)
	}
	bobAccount, ok := store.Account("bob")
	if !ok {
		t.Fatal("reserved Bob account missing")
	}
	if _, err := store.MarkAccountProvisioned(bobAccount); err != nil {
		t.Fatal(err)
	}
	return store
}

func mustCredentialRange(t *testing.T) identity.UIDRange {
	t.Helper()
	uidRange, err := identity.NewUIDRange(20000, 20100)
	if err != nil {
		t.Fatal(err)
	}
	return uidRange
}
