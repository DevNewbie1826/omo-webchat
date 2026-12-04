package identity

import (
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func newAdminFixture(t *testing.T) *Store {
	t.Helper()
	store, err := Open(filepath.Join(t.TempDir(), "identity-v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, user := range []User{
		{ID: "admin", Admin: true},
		{ID: "second", Admin: true},
		{ID: "alice"},
		{ID: "bob"},
	} {
		if err := store.PutUser(user); err != nil {
			t.Fatal(err)
		}
	}
	return store
}

func boolRef(value bool) *bool { return &value }

func TestAdminUpdateUserProtectsTheLastEnabledAdmin(t *testing.T) {
	store := newAdminFixture(t)
	if err := store.PutUser(User{ID: "second", Disabled: true}); err != nil {
		t.Fatal(err)
	}
	for _, patch := range []AdminUserPatch{
		{ActorID: "admin", UserID: "admin", Admin: boolRef(false)},
		{ActorID: "admin", UserID: "admin", Disabled: boolRef(true)},
		{ActorID: "admin", UserID: "admin", Admin: boolRef(false), Disabled: boolRef(true)},
	} {
		if _, err := store.AdminUpdateUser(patch); !errors.Is(err, ErrLastAdmin) {
			t.Fatalf("patch %+v = %v, want ErrLastAdmin", patch, err)
		}
	}
	user, _ := store.User("admin")
	if !user.Admin || user.Disabled {
		t.Fatalf("sole admin after refusals = %+v, want unchanged", user)
	}
	if err := store.PutUser(User{ID: "second", Admin: true}); err != nil {
		t.Fatal(err)
	}
	user, err := store.AdminUpdateUser(AdminUserPatch{ActorID: "admin", UserID: "admin", Admin: boolRef(false)})
	if err != nil {
		t.Fatal(err)
	}
	if user.Admin {
		t.Fatalf("demoted admin = %+v, want admin=false", user)
	}
}

func TestAdminUpdateUserRequiresAnEnabledAdminActor(t *testing.T) {
	store := newAdminFixture(t)
	disabledAdmin := User{ID: "disabled-admin", Admin: true, Disabled: true}
	if err := store.PutUser(disabledAdmin); err != nil {
		t.Fatal(err)
	}
	for _, actor := range []string{"alice", "disabled-admin", "missing"} {
		_, err := store.AdminUpdateUser(AdminUserPatch{ActorID: actor, UserID: "bob", Disabled: boolRef(true)})
		if !errors.Is(err, ErrForbidden) {
			t.Fatalf("patch by %q = %v, want ErrForbidden", actor, err)
		}
	}
}

func TestAdminUpdateUserValidation(t *testing.T) {
	store := newAdminFixture(t)
	if _, err := store.AdminUpdateUser(AdminUserPatch{ActorID: "admin", UserID: "bob"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("patch without fields = %v, want ErrInvalid", err)
	}
	if _, err := store.AdminUpdateUser(AdminUserPatch{ActorID: "admin", UserID: "missing", Disabled: boolRef(true)}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("patch unknown user = %v, want ErrNotFound", err)
	}
	if _, err := store.AdminUpdateUser(AdminUserPatch{ActorID: "admin", UserID: "bob", Disabled: boolRef(true)}); err != nil {
		t.Fatal(err)
	}
	user, _ := store.User("bob")
	if !user.Disabled {
		t.Fatalf("disabled user = %+v, want disabled", user)
	}
}

func TestAdminDeleteUserBlocksTheLastProjectOwner(t *testing.T) {
	store := newAdminFixture(t)
	if err := store.PutGrant(Grant{ProjectID: "ws-a", Principal: "user:alice", Role: RoleOwner}); err != nil {
		t.Fatal(err)
	}
	_, err := store.AdminDeleteUser(AdminUserDeletion{ActorID: "admin", UserID: "alice"})
	var blocked *LastProjectOwnerError
	if !errors.As(err, &blocked) || len(blocked.ProjectIDs) != 1 || blocked.ProjectIDs[0] != "ws-a" {
		t.Fatalf("delete last owner = %v, want LastProjectOwnerError[ws-a]", err)
	}
	if _, ok := store.User("alice"); !ok {
		t.Fatal("blocked delete removed the user")
	}
	if _, ok := store.Grant("ws-a", "user:alice"); !ok {
		t.Fatal("blocked delete removed the owner grant")
	}
}

func TestAdminDeleteUserOrphanDropsOnlyOwnerGrants(t *testing.T) {
	store := newAdminFixture(t)
	if err := store.PutGrant(Grant{ProjectID: "ws-a", Principal: "user:alice", Role: RoleOwner}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutGrant(Grant{ProjectID: "ws-a", Principal: "user:bob", Role: RoleEditor}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutGrant(Grant{ProjectID: "ws-b", Principal: "user:alice", Role: RoleEditor}); err != nil {
		t.Fatal(err)
	}
	deletion, err := store.AdminDeleteUser(AdminUserDeletion{ActorID: "admin", UserID: "alice", Orphan: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(deletion.ProjectIDs) != 2 || deletion.ProjectIDs[0] != "ws-a" || deletion.ProjectIDs[1] != "ws-b" {
		t.Fatalf("touched projects = %v, want [ws-a ws-b]", deletion.ProjectIDs)
	}
	for _, key := range [][2]string{{"ws-a", "user:alice"}, {"ws-b", "user:alice"}} {
		if _, ok := store.Grant(key[0], key[1]); ok {
			t.Fatalf("deleted user kept grant %v", key)
		}
	}
	if _, ok := store.Grant("ws-a", "user:bob"); !ok {
		t.Fatal("another member's grant was removed")
	}
	user, _ := store.User("alice")
	if !user.Disabled {
		t.Fatalf("deleted user = %+v, want a disabled former member", user)
	}
}

func TestAdminDeleteUserTransferReassignsOwnership(t *testing.T) {
	store := newAdminFixture(t)
	if err := store.PutGrant(Grant{ProjectID: "ws-a", Principal: "user:alice", Role: RoleOwner}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutGrant(Grant{ProjectID: "ws-a", Principal: "user:bob", Role: RoleFollower}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AdminDeleteUser(AdminUserDeletion{
		ActorID: "admin", UserID: "alice", TransferTo: map[string]string{"ws-a": "bob"},
	}); err != nil {
		t.Fatal(err)
	}
	grant, ok := store.Grant("ws-a", "user:bob")
	if !ok || grant.Role != RoleOwner {
		t.Fatalf("transfer target grant = %+v, exists %v, want owner", grant, ok)
	}
	if _, ok := store.Grant("ws-a", "user:alice"); ok {
		t.Fatal("transferred project kept the deleted user's grant")
	}
}

func TestAdminDeleteUserTransferValidation(t *testing.T) {
	store := newAdminFixture(t)
	if err := store.PutGrant(Grant{ProjectID: "ws-a", Principal: "user:alice", Role: RoleOwner}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutUser(User{ID: "disabled-target", Disabled: true}); err != nil {
		t.Fatal(err)
	}
	cases := []map[string]string{
		{"ws-a": "missing"},
		{"ws-a": "disabled-target"},
		{"ws-a": "alice"},
		{"ws-a": ""},
		{"ws-b": "bob"},
	}
	for _, transfer := range cases {
		if _, err := store.AdminDeleteUser(AdminUserDeletion{ActorID: "admin", UserID: "alice", TransferTo: transfer}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("transfer %v = %v, want ErrInvalid", transfer, err)
		}
	}
	if _, ok := store.Grant("ws-a", "user:alice"); !ok {
		t.Fatal("invalid transfer removed the owner grant")
	}
}

func TestAdminDeleteUserTransfersTeamOwnershipAndRevokesInvites(t *testing.T) {
	store := newAdminFixture(t)
	if err := store.PutTeam(Team{
		ID: "team-a", Name: "Team A", OwnerID: "alice", Members: map[string]TeamRole{"alice": TeamManager, "bob": TeamMember},
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutGrant(Grant{ProjectID: "ws-a", Principal: "team:team-a", Role: RoleEditor}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutGrant(Grant{ProjectID: "ws-a", Principal: "user:alice", Role: RoleOwner}); err != nil {
		t.Fatal(err)
	}
	invite, _, err := store.CreateInvite(InviteRequest{
		TargetKind: InviteKindProject, TargetID: "ws-a", InvitedBy: "alice", Role: RoleFollower, Email: "new@example.com",
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	deletion, err := store.AdminDeleteUser(AdminUserDeletion{ActorID: "admin", UserID: "alice", Orphan: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(deletion.TeamIDs) != 1 || deletion.TeamIDs[0] != "team-a" {
		t.Fatalf("touched teams = %v, want [team-a]", deletion.TeamIDs)
	}
	team, _ := store.Team("team-a")
	if team.OwnerID != "admin" || team.Members["admin"] != TeamManager {
		t.Fatalf("team after delete = %+v, want admin as manager owner", team)
	}
	if _, member := team.Members["alice"]; member {
		t.Fatal("deleted user remains a team member")
	}
	if _, ok := store.Grant("ws-a", "team:team-a"); !ok {
		t.Fatal("team grant was removed by deleting a member")
	}
	pending := store.InvitesForTarget(InviteKindProject, "ws-a", time.Now())
	if len(pending) != 0 {
		t.Fatalf("pending invites after delete = %+v, want the sent invite revoked", invite)
	}
}

func TestAdminDeleteUserProtectsTheLocalAdmin(t *testing.T) {
	store := newAdminFixture(t)
	if err := store.PutUser(User{ID: "local", Admin: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AdminDeleteUser(AdminUserDeletion{ActorID: "admin", UserID: "local"}); !errors.Is(err, ErrProtectedUser) {
		t.Fatalf("delete local = %v, want ErrProtectedUser", err)
	}
}

func TestAdminDeleteUserProtectsTheLastEnabledAdmin(t *testing.T) {
	store := newAdminFixture(t)
	if err := store.PutUser(User{ID: "second", Disabled: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AdminDeleteUser(AdminUserDeletion{ActorID: "admin", UserID: "admin"}); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("self-delete as sole admin = %v, want ErrLastAdmin", err)
	}
	if err := store.PutUser(User{ID: "second", Admin: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AdminDeleteUser(AdminUserDeletion{ActorID: "admin", UserID: "admin"}); err != nil {
		t.Fatalf("self-delete with another admin = %v", err)
	}
	user, _ := store.User("admin")
	if !user.Disabled {
		t.Fatalf("self-deleted admin = %+v, want disabled", user)
	}
}

func TestAdminDeleteUserRequiresAnEnabledAdmin(t *testing.T) {
	store := newAdminFixture(t)
	if _, err := store.AdminDeleteUser(AdminUserDeletion{ActorID: "bob", UserID: "alice"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("non-admin delete = %v, want ErrForbidden", err)
	}
	if _, err := store.AdminDeleteUser(AdminUserDeletion{ActorID: "admin", UserID: "missing"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete unknown user = %v, want ErrNotFound", err)
	}
}

func TestUsersIncludesDisabledFormerMembersInIDOrder(t *testing.T) {
	store := newAdminFixture(t)
	if err := store.PutUser(User{ID: "bob", Disabled: true}); err != nil {
		t.Fatal(err)
	}
	users := store.Users()
	if len(users) != 4 {
		t.Fatalf("users = %d, want 4", len(users))
	}
	for index := 1; index < len(users); index++ {
		if users[index-1].ID >= users[index].ID {
			t.Fatalf("users not sorted by ID: %v", users)
		}
	}
}
