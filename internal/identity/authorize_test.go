package identity

import (
	"path/filepath"
	"reflect"
	"testing"
)

func TestProjectRoleUsesMaxGrantAndCapsTeamRole(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "identity-v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	users := []User{
		{ID: "admin", Admin: true},
		{ID: "direct-editor"},
		{ID: "team-editor"},
		{ID: "disabled", Disabled: true},
	}
	for _, user := range users {
		if err := store.PutUser(user); err != nil {
			t.Fatal(err)
		}
	}
	team := Team{ID: "t-team", OwnerID: "admin", Members: map[string]TeamRole{
		"direct-editor": TeamMember,
		"team-editor":   TeamMember,
	}}
	if err := store.PutTeam(team); err != nil {
		t.Fatal(err)
	}
	for _, grant := range []Grant{
		{ProjectID: "project-a", Principal: "user:direct-editor", Role: RoleEditor},
		{ProjectID: "project-a", Principal: "team:t-team", Role: RoleOwner},
		{ProjectID: "project-b", Principal: "user:team-editor", Role: RoleFollower},
		{ProjectID: "project-b", Principal: "team:t-team", Role: RoleEditor},
	} {
		if err := store.PutGrant(grant); err != nil {
			t.Fatal(err)
		}
	}
	authorizer := NewAuthorizer(store, func(projectID string) bool {
		return projectID == "project-a" || projectID == "project-b"
	})

	cases := []struct {
		name      string
		userID    string
		projectID string
		want      Role
	}{
		{"admin implicit owner", "admin", "project-a", RoleOwner},
		{"direct editor beats capped team owner", "direct-editor", "project-a", RoleEditor},
		{"team grant beats direct follower", "team-editor", "project-b", RoleEditor},
		{"disabled user has no access", "disabled", "project-a", RoleNone},
		{"unknown user has no access", "missing-user", "project-a", RoleNone},
		{"missing project has no access", "admin", "missing-project", RoleNone},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := authorizer.ProjectRole(tc.userID, tc.projectID); got != tc.want {
				t.Fatalf("ProjectRole(%q, %q) = %v, want %v", tc.userID, tc.projectID, got, tc.want)
			}
		})
	}
}

func TestVisibleProjectsContainsOnlyAuthorizedProjects(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "identity-v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.PutUser(User{ID: "alice"}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutUser(User{ID: "admin", Admin: true}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutGrant(Grant{ProjectID: "visible", Principal: "user:alice", Role: RoleFollower}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutProjectSettings(ProjectSettings{ProjectID: "registered"}); err != nil {
		t.Fatal(err)
	}
	authorizer := NewAuthorizer(store, func(projectID string) bool {
		return projectID == "visible" || projectID == "stale" || projectID == "registered"
	})
	if got, want := authorizer.VisibleProjects("alice"), map[string]Role{"visible": RoleFollower}; !reflect.DeepEqual(got, want) {
		t.Fatalf("VisibleProjects = %#v, want %#v", got, want)
	}
	if got, want := authorizer.VisibleProjects("admin"), map[string]Role{
		"visible": RoleOwner, "registered": RoleOwner,
	}; !reflect.DeepEqual(got, want) {
		t.Fatalf("admin VisibleProjects = %#v, want %#v", got, want)
	}
}

func TestProjectParticipantsReturnsEnabledEffectiveUsersInIDOrder(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "identity-v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	users := []User{
		{ID: "admin", DisplayName: "Admin", Admin: true},
		{ID: "alice", DisplayName: "Alice"},
		{ID: "team-owner", DisplayName: "Team owner"},
		{ID: "team-member", DisplayName: "Team member"},
		{ID: "disabled", DisplayName: "Disabled", Disabled: true},
		{ID: "outsider", DisplayName: "Outsider"},
	}
	for _, user := range users {
		if err := store.PutUser(user); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.PutTeam(Team{
		ID: "t-team", OwnerID: "team-owner",
		Members: map[string]TeamRole{"team-member": TeamMember, "disabled": TeamManager},
	}); err != nil {
		t.Fatal(err)
	}
	for _, grant := range []Grant{
		{ProjectID: "project", Principal: "user:alice", Role: RoleFollower},
		{ProjectID: "project", Principal: "team:t-team", Role: RoleEditor},
	} {
		if err := store.PutGrant(grant); err != nil {
			t.Fatal(err)
		}
	}
	authorizer := NewAuthorizer(store, func(projectID string) bool { return projectID == "project" })

	got := authorizer.ProjectParticipants("project")
	names := make([]string, len(got))
	for index, user := range got {
		names[index] = user.ID + ":" + user.DisplayName
	}
	want := []string{
		"admin:Admin", "alice:Alice", "team-member:Team member", "team-owner:Team owner",
	}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("ProjectParticipants = %v, want %v", names, want)
	}
	if got := authorizer.ProjectParticipants("missing"); len(got) != 0 {
		t.Fatalf("missing-project participants = %+v, want empty", got)
	}
}
