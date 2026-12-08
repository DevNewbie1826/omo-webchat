package api

import (
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/accounts"
	"github.com/DevNewbie1826/omo-webchat/internal/config"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/privhelper"
	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

type accountHookFixture struct {
	hook       accountManagerHook
	identities *identity.Store
	supervisor *privhelper.Fake
	account    identity.Account
}

func newAccountHookFixture(t *testing.T) accountHookFixture {
	t.Helper()
	dir := t.TempDir()
	identities, err := identity.Open(filepath.Join(dir, "identity-v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := identities.PutUser(identity.User{ID: "u1", Email: "u1@example.com"}); err != nil {
		t.Fatal(err)
	}
	uidRange, err := identity.NewUIDRange(20000, 59999)
	if err != nil {
		t.Fatal(err)
	}
	account, err := identities.ReserveAccount(identity.AccountAllocation{
		UserID: "u1", Username: "omo-u-aaaaaaaaaa", Home: filepath.Join(dir, "home", "omo-u-aaaaaaaaaa"),
	}, uidRange)
	if err != nil {
		t.Fatal(err)
	}
	supervisor := privhelper.NewFake()
	manager, err := accounts.New(identities, supervisor, &config.Config{
		MultiUser: true, HomesDir: filepath.Join(dir, "home"), StateDir: dir, Root: dir, UIDMin: 20000, UIDMax: 59999,
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	return accountHookFixture{
		hook: accountManagerHook{manager: manager, identities: identities}, identities: identities,
		supervisor: supervisor, account: account,
	}
}

func (f accountHookFixture) supervisorOps() []privproto.Op {
	ops := make([]privproto.Op, 0)
	for _, call := range f.supervisor.Calls() {
		ops = append(ops, call.Op)
	}
	return ops
}

func TestAccountHookLocksAnUnprovisionedAccountWithoutTheSupervisor(t *testing.T) {
	f := newAccountHookFixture(t)
	if err := f.hook.DisableUser(t.Context(), "u1"); err != nil {
		t.Fatal(err)
	}
	account, ok := f.identities.Account("u1")
	if !ok || !account.Locked {
		t.Fatalf("account after disable = %+v, exists %v, want locked", account, ok)
	}
	if ops := f.supervisorOps(); len(ops) != 0 {
		t.Fatalf("supervisor calls for an unprovisioned account = %v, want none", ops)
	}
	if err := f.hook.EnableUser(t.Context(), "u1"); err != nil {
		t.Fatal(err)
	}
	account, _ = f.identities.Account("u1")
	if account.Locked {
		t.Fatalf("account after enable = %+v, want unlocked", account)
	}
	if ops := f.supervisorOps(); len(ops) != 0 {
		t.Fatalf("supervisor calls for an unprovisioned account = %v, want none", ops)
	}
	if err := f.hook.EnableUser(t.Context(), "missing"); err != nil {
		t.Fatalf("enable without an account = %v, want nil", err)
	}
}

func TestAccountHookLocksAndUnlocksAProvisionedAccount(t *testing.T) {
	f := newAccountHookFixture(t)
	if _, err := f.identities.MarkAccountProvisioned(f.account); err != nil {
		t.Fatal(err)
	}
	if err := f.hook.DisableUser(t.Context(), "u1"); err != nil {
		t.Fatal(err)
	}
	want := []privproto.Op{privproto.OpLockUser, privproto.OpKillUserProcesses}
	ops := f.supervisorOps()
	if len(ops) != len(want) || ops[0] != want[0] || ops[1] != want[1] {
		t.Fatalf("supervisor calls on disable = %v, want %v", ops, want)
	}
	if err := f.hook.EnableUser(t.Context(), "u1"); err != nil {
		t.Fatal(err)
	}
	ops = f.supervisorOps()
	if ops[len(ops)-1] != privproto.OpUnlockUser {
		t.Fatalf("supervisor calls on enable = %v, want a final unlock", ops)
	}
	if err := f.hook.DeleteUser(t.Context(), "u1"); err != nil {
		t.Fatal(err)
	}
	ops = f.supervisorOps()
	if ops[len(ops)-1] != privproto.OpDeleteUser {
		t.Fatalf("supervisor calls on delete = %v, want a final delete", ops)
	}
	if _, ok := f.identities.Account("u1"); ok {
		t.Fatal("account still visible after delete")
	}
}
