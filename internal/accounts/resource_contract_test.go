package accounts

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/privhelper"
	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

func TestResourceACLsGrantOnlyRequiredScopeAccess(t *testing.T) {
	identities := openIdentityStore(t)
	putUser(t, identities, "resource-user")
	if err := identities.PutTeam(identity.Team{
		ID: "t-resource", Name: "Resource Team", OwnerID: "resource-user", Members: map[string]identity.TeamRole{},
	}); err != nil {
		t.Fatal(err)
	}
	supervisor := privhelper.NewFake()
	cfg := accountConfig(20_000, 20_020)
	cfg.StateDir = t.TempDir()
	manager, err := New(identities, supervisor, cfg, testLogger())
	if err != nil {
		t.Fatal(err)
	}
	account, err := manager.Provision(context.Background(), "resource-user")
	if err != nil {
		t.Fatal(err)
	}

	global, err := manager.resourceACLEntries(context.Background(), ResourceRequest{Scope: ScopeGlobal, Kind: "skills"})
	if err != nil {
		t.Fatal(err)
	}
	if !aclEntryHas(global, aclRequirement{kind: privproto.ACLUser, id: &account.UID, perms: "r-x"}) {
		t.Fatalf("global resources lack account read/execute ACL: %+v", global)
	}
	if aclEntryHas(global, aclRequirement{kind: privproto.ACLUser, id: &account.UID, perms: "rwx"}) {
		t.Fatalf("global resources grant account write access: %+v", global)
	}

	group, err := manager.EnsureTeamGroup(context.Background(), "t-resource")
	if err != nil {
		t.Fatal(err)
	}
	teamEntries, err := manager.resourceACLEntries(context.Background(), ResourceRequest{
		Scope: ScopeTeam, ScopeID: "t-resource", Kind: "skills",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !aclEntryHas(teamEntries, aclRequirement{kind: privproto.ACLGroup, id: &group.GID, perms: "r-x"}) {
		t.Fatalf("team resources lack team-group read/execute ACL: %+v", teamEntries)
	}
	if aclEntryHas(teamEntries, aclRequirement{kind: privproto.ACLGroup, id: &group.GID, perms: "rwx"}) {
		t.Fatalf("team resources grant team-group write access: %+v", teamEntries)
	}
}

func TestResourceInstallRejectsNPMOutsidePersonalPluginScope(t *testing.T) {
	identities := openIdentityStore(t)
	supervisor := privhelper.NewFake()
	cfg := accountConfig(20_000, 20_020)
	cfg.StateDir = filepath.Join(t.TempDir(), "state")
	manager, err := New(identities, supervisor, cfg, testLogger())
	if err != nil {
		t.Fatal(err)
	}
	for _, testCase := range []struct {
		name  string
		scope ResourceScope
		kind  string
	}{
		{name: "team", scope: ScopeTeam, kind: "extensions"},
		{name: "global", scope: ScopeGlobal, kind: "extensions"},
		{name: "personal skills", scope: ScopeUser, kind: "skills"},
	} {
		err := manager.InstallResource(context.Background(), "admin", ResourceRequest{
			Scope: testCase.scope, ScopeID: "t-resource", Kind: testCase.kind,
			Source: "npm", Package: "npm:example-package",
		})
		if !errors.Is(err, ErrResourceInvalid) {
			t.Fatalf("npm install in %s scope for %s = %v, want ErrResourceInvalid",
				testCase.name, testCase.scope, err)
		}
	}
	if calls := supervisor.Calls(); len(calls) != 0 {
		t.Fatalf("shared npm requests reached the supervisor: %+v", calls)
	}
}

func TestResourceInstallClonesSSHURLsOnlyForPersonalScope(t *testing.T) {
	identities := openIdentityStore(t)
	putUser(t, identities, "u-git")
	supervisor := privhelper.NewFake()
	manager := newManager(t, identities, supervisor)
	if _, err := manager.Provision(context.Background(), "u-git"); err != nil {
		t.Fatal(err)
	}
	const sshURL = "git@github.com:org/skill.git"

	// Team and global installs clone as the server, which holds no user key.
	for _, scope := range []ResourceScope{ScopeTeam, ScopeGlobal} {
		before := len(supervisor.Calls())
		err := manager.InstallResource(context.Background(), "u-git", ResourceRequest{
			Scope: scope, ScopeID: "t-resource", Kind: "skills", Name: "skill", Source: "git", URL: sshURL,
		})
		if !errors.Is(err, ErrResourceInvalid) || len(supervisor.Calls()) != before {
			t.Fatalf("%s ssh install = %v with %d new supervisor calls, want ErrResourceInvalid and none", scope, err, len(supervisor.Calls())-before)
		}
	}

	// A personal install hands the ssh URL to the clone that runs as the user.
	if err := manager.InstallResource(context.Background(), "u-git", ResourceRequest{
		Scope: ScopeUser, Kind: "skills", Name: "skill", Source: "git", URL: sshURL,
	}); err != nil {
		t.Fatal(err)
	}
	var clone privproto.CloneAsArgs
	for _, call := range supervisor.Calls() {
		if call.Op == privproto.OpCloneAs {
			decodeCall(t, call, &clone)
		}
	}
	if clone.URL != sshURL || !strings.HasSuffix(clone.Dst, "/.omo/agent/skills/skill") {
		t.Fatalf("personal ssh clone = %+v", clone)
	}
}

func TestResourceInstallRejectsUnsafeZipBeforeFilesystemWrite(t *testing.T) {
	identities := openIdentityStore(t)
	supervisor := privhelper.NewFake()
	cfg := accountConfig(20_000, 20_020)
	cfg.StateDir = t.TempDir()
	manager, err := New(identities, supervisor, cfg, testLogger())
	if err != nil {
		t.Fatal(err)
	}
	err = manager.InstallResource(context.Background(), "unprovisioned", ResourceRequest{
		Scope: ScopeUser, Kind: "skills", Name: "evil", Source: "zip",
		Archive: makeZip(t, map[string]string{"../evil/SKILL.md": "# Not safe"}),
	})
	if !errors.Is(err, ErrResourceInvalid) {
		t.Fatalf("unsafe archive install = %v, want ErrResourceInvalid", err)
	}
	if calls := supervisor.Calls(); len(calls) != 0 {
		t.Fatalf("rejected archive reached filesystem operations: %+v", calls)
	}
}

func TestResourceInstallPersonalZipUsesSupervisorExtraction(t *testing.T) {
	identities := openIdentityStore(t)
	putUser(t, identities, "resource-user")
	supervisor := privhelper.NewFake()
	cfg := accountConfig(20_000, 20_020)
	cfg.StateDir = t.TempDir()
	manager, err := New(identities, supervisor, cfg, testLogger())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Provision(context.Background(), "resource-user"); err != nil {
		t.Fatal(err)
	}
	if err := manager.InstallResource(context.Background(), "resource-user", ResourceRequest{
		Scope: ScopeUser, Kind: "skills", Name: "demo", Source: "zip",
		Archive: makeZip(t, map[string]string{"SKILL.md": "# Demo"}),
	}); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, call := range supervisor.Calls() {
		if call.Op == privproto.OpExtractZipAs {
			found = true
		}
	}
	if !found {
		t.Fatal("personal skill upload did not use supervisor extract-zip-as")
	}
}

func TestSettingsComposerNeverCallsProjectTrustRPC(t *testing.T) {
	identities := openIdentityStore(t)
	putUser(t, identities, "resource-user")
	supervisor := privhelper.NewFake()
	cfg := accountConfig(20_000, 20_020)
	cfg.StateDir = t.TempDir()
	manager, err := New(identities, supervisor, cfg, testLogger())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Provision(context.Background(), "resource-user"); err != nil {
		t.Fatal(err)
	}
	before := len(supervisor.Calls())
	if err := manager.ComposeSettings(context.Background(), "resource-user"); err != nil {
		t.Fatal(err)
	}
	for _, call := range supervisor.Calls()[before:] {
		if strings.Contains(string(call.Op), "trust") {
			t.Fatalf("settings composition issued project trust operation %q", call.Op)
		}
	}
}

type aclRequirement struct {
	kind  string
	id    *int
	perms string
}

func aclEntryHas(entries []privproto.ACLEntry, requirement aclRequirement) bool {
	for _, entry := range entries {
		if entry.Kind != requirement.kind || entry.Perms != requirement.perms {
			continue
		}
		if requirement.id == nil && entry.ID == nil ||
			requirement.id != nil && entry.ID != nil && *requirement.id == *entry.ID {
			return true
		}
	}
	return false
}

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}
