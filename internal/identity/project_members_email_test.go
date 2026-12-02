package identity

import (
	"path/filepath"
	"testing"
)

func Test_ProjectMemberLookup_matches_email_without_case(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "identity-v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, user := range []User{
		{ID: "owner"},
		{ID: "invitee", Email: "invitee@example.com", EmailVerified: true},
	} {
		if err := store.PutUser(user); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.PutGrant(Grant{ProjectID: "ws", Principal: "user:owner", Role: RoleOwner}); err != nil {
		t.Fatal(err)
	}

	principal, err := store.MutateProject(ProjectMutation{
		Kind: AddProjectMember, ActorID: "owner", ProjectID: "ws",
		Email: "INVITEE@EXAMPLE.COM", Role: RoleFollower,
	})
	if err != nil {
		t.Fatalf("add member by case-insensitive verified email: %v", err)
	}
	if principal != "user:invitee" {
		t.Fatalf("member principal = %q, want user:invitee", principal)
	}
}
