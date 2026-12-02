package identity

import (
	"path/filepath"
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
