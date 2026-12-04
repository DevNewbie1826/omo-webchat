package accounts

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/cursorstore"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

func TestProjectACLSync_createsOrAdoptsWithOrderedProvisioningOperations(t *testing.T) {
	for _, adopted := range []bool{false, true} {
		t.Run(map[bool]string{false: "create", true: "adopt"}[adopted], func(t *testing.T) {
			fixture := newProjectFixture(t, adopted)
			awaitProjectReady(t, fixture)
			group, ok := fixture.identities.AccountGroup(identity.ProjectAccountGroup, fixture.workspace.ID)
			if !ok {
				t.Fatal("project group was not persisted")
			}
			calls := fixture.supervisor.Calls()
			groupCall, membersCall, aclCall := -1, -1, -1
			var acl privproto.ApplyACLArgs
			for index, call := range calls {
				switch call.Op {
				case privproto.OpEnsureGroup:
					var args privproto.EnsureGroupArgs
					if err := json.Unmarshal(call.Args, &args); err != nil {
						t.Fatal(err)
					}
					if args.Name == group.Name {
						groupCall = index
					}
				case privproto.OpSetGroupMembers:
					var args privproto.SetGroupMembersArgs
					if err := json.Unmarshal(call.Args, &args); err != nil {
						t.Fatal(err)
					}
					if args.Group == group.Name {
						membersCall = index
						if len(args.Usernames) != 1 {
							t.Fatalf("project group membership = %+v", args)
						}
					}
				case privproto.OpApplyACL:
					var args privproto.ApplyACLArgs
					if err := json.Unmarshal(call.Args, &args); err != nil {
						t.Fatal(err)
					}
					if args.Path == fixture.workspace.Path {
						aclCall, acl = index, args
					}
				}
			}
			if groupCall < 0 || membersCall <= groupCall || aclCall <= membersCall {
				t.Fatalf("project operation order = ensure group %d, set members %d, apply ACL %d", groupCall, membersCall, aclCall)
			}
			if acl.Path != fixture.workspace.Path || !acl.Default || !acl.Recursive {
				t.Fatalf("project ACL request = %+v", acl)
			}
			groupEntry, serverEntry, maskEntry, otherEntry := false, false, false, false
			for _, entry := range acl.Entries {
				switch {
				case entry.Kind == privproto.ACLGroup && entry.ID != nil && *entry.ID == group.GID && entry.Perms == "rwx":
					groupEntry = true
				case entry.Kind == privproto.ACLUser && entry.ID != nil && *entry.ID == os.Getuid() && entry.Perms == "rwx":
					serverEntry = true
				case entry.Kind == privproto.ACLMask && entry.Perms == "rwx":
					maskEntry = true
				case entry.Kind == privproto.ACLOther && entry.Perms == "---":
					otherEntry = true
				}
			}
			if !groupEntry || !serverEntry || !maskEntry || !otherEntry {
				t.Fatalf("project ACL entries = %+v", acl.Entries)
			}
			if info, err := os.Stat(fixture.workspace.Path); err != nil || !info.IsDir() {
				t.Fatalf("provisioned project folder = %v, %v", info, err)
			}
			settings, ok := fixture.identities.ProjectSettings(fixture.workspace.ID)
			if !ok || settings.Provisioning != identity.ProjectProvisioningReady {
				t.Fatalf("project settings = %+v, %v; want ready", settings, ok)
			}
		})
	}
}

func TestProjectACLSync_rejectsNestedAndSymlinkedPathsBeforeSupervisorCalls(t *testing.T) {
	for _, scenario := range []string{"nested", "symlink"} {
		t.Run(scenario, func(t *testing.T) {
			fixture := newProjectFixture(t, false)
			if scenario == "nested" {
				parent := fixture.workspace.Path
				if err := os.Mkdir(parent, 0o755); err != nil {
					t.Fatal(err)
				}
				fixture.workspace.Path = filepath.Join(parent, "nested")
				fixture.projects = []cursorstore.Workspace{
					fixture.workspace, {ID: "ws-parent", Path: parent},
				}
			} else {
				parent := filepath.Join(filepath.Dir(fixture.workspace.Path), "parent")
				if err := os.Mkdir(parent, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(parent, fixture.workspace.Path); err != nil {
					t.Fatal(err)
				}
			}
			_, err := fixture.manager.SyncProject(fixture.ctx, fixture.workspace, fixture.projects)
			if !errors.Is(err, ErrProjectPathOverlap) || len(fixture.supervisor.Calls()) != 0 {
				t.Fatalf("sync error = %v, supervisor calls = %v; want path overlap with no helper calls", err, operationNames(fixture.supervisor.Calls()))
			}
		})
	}
}
