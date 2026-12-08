package accounts

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/privhelper"
	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

func TestProvision_returnsDisabledWhenDisableWinsDuringEnsureUser(t *testing.T) {
	identities := openIdentityStore(t)
	putUser(t, identities, "u-editor")
	fake := privhelper.NewFake()
	entered := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseEnsureUser := func() { releaseOnce.Do(func() { close(release) }) }
	defer releaseEnsureUser()
	supervisor := &ensureUserBarrier{Client: fake, entered: entered, release: release}
	manager, err := New(identities, supervisor, accountConfig(20_000, 20_010), slog.Default())
	if err != nil {
		t.Fatal(err)
	}

	type result struct {
		account identity.Account
		err     error
	}
	provisioned := make(chan result, 1)
	go func() {
		account, err := manager.Provision(context.Background(), "u-editor")
		provisioned <- result{account: account, err: err}
	}()

	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("Provision did not reach ensure-user")
	}
	if err := identities.PutUser(identity.User{ID: "u-editor", Disabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := manager.Disable(context.Background(), "u-editor", "0123456789abcdef0123456789abcdef"); err != nil {
		t.Fatal(err)
	}
	releaseEnsureUser()

	got := <-provisioned
	if !errors.Is(got.err, ErrDisabled) || got.account != (identity.Account{}) {
		t.Fatalf("Provision result = (%+v, %v), want empty account and ErrDisabled", got.account, got.err)
	}
	account, ok := identities.Account("u-editor")
	if !ok || !account.Locked || account.Provisioned {
		t.Fatalf("stored account after racing disable = %+v, %v; want locked and unprovisioned", account, ok)
	}
	if got, want := operationNames(fake.Calls()), []privproto.Op{
		privproto.OpEnsureGroup,
		privproto.OpEnsureUser,
		privproto.OpMkdirAs,
		privproto.OpMkdirAs,
		privproto.OpWriteFileAs,
		privproto.OpLockUser,
		privproto.OpKillUserProcesses,
	}; !reflect.DeepEqual(got, want) {
		t.Fatalf("supervisor operations = %v, want %v", got, want)
	}
}

func TestProvision_logsCapacityWhileEditorGrantPersists(t *testing.T) {
	identities := openIdentityStore(t)
	putUser(t, identities, "u-capacity-holder")
	putUser(t, identities, "u-editor")
	if err := identities.PutGrant(identity.Grant{
		ProjectID: "project-a", Principal: "user:u-editor", Role: identity.RoleEditor,
	}); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	manager, err := New(identities, privhelper.NewFake(), accountConfig(20_000, 20_000), logger)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Provision(context.Background(), "u-capacity-holder"); err != nil {
		t.Fatal(err)
	}

	if _, err := manager.Provision(context.Background(), "u-editor"); !errors.Is(err, ErrCapacity) {
		t.Fatalf("Provision error = %v, want ErrCapacity", err)
	}
	grant, ok := identities.Grant("project-a", "user:u-editor")
	if !ok || grant.Role != identity.RoleEditor {
		t.Fatalf("editor grant after capacity error = %+v, %v", grant, ok)
	}
	if output := logs.String(); !strings.Contains(output, "account provisioning capacity exhausted") ||
		!strings.Contains(output, "user_id=u-editor") || !strings.Contains(output, "uid_min=20000") ||
		!strings.Contains(output, "uid_max=20000") {
		t.Fatalf("capacity log = %q; want clear event, user ID, and exhausted range", output)
	}
}

func TestProvision_refusesLockedAndDeletedReservations(t *testing.T) {
	identities := openIdentityStore(t)
	putUser(t, identities, "u-locked")
	putUser(t, identities, "u-deleted")
	idRange, err := identity.NewUIDRange(20_000, 20_010)
	if err != nil {
		t.Fatal(err)
	}
	for _, userID := range []string{"u-locked", "u-deleted"} {
		if _, err := identities.ReserveAccount(identity.AccountAllocation{
			UserID: userID, Username: "omo-u-" + nameHash(userID), Home: "/home/omo/omo-u-" + nameHash(userID),
		}, idRange); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := identities.SetAccountLocked("u-locked", true); err != nil {
		t.Fatal(err)
	}
	if err := identities.MarkAccountDeleted("u-deleted"); err != nil {
		t.Fatal(err)
	}
	fake := privhelper.NewFake()
	manager, err := New(identities, fake, accountConfig(20_000, 20_010), slog.Default())
	if err != nil {
		t.Fatal(err)
	}

	if _, err := manager.Provision(context.Background(), "u-locked"); !errors.Is(err, ErrDisabled) {
		t.Fatalf("locked account Provision error = %v, want ErrDisabled", err)
	}
	if _, err := manager.Provision(context.Background(), "u-deleted"); !errors.Is(err, identity.ErrAccountDeleted) {
		t.Fatalf("deleted account Provision error = %v, want identity.ErrAccountDeleted", err)
	}
	if calls := fake.Calls(); len(calls) != 0 {
		t.Fatalf("Provision called supervisor for locked/deleted reservations: %v", operationNames(calls))
	}
}

func TestStartup_doesNotRewriteProvisionedUserSettings(t *testing.T) {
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
	if err := manager.Startup(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, call := range supervisor.Calls() {
		if call.Op == privproto.OpWriteFileAs {
			t.Fatal("startup rewrote settings for a provisioned user")
		}
	}
}

type ensureUserBarrier struct {
	privhelper.Client
	entered chan struct{}
	release <-chan struct{}
	once    sync.Once
}

func (s *ensureUserBarrier) EnsureUser(ctx context.Context, args privproto.EnsureUserArgs) error {
	s.once.Do(func() { close(s.entered) })
	select {
	case <-s.release:
		return s.Client.EnsureUser(ctx, args)
	case <-ctx.Done():
		return ctx.Err()
	}
}
