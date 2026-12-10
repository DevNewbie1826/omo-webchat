package identity

import (
	"errors"
	"path/filepath"
	"reflect"
	"testing"
)

func TestDeleteProjectRemovesGrantsInvitesAndSettings(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "identity-v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.PutUser(User{ID: "owner"}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutGrant(Grant{ProjectID: "ws-delete", Principal: "user:owner", Role: RoleOwner}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutProjectSettings(ProjectSettings{ProjectID: "ws-delete", FollowersCanReadFiles: true}); err != nil {
		t.Fatal(err)
	}
	store.mu.Lock()
	store.data.Invites["invite-delete"] = Invite{TargetKind: "project", TargetID: "ws-delete"}
	store.data.Invites["invite-keep"] = Invite{TargetKind: "project", TargetID: "ws-other"}
	store.mu.Unlock()

	if err := store.DeleteProject("ws-delete"); err != nil {
		t.Fatal(err)
	}
	if _, ok := store.Grant("ws-delete", "user:owner"); ok {
		t.Fatal("project grant survived deletion")
	}
	if _, ok := store.ProjectSettings("ws-delete"); ok {
		t.Fatal("project settings survived deletion")
	}
	if _, ok := store.snapshot().Invites["invite-delete"]; ok {
		t.Fatal("project invite survived deletion")
	}
	if _, ok := store.snapshot().Invites["invite-keep"]; !ok {
		t.Fatal("invite for a different project was removed")
	}
	reopened, err := Open(store.path)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := reopened.snapshot().Invites["invite-delete"]; ok {
		t.Fatal("project invite survived persisted deletion")
	}
	if _, ok := reopened.snapshot().Invites["invite-keep"]; !ok {
		t.Fatal("invite for a different project was removed from persisted state")
	}
}

func TestProjectPendingClone_persistsAcrossProvisioningAndReopen(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "identity-v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	clone := ProjectClone{URL: "git@github.com:org/app.git", UserID: "owner"}
	if err := store.SetProjectPendingClone("project", clone); err != nil {
		t.Fatal(err)
	}
	if err := store.SetProjectProvisioning("project", ProjectProvisioningFailed, "clone failed"); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(store.path)
	if err != nil {
		t.Fatal(err)
	}
	if settings, _ := reopened.ProjectSettings("project"); settings.PendingClone != clone || settings.Provisioning != ProjectProvisioningFailed {
		t.Fatalf("reopened settings = %+v", settings)
	}
	if err := reopened.SetProjectPendingClone("project", ProjectClone{}); err != nil {
		t.Fatal(err)
	}
	if settings, _ := reopened.ProjectSettings("project"); settings.PendingClone != (ProjectClone{}) {
		t.Fatalf("cleared clone = %+v", settings.PendingClone)
	}
	for _, invalid := range []ProjectClone{{URL: "https://example.com/r.git"}, {UserID: "owner"}} {
		if err := reopened.SetProjectPendingClone("project", invalid); !errors.Is(err, ErrInvalid) {
			t.Fatalf("SetProjectPendingClone(%+v) = %v, want ErrInvalid", invalid, err)
		}
	}
}

func TestProjectProvisioning_survivesFileSettingsMutationAndReturnsEffectiveEditors(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "identity-v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, user := range []User{{ID: "owner"}, {ID: "editor"}, {ID: "team-editor"}, {ID: "follower"}} {
		if err := store.PutUser(user); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.PutGrant(Grant{ProjectID: "project", Principal: "user:owner", Role: RoleOwner}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutGrant(Grant{ProjectID: "project", Principal: "user:editor", Role: RoleEditor}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutGrant(Grant{ProjectID: "project", Principal: "user:follower", Role: RoleFollower}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutTeam(Team{ID: "team", Name: "Team", OwnerID: "owner", Members: map[string]TeamRole{"team-editor": TeamMember}}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutGrant(Grant{ProjectID: "project", Principal: "team:team", Role: RoleEditor}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutProjectSettings(ProjectSettings{ProjectID: "project", FollowersCanReadFiles: false}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetProjectProvisioning("project", ProjectProvisioningFailed, "setfacl failed"); err != nil {
		t.Fatal(err)
	}

	if _, err := store.MutateProject(ProjectMutation{
		Kind: SetProjectSettings, ActorID: "owner", ProjectID: "project", FollowersCanReadFiles: true,
	}); err != nil {
		t.Fatal(err)
	}
	settings, ok := store.ProjectSettings("project")
	if !ok || !settings.FollowersCanReadFiles || settings.Provisioning != ProjectProvisioningFailed ||
		settings.ProvisioningError != "setfacl failed" {
		t.Fatalf("project settings after file permission mutation = %+v, %v", settings, ok)
	}
	if got, want := store.ProjectEditorUsers("project"), []string{"editor", "owner", "team-editor"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("effective project editors = %v, want %v", got, want)
	}
}

func TestDeletedAccountGroup_isNotRematerializedOrReallocated(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "identity-v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	idRange, err := NewUIDRange(20_000, 20_010)
	if err != nil {
		t.Fatal(err)
	}
	group, err := store.ReserveAccountGroup(AccountGroupAllocation{
		Kind: ProjectAccountGroup, ResourceID: "project", Name: "omo-p-abcdefghij",
	}, idRange)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.MarkAccountGroupDeleted(ProjectAccountGroup, "project"); err != nil {
		t.Fatal(err)
	}

	if groups := store.AccountGroups(); len(groups) != 0 {
		t.Fatalf("active account groups = %+v, want none", groups)
	}
	deleted := store.DeletedAccountGroups()
	if len(deleted) != 1 || deleted[0] != (AccountGroup{
		Kind: ProjectAccountGroup, ResourceID: "project", Name: group.Name, GID: group.GID, Deleted: true,
	}) {
		t.Fatalf("deleted groups = %+v", deleted)
	}
	if _, err := store.ReserveAccountGroup(AccountGroupAllocation{
		Kind: ProjectAccountGroup, ResourceID: "project", Name: group.Name,
	}, idRange); !errors.Is(err, ErrAccountDeleted) {
		t.Fatalf("reserve deleted project group = %v, want ErrAccountDeleted", err)
	}
	reopened, err := Open(store.path)
	if err != nil {
		t.Fatal(err)
	}
	if deleted := reopened.DeletedAccountGroups(); len(deleted) != 1 || deleted[0].GID != group.GID {
		t.Fatalf("persisted deleted groups = %+v", deleted)
	}
}
