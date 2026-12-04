package accounts

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/config"
	"github.com/DevNewbie1826/omo-webchat/internal/cursorstore"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/privhelper"
	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

type projectFixture struct {
	ctx        context.Context
	identities *identity.Store
	manager    *Manager
	supervisor *privhelper.Fake
	lifecycle  *ProjectLifecycle
	workspace  cursorstore.Workspace
	projects   []cursorstore.Workspace
}

func newProjectFixture(t *testing.T, adopted bool) projectFixture {
	t.Helper()
	ctx := t.Context()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	workspacePath := filepath.Join(root, "project")
	if adopted {
		if err := os.Mkdir(workspacePath, 0o775); err != nil {
			t.Fatal(err)
		}
	}
	identities, err := identity.Open(filepath.Join(root, "state", "identity-v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := identities.PutUser(identity.User{ID: "owner"}); err != nil {
		t.Fatal(err)
	}
	if err := identities.PutGrant(identity.Grant{ProjectID: "ws-project", Principal: "user:owner", Role: identity.RoleOwner}); err != nil {
		t.Fatal(err)
	}
	supervisor := privhelper.NewFake()
	if err := supervisor.SetResult(privproto.OpProbeACL, privproto.ProbeACLResult{Supported: true}); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		MultiUser: true, HomesDir: filepath.Join(root, "homes"),
		StateDir: filepath.Join(root, "state"), Root: root, UIDMin: 20_000, UIDMax: 20_020,
	}
	if err := os.Mkdir(cfg.HomesDir, 0o700); err != nil {
		t.Fatal(err)
	}
	manager, err := New(identities, supervisor, cfg, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	workspace := cursorstore.Workspace{ID: "ws-project", Name: "Project", Path: workspacePath}
	projects := []cursorstore.Workspace{workspace}
	lifecycle, err := NewProjectLifecycle(ProjectLifecycleConfig{
		Context: ctx, Manager: manager, Workspaces: func() []cursorstore.Workspace { return projects },
	})
	if err != nil {
		t.Fatal(err)
	}
	return projectFixture{
		ctx: ctx, identities: identities, manager: manager, supervisor: supervisor,
		lifecycle: lifecycle, workspace: workspace, projects: projects,
	}
}

func awaitProjectReady(t *testing.T, fixture projectFixture) {
	t.Helper()
	ready := make(chan struct{}, 2)
	fixture.identities.Subscribe(func(change identity.Change) {
		if len(change.ProjectIDs) != 0 && change.ProjectIDs[0] == fixture.workspace.ID {
			settings, ok := fixture.identities.ProjectSettings(fixture.workspace.ID)
			if ok && settings.Provisioning == identity.ProjectProvisioningReady {
				ready <- struct{}{}
			}
		}
	})
	if err := fixture.lifecycle.Created(fixture.ctx, fixture.workspace); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ready:
	case <-time.After(time.Second):
		settings, _ := fixture.identities.ProjectSettings(fixture.workspace.ID)
		t.Fatalf("project provisioning did not reach ready: %+v", settings)
	}
}

func TestProjectACLSync_deleteRemovesMembershipACLAndGroupInOrder(t *testing.T) {
	fixture := newProjectFixture(t, false)
	awaitProjectReady(t, fixture)
	group, ok := fixture.identities.AccountGroup(identity.ProjectAccountGroup, fixture.workspace.ID)
	if !ok {
		t.Fatal("project group missing before delete")
	}
	file := filepath.Join(fixture.workspace.Path, "kept.txt")
	if err := os.WriteFile(file, []byte("project data"), 0o664); err != nil {
		t.Fatal(err)
	}
	before := len(fixture.supervisor.Calls())

	if err := fixture.lifecycle.Deleted(fixture.ctx, fixture.workspace); err != nil {
		t.Fatal(err)
	}

	calls := fixture.supervisor.Calls()[before:]
	if got, want := operationNames(calls), []privproto.Op{
		privproto.OpSetGroupMembers, privproto.OpApplyACL, privproto.OpDeleteGroup,
	}; !reflect.DeepEqual(got, want) {
		t.Fatalf("delete operations = %v, want %v", got, want)
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != "project data" {
		t.Fatalf("project content after delete = %q, %v; want retained", data, err)
	}
	var acl privproto.ApplyACLArgs
	if err := json.Unmarshal(calls[1].Args, &acl); err != nil {
		t.Fatal(err)
	}
	for _, entry := range acl.Entries {
		if entry.Kind == privproto.ACLGroup && entry.ID != nil {
			t.Fatalf("deleted project ACL still names group id %d", *entry.ID)
		}
	}
	if err := fixture.identities.DeleteProject(fixture.workspace.ID); err != nil {
		t.Fatal(err)
	}
	fixture.projects = nil
	beforeReplay := len(fixture.supervisor.Calls())
	if err := fixture.manager.Startup(fixture.ctx); err != nil {
		t.Fatal(err)
	}
	if err := fixture.lifecycle.Startup(fixture.ctx); err != nil {
		t.Fatal(err)
	}
	for _, call := range fixture.supervisor.Calls()[beforeReplay:] {
		if call.Op != privproto.OpEnsureGroup {
			continue
		}
		var args privproto.EnsureGroupArgs
		if err := json.Unmarshal(call.Args, &args); err != nil {
			t.Fatal(err)
		}
		if args.Name == group.Name {
			t.Fatal("startup recreated a deleted project group")
		}
	}
}

func TestProjectACLSync_startupReplayReappliesProjectACLs(t *testing.T) {
	fixture := newProjectFixture(t, false)
	awaitProjectReady(t, fixture)
	before := len(fixture.supervisor.Calls())

	if err := fixture.lifecycle.Startup(fixture.ctx); err != nil {
		t.Fatal(err)
	}

	calls := fixture.supervisor.Calls()[before:]
	projectGroup, ok := fixture.identities.AccountGroup(identity.ProjectAccountGroup, fixture.workspace.ID)
	if !ok {
		t.Fatal("project group missing after startup replay")
	}
	groupCall, membersCall, projectACL := -1, -1, -1
	readACLs := 0
	for index, call := range calls {
		switch call.Op {
		case privproto.OpEnsureGroup:
			var args privproto.EnsureGroupArgs
			if err := json.Unmarshal(call.Args, &args); err != nil {
				t.Fatal(err)
			}
			if args.Name == projectGroup.Name {
				groupCall = index
			}
		case privproto.OpSetGroupMembers:
			var args privproto.SetGroupMembersArgs
			if err := json.Unmarshal(call.Args, &args); err != nil {
				t.Fatal(err)
			}
			if args.Group == projectGroup.Name {
				membersCall = index
			}
		case privproto.OpApplyACL:
			var args privproto.ApplyACLArgs
			if err := json.Unmarshal(call.Args, &args); err != nil {
				t.Fatal(err)
			}
			if args.Path == fixture.workspace.Path {
				projectACL = index
			}
			if args.Path == filepath.Join(fixture.manager.homesDir, "omo-u-"+nameHash("owner"), ".omo", "agent", "sessions") ||
				args.Path == filepath.Join(fixture.manager.homesDir, "omo-u-"+nameHash("owner"), ".omo", "agent", "projects") {
				readACLs++
			}
		}
	}
	if groupCall < 0 || membersCall <= groupCall || projectACL <= membersCall || readACLs != 2 {
		t.Fatalf("startup replay order = group %d, members %d, project ACL %d, session/project ACLs %d", groupCall, membersCall, projectACL, readACLs)
	}
}
