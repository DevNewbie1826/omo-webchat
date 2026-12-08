package accounts

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/cursorstore"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

func TestProjectACLSync_usersChangedAddsLaterAdminToReadyProjectsOnce(t *testing.T) {
	// Given: a project synced at startup before any admin existed
	fixture := newProjectFixture(t, false)
	var gainedRestarts []string
	lifecycle, err := NewProjectLifecycle(ProjectLifecycleConfig{
		Context: fixture.ctx, Manager: fixture.manager,
		Workspaces: func() []cursorstore.Workspace { return fixture.projects },
		RestartGained: func(_ context.Context, userID string) (bool, error) {
			gainedRestarts = append(gainedRestarts, userID)
			return false, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := lifecycle.Startup(fixture.ctx); err != nil {
		t.Fatal(err)
	}
	if err := fixture.identities.SetProjectProvisioning(fixture.workspace.ID, identity.ProjectProvisioningReady, ""); err != nil {
		t.Fatal(err)
	}
	if err := fixture.identities.PutUser(identity.User{ID: "admin", Admin: true}); err != nil {
		t.Fatal(err)
	}

	// When: the user change is observed, twice
	lifecycle.UsersChanged()
	afterFirst := len(fixture.supervisor.Calls())
	lifecycle.UsersChanged()

	// Then: the admin gained deferred access once and the unchanged set did no work
	ready, err := lifecycle.BeforeOpen(fixture.ctx, fixture.workspace.ID, "admin")
	if err != nil || ready || !reflect.DeepEqual(gainedRestarts, []string{"admin"}) {
		t.Fatalf("admin access check = %v, %v; restarts = %v", ready, err, gainedRestarts)
	}
	if calls := fixture.supervisor.Calls()[afterFirst:]; len(calls) != 0 {
		t.Fatalf("unchanged editor set issued supervisor calls: %+v", calls)
	}
}

func TestProjectACLSync_membershipChangesRestartLostAndDeferGainedAccess(t *testing.T) {
	fixture := newProjectFixture(t, false)
	var lostRestarts []string
	var gainedRestarts []string
	gainedReady := false
	lifecycle, err := NewProjectLifecycle(ProjectLifecycleConfig{
		Context: fixture.ctx, Manager: fixture.manager,
		Workspaces: func() []cursorstore.Workspace { return fixture.projects },
		RestartLost: func(_ context.Context, userID string) error {
			lostRestarts = append(lostRestarts, userID)
			return nil
		},
		RestartGained: func(_ context.Context, userID string) (bool, error) {
			gainedRestarts = append(gainedRestarts, userID)
			return gainedReady, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := lifecycle.Startup(fixture.ctx); err != nil {
		t.Fatal(err)
	}
	if err := fixture.identities.PutUser(identity.User{ID: "editor"}); err != nil {
		t.Fatal(err)
	}
	if err := fixture.identities.PutGrant(identity.Grant{ProjectID: fixture.workspace.ID, Principal: "user:editor", Role: identity.RoleEditor}); err != nil {
		t.Fatal(err)
	}
	lifecycle.MembersChanged(fixture.workspace.ID)
	ready, err := lifecycle.BeforeOpen(fixture.ctx, fixture.workspace.ID, "editor")
	if err != nil || ready || !reflect.DeepEqual(gainedRestarts, []string{"editor"}) {
		t.Fatalf("gained access check = %v, %v; restarts = %v", ready, err, gainedRestarts)
	}
	gainedReady = true
	ready, err = lifecycle.BeforeOpen(fixture.ctx, fixture.workspace.ID, "editor")
	if err != nil || !ready || !reflect.DeepEqual(gainedRestarts, []string{"editor", "editor"}) {
		t.Fatalf("idle gained access check = %v, %v; restarts = %v", ready, err, gainedRestarts)
	}

	if err := fixture.identities.PutUser(identity.User{ID: "team-editor"}); err != nil {
		t.Fatal(err)
	}
	if err := fixture.identities.PutTeam(identity.Team{
		ID: "team", Name: "Team", OwnerID: "owner", Members: map[string]identity.TeamRole{"team-editor": identity.TeamMember},
	}); err != nil {
		t.Fatal(err)
	}
	if err := fixture.identities.PutGrant(identity.Grant{ProjectID: fixture.workspace.ID, Principal: "team:team", Role: identity.RoleEditor}); err != nil {
		t.Fatal(err)
	}
	beforeTeamChange := len(fixture.supervisor.Calls())
	lifecycle.TeamMembersChanged("team")
	teamGroups := make([]string, 0, 2)
	for _, call := range fixture.supervisor.Calls()[beforeTeamChange:] {
		if call.Op == privproto.OpSetGroupMembers {
			var args privproto.SetGroupMembersArgs
			if err := json.Unmarshal(call.Args, &args); err != nil {
				t.Fatal(err)
			}
			teamGroups = append(teamGroups, args.Group)
		}
	}
	if want := []string{"omo-t-" + nameHash("team"), "omo-p-" + nameHash(fixture.workspace.ID)}; !reflect.DeepEqual(teamGroups, want) {
		t.Fatalf("team change group order = %v, want %v", teamGroups, want)
	}
	gainedReady = false
	ready, err = lifecycle.BeforeOpen(fixture.ctx, fixture.workspace.ID, "team-editor")
	if err != nil || ready || !reflect.DeepEqual(gainedRestarts, []string{"editor", "editor", "team-editor"}) {
		t.Fatalf("team grant access check = %v, %v; restarts = %v", ready, err, gainedRestarts)
	}
	if err := fixture.identities.DeleteGrant(fixture.workspace.ID, "user:editor"); err != nil {
		t.Fatal(err)
	}
	if err := fixture.identities.DeleteGrant(fixture.workspace.ID, "team:team"); err != nil {
		t.Fatal(err)
	}
	lifecycle.MembersChanged(fixture.workspace.ID)
	if !reflect.DeepEqual(lostRestarts, []string{"editor", "team-editor"}) {
		t.Fatalf("lost access restarts = %v, want [editor team-editor]", lostRestarts)
	}
}
