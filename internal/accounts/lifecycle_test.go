package accounts

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/privhelper"
	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

func TestDisable_persistsLockedStateWhenSupervisorLockFails(t *testing.T) {
	identities := openIdentityStore(t)
	putUser(t, identities, "u-editor")
	supervisor := privhelper.NewFake()
	manager := newManager(t, identities, supervisor)
	if _, err := manager.Provision(context.Background(), "u-editor"); err != nil {
		t.Fatal(err)
	}
	supervisor.Fail(privproto.OpLockUser, errors.New("supervisor unavailable"))

	if err := manager.Disable(context.Background(), "u-editor", ""); err == nil {
		t.Fatal("Disable succeeded after lock-user failed")
	}
	account, ok := identities.Account("u-editor")
	if !ok || !account.Locked {
		t.Fatalf("account after failed lock-user = %+v, %v; want persisted locked state", account, ok)
	}
}

func TestLifecycle_skipsOSOperationsForUnprovisionedUsers(t *testing.T) {
	identities := openIdentityStore(t)
	putUser(t, identities, "u-never-provisioned")
	supervisor := privhelper.NewFake()
	manager := newManager(t, identities, supervisor)

	errs := []error{
		manager.Disable(context.Background(), "u-never-provisioned", ""),
		manager.Enable(context.Background(), "u-never-provisioned"),
		manager.Delete(context.Background(), "u-never-provisioned", ""),
	}
	for _, err := range errs {
		if err != nil {
			t.Fatalf("lifecycle operation error = %v, want no-op for an unprovisioned user", err)
		}
	}
	if calls := supervisor.Calls(); len(calls) != 0 {
		t.Fatalf("lifecycle operations called supervisor for an absent OS account: %v", operationNames(calls))
	}
}

func TestDisable_locksKillsAndStopsTheUsersEngine(t *testing.T) {
	identities := openIdentityStore(t)
	putUser(t, identities, "u-editor")
	supervisor := privhelper.NewFake()
	manager := newManager(t, identities, supervisor)
	account, err := manager.Provision(context.Background(), "u-editor")
	if err != nil {
		t.Fatal(err)
	}
	supervisorCalls := len(supervisor.Calls())
	const engineID = "0123456789abcdef0123456789abcdef"

	if err := manager.Disable(context.Background(), "u-editor", engineID); err != nil {
		t.Fatal(err)
	}
	calls := supervisor.Calls()[supervisorCalls:]
	if got, want := operationNames(calls), []privproto.Op{
		privproto.OpLockUser,
		privproto.OpKillUserProcesses,
		privproto.OpStopEngine,
	}; !reflect.DeepEqual(got, want) {
		t.Fatalf("disable calls = %v, want %v", got, want)
	}
	var stopArgs privproto.StopEngineArgs
	decodeCall(t, calls[2], &stopArgs)
	if stopArgs.EngineID != engineID {
		t.Fatalf("stopped engine ID = %q, want %q", stopArgs.EngineID, engineID)
	}
	stored, ok := identities.Account("u-editor")
	if !ok || !stored.Locked || stored.UID != account.UID {
		t.Fatalf("disabled account = %+v, %v", stored, ok)
	}
}

func TestEnable_unlocksThePersistedUserAccount(t *testing.T) {
	identities := openIdentityStore(t)
	putUser(t, identities, "u-editor")
	supervisor := privhelper.NewFake()
	manager := newManager(t, identities, supervisor)
	if _, err := manager.Provision(context.Background(), "u-editor"); err != nil {
		t.Fatal(err)
	}
	if err := manager.Disable(context.Background(), "u-editor", ""); err != nil {
		t.Fatal(err)
	}
	supervisorCalls := len(supervisor.Calls())

	if err := manager.Enable(context.Background(), "u-editor"); err != nil {
		t.Fatal(err)
	}
	calls := supervisor.Calls()[supervisorCalls:]
	if got := operationNames(calls); !reflect.DeepEqual(got, []privproto.Op{privproto.OpUnlockUser}) {
		t.Fatalf("enable calls = %v", got)
	}
	account, ok := identities.Account("u-editor")
	if !ok || account.Locked {
		t.Fatalf("enabled account = %+v, %v", account, ok)
	}
}

func TestDelete_stopsKillsAndRemovesTheUserHome(t *testing.T) {
	identities := openIdentityStore(t)
	putUser(t, identities, "u-editor")
	supervisor := privhelper.NewFake()
	manager := newManager(t, identities, supervisor)
	if _, err := manager.Provision(context.Background(), "u-editor"); err != nil {
		t.Fatal(err)
	}
	supervisorCalls := len(supervisor.Calls())

	if err := manager.Delete(context.Background(), "u-editor", "0123456789abcdef0123456789abcdef"); err != nil {
		t.Fatal(err)
	}
	calls := supervisor.Calls()[supervisorCalls:]
	if got, want := operationNames(calls), []privproto.Op{
		privproto.OpStopEngine,
		privproto.OpKillUserProcesses,
		privproto.OpDeleteUser,
	}; !reflect.DeepEqual(got, want) {
		t.Fatalf("delete calls = %v, want %v", got, want)
	}
	var deleteArgs privproto.DeleteUserArgs
	decodeCall(t, calls[2], &deleteArgs)
	if !deleteArgs.RemoveHome {
		t.Fatal("delete-user did not request home removal")
	}
	if _, ok := identities.Account("u-editor"); ok {
		t.Fatal("deleted account remained visible")
	}
}
