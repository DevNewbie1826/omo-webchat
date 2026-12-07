package accounts

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/config"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/privhelper"
	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

func TestLazyProvision_doesNotCreateAccountsForFollowers(t *testing.T) {
	identities := openIdentityStore(t)
	putUser(t, identities, "u-follower")
	if err := identities.PutGrant(identity.Grant{ProjectID: "p", Principal: "user:u-follower", Role: identity.RoleFollower}); err != nil {
		t.Fatal(err)
	}
	supervisor := privhelper.NewFake()
	manager := newManager(t, identities, supervisor)

	if err := manager.Startup(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, ok := identities.Account("u-follower"); ok {
		t.Fatal("startup provisioned an account for a follower")
	}
	probes := 0
	for _, operation := range operationNames(supervisor.Calls()) {
		switch operation {
		case privproto.OpProbeACL:
			probes++
		case privproto.OpApplyACL:
		default:
			t.Fatalf("startup made unexpected supervisor operation %q", operation)
		}
	}
	if probes != 3 {
		t.Fatalf("startup ACL probes = %d, want 3", probes)
	}
}

func TestAccountsRematerialize_reusesStableIDsAndAllocatorNeverReusesThem(t *testing.T) {
	path := filepath.Join(t.TempDir(), "identity-v1.json")
	identities, err := identity.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	putUser(t, identities, "u-first")
	supervisor := privhelper.NewFake()
	manager := newManager(t, identities, supervisor)
	first, err := manager.Provision(context.Background(), "u-first")
	if err != nil {
		t.Fatal(err)
	}
	projectGroup, err := manager.EnsureProjectGroup(context.Background(), "project-a")
	if err != nil {
		t.Fatal(err)
	}
	teamGroup, err := manager.EnsureTeamGroup(context.Background(), "team-a")
	if err != nil {
		t.Fatal(err)
	}
	if projectGroup.Name != "omo-p-"+nameHash("project-a") || teamGroup.Name != "omo-t-"+nameHash("team-a") ||
		teamGroup.GID <= projectGroup.GID {
		t.Fatalf("project/team groups = %+v / %+v", projectGroup, teamGroup)
	}

	reopened, err := identity.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	putUser(t, reopened, "u-second")
	restartedSupervisor := privhelper.NewFake()
	restarted := newManager(t, reopened, restartedSupervisor)
	if err := restarted.Startup(context.Background()); err != nil {
		t.Fatal(err)
	}
	startupCalls := restartedSupervisor.Calls()
	if len(startupCalls) < 7 {
		t.Fatalf("startup calls = %v, want probes, groups and account materialization", operationNames(startupCalls))
	}
	var userArgs privproto.EnsureUserArgs
	decodeCall(t, startupCalls[6], &userArgs)
	if userArgs.Username != first.Username || userArgs.UID != first.UID || userArgs.GID != first.GID {
		t.Fatalf("rematerialized user call = %+v, want stable account %+v", userArgs, first)
	}
	replayed, ok := reopened.Account("u-first")
	if !ok || replayed.UID != first.UID || replayed.GID != first.GID || replayed.Username != first.Username {
		t.Fatalf("rematerialized account = %+v, %v; want original IDs from %+v", replayed, ok, first)
	}
	gotGroup, ok := reopened.AccountGroup(identity.ProjectAccountGroup, "project-a")
	if !ok || gotGroup.GID != projectGroup.GID {
		t.Fatalf("rematerialized project group = %+v, %v; want GID %d", gotGroup, ok, projectGroup.GID)
	}
	second, err := restarted.Provision(context.Background(), "u-second")
	if err != nil {
		t.Fatal(err)
	}
	if second.UID <= teamGroup.GID {
		t.Fatalf("second account UID = %d, want above allocated group GID %d", second.UID, teamGroup.GID)
	}
	var rematerializedGroup privproto.EnsureGroupArgs
	calls := restartedSupervisor.Calls()
	if len(calls) < 5 {
		t.Fatalf("startup calls = %v, want ACL probes and rematerialized groups/users", operationNames(calls))
	}
	decodeCall(t, calls[3], &rematerializedGroup)
	if rematerializedGroup.Name != projectGroup.Name || rematerializedGroup.GID != projectGroup.GID {
		t.Fatalf("startup group call = %+v, want stable project group %+v", rematerializedGroup, projectGroup)
	}
}

func TestStartup_rejectsACLProbeFailureBeforeRematerializing(t *testing.T) {
	identities := openIdentityStore(t)
	putUser(t, identities, "u-editor")
	supervisor := privhelper.NewFake()
	manager := newManager(t, identities, supervisor)
	if err := supervisor.SetResult(privproto.OpProbeACL, privproto.ProbeACLResult{Supported: false, Detail: "unsupported"}); err != nil {
		t.Fatal(err)
	}

	err := manager.Startup(context.Background())
	if err == nil || !strings.Contains(err.Error(), "ACL") {
		t.Fatalf("Startup error = %v, want an ACL error", err)
	}
	if got := operationNames(supervisor.Calls()); !reflect.DeepEqual(got, []privproto.Op{privproto.OpProbeACL}) {
		t.Fatalf("calls after failed ACL probe = %v", got)
	}
}

func TestAccountsRematerialize_rejectsPersistedIDCollision(t *testing.T) {
	path := filepath.Join(t.TempDir(), "identity-v1.json")
	identities, err := identity.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	putUser(t, identities, "u-editor")
	if _, err := newManager(t, identities, privhelper.NewFake()).Provision(context.Background(), "u-editor"); err != nil {
		t.Fatal(err)
	}
	reopened, err := identity.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	supervisor := privhelper.NewFake()
	manager := newManager(t, reopened, supervisor)
	supervisor.Fail(privproto.OpEnsureUser, &privhelper.RemoteError{
		Code: privproto.CodeRejected, Message: "uid 20000 already belongs to another name",
	})

	err = manager.Startup(context.Background())
	if !errors.Is(err, ErrCollision) || !strings.Contains(err.Error(), "another name") {
		t.Fatalf("Startup error = %v, want a clear persisted-ID collision", err)
	}
}

func TestAccountsRematerialize_relocksDisabledUsers(t *testing.T) {
	path := filepath.Join(t.TempDir(), "identity-v1.json")
	identities, err := identity.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	putUser(t, identities, "u-disabled")
	provisioner := newManager(t, identities, privhelper.NewFake())
	if _, err := provisioner.Provision(context.Background(), "u-disabled"); err != nil {
		t.Fatal(err)
	}
	if err := identities.PutUser(identity.User{ID: "u-disabled", Disabled: true}); err != nil {
		t.Fatal(err)
	}

	reopened, err := identity.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	supervisor := privhelper.NewFake()
	manager := newManager(t, reopened, supervisor)
	if err := manager.Startup(context.Background()); err != nil {
		t.Fatal(err)
	}
	calls := supervisor.Calls()
	if len(calls) == 0 {
		t.Fatal("startup made no supervisor calls")
	}
	var lockCall *privhelper.Call
	for index := range calls {
		if calls[index].Op == privproto.OpLockUser {
			lockCall = &calls[index]
		}
	}
	if lockCall == nil {
		t.Fatalf("startup calls = %v, want lock-user", operationNames(calls))
	}
	var lockArgs privproto.UserArgs
	decodeCall(t, *lockCall, &lockArgs)
	account, ok := reopened.Account("u-disabled")
	if !ok || !account.Locked || lockArgs.Username != account.Username {
		t.Fatalf("rematerialized locked account = %+v, %v; lock call = %+v", account, ok, lockArgs)
	}
}

func TestNew_rejectsInvalidMultiUserConfiguration(t *testing.T) {
	store := openIdentityStore(t)
	if _, err := New(store, privhelper.NewFake(), &config.Config{
		MultiUser: true, HomesDir: "/home/omo", StateDir: "/state", Root: "/root",
		UIDMin: 20_001, UIDMax: 20_000,
	}, slog.Default()); !errors.Is(err, ErrConfig) {
		t.Fatalf("New error = %v, want ErrConfig", err)
	}
}

func openIdentityStore(t *testing.T) *identity.Store {
	t.Helper()
	store, err := identity.Open(filepath.Join(t.TempDir(), "identity-v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func putUser(t *testing.T, store *identity.Store, userID string) {
	t.Helper()
	if err := store.PutUser(identity.User{ID: userID}); err != nil {
		t.Fatal(err)
	}
}

func newManager(t *testing.T, store *identity.Store, supervisor *privhelper.Fake) *Manager {
	t.Helper()
	if err := supervisor.SetResult(privproto.OpProbeACL, privproto.ProbeACLResult{Supported: true}); err != nil {
		t.Fatal(err)
	}
	cfg := accountConfig(20_000, 20_010)
	cfg.StateDir = t.TempDir()
	manager, err := New(store, supervisor, cfg, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	return manager
}

func accountConfig(minID, maxID int) *config.Config {
	return &config.Config{
		MultiUser: true,
		HomesDir:  "/home/omo",
		StateDir:  "/var/lib/omo-webchat",
		Root:      "/workspace",
		UIDMin:    minID,
		UIDMax:    maxID,
	}
}

func operationNames(calls []privhelper.Call) []privproto.Op {
	ops := make([]privproto.Op, len(calls))
	for index, call := range calls {
		ops[index] = call.Op
	}
	return ops
}

func decodeCall(t *testing.T, call privhelper.Call, target any) {
	t.Helper()
	if err := json.Unmarshal(call.Args, target); err != nil {
		t.Fatal(err)
	}
}
