package identity

import (
	"path/filepath"
	"testing"
)

func TestProjectMemberCountCountsEffectiveUsersOnce(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "identity-v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, user := range []User{
		{ID: "admin", Admin: true},
		{ID: "owner"},
		{ID: "teammate"},
		{ID: "team-owner"},
		{ID: "disabled", Disabled: true},
	} {
		if err := store.PutUser(user); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.PutTeam(Team{
		ID: "team", OwnerID: "team-owner",
		Members: map[string]TeamRole{"owner": TeamMember, "teammate": TeamManager},
	}); err != nil {
		t.Fatal(err)
	}
	for _, grant := range []Grant{
		{ProjectID: "project", Principal: "user:owner", Role: RoleOwner},
		{ProjectID: "project", Principal: "team:team", Role: RoleEditor},
		{ProjectID: "disabled-project", Principal: "user:disabled", Role: RoleEditor},
	} {
		if err := store.PutGrant(grant); err != nil {
			t.Fatal(err)
		}
	}

	authorizer := NewAuthorizer(store, func(string) bool { return true })
	if got := authorizer.ProjectMemberCount("project"); got != 3 {
		t.Fatalf("effective project members = %d, want owner, team owner, and teammate once", got)
	}
	if got := authorizer.ProjectMemberCount("disabled-project"); got != 0 {
		t.Fatalf("disabled project members = %d, want 0", got)
	}

	if err := store.PutGrant(Grant{ProjectID: "project", Principal: "user:admin", Role: RoleFollower}); err != nil {
		t.Fatal(err)
	}
	if got := authorizer.ProjectMemberCount("project"); got != 4 {
		t.Fatalf("effective project members after admin grant = %d, want 4", got)
	}
}
