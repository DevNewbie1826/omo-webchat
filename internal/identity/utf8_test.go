package identity

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestMutationsRejectInvalidUTF8(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "identity-v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.PutUser(User{ID: "u-valid"}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutTeam(Team{ID: "t-valid", OwnerID: "u-valid", Members: map[string]TeamRole{"u-valid": TeamMember}}); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		put  func() error
	}{
		{"user ID", func() error { return store.PutUser(User{ID: "u-\xff"}) }},
		{"user display name", func() error { return store.PutUser(User{ID: "u-display", DisplayName: "\xff"}) }},
		{"user email", func() error { return store.PutUser(User{ID: "u-email", Email: "\xff"}) }},
		{"identity issuer", func() error {
			return store.PutIdentity(Identity{Issuer: "\xff", Subject: "subject", UserID: "u-valid"})
		}},
		{"identity subject", func() error {
			return store.PutIdentity(Identity{Issuer: "issuer", Subject: "\xff", UserID: "u-valid"})
		}},
		{"identity user ID", func() error {
			return store.PutIdentity(Identity{Issuer: "issuer", Subject: "subject", UserID: "u-\xff"})
		}},
		{"team name", func() error {
			return store.PutTeam(Team{ID: "t-valid", Name: "\xff", OwnerID: "u-valid"})
		}},
		{"team ID", func() error {
			return store.PutTeam(Team{ID: "t-\xff", OwnerID: "u-valid"})
		}},
		{"team owner ID", func() error {
			return store.PutTeam(Team{ID: "t-owner", OwnerID: "u-\xff"})
		}},
		{"team member ID", func() error {
			return store.PutTeam(Team{ID: "t-member", OwnerID: "u-valid", Members: map[string]TeamRole{"u-\xff": TeamMember}})
		}},
		{"project ID", func() error {
			return store.PutProjectSettings(ProjectSettings{ProjectID: "\xff"})
		}},
		{"grant project ID", func() error {
			return store.PutGrant(Grant{ProjectID: "\xff", Principal: "user:u-valid", Role: RoleOwner})
		}},
		{"grant principal", func() error {
			return store.PutGrant(Grant{ProjectID: "ws-valid", Principal: "user:\xff", Role: RoleOwner})
		}},
		{"layout user ID", func() error { return store.SetLayout("u-\xff", []byte(`{}`)) }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if err := test.put(); !errors.Is(err, ErrInvalid) {
				t.Fatalf("mutation error = %v, want ErrInvalid", err)
			}
		})
	}
}
