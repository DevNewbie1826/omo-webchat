package accounts

import (
	"context"
	"encoding/base64"
	"errors"
	"log/slog"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/privhelper"
	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

func TestLazyProvisionCreatesAccountAndComposesSettingsInOrder(t *testing.T) {
	identities := openIdentityStore(t)
	putUser(t, identities, "u-editor")
	supervisor := privhelper.NewFake()
	manager := newManager(t, identities, supervisor)

	account, err := manager.Provision(context.Background(), "u-editor")
	if err != nil {
		t.Fatal(err)
	}

	wantName := "omo-u-" + nameHash("u-editor")
	if account.Username != wantName || account.Home != filepath.Join("/home/omo", wantName) ||
		account.UID != 20_000 || account.GID != 20_000 || !account.Provisioned {
		t.Fatalf("provisioned account = %+v", account)
	}
	calls := supervisor.Calls()
	if got, want := operationNames(calls), []privproto.Op{
		privproto.OpEnsureGroup,
		privproto.OpEnsureUser,
		privproto.OpMkdirAs,
		privproto.OpMkdirAs,
		privproto.OpWriteFileAs,
		privproto.OpListDirAs,
		privproto.OpMkdirAs,
		privproto.OpListDirAs,
		privproto.OpMkdirAs,
		privproto.OpListDirAs,
		privproto.OpWriteFileAs,
		privproto.OpWriteFileAs,
	}; !reflect.DeepEqual(got, want) {
		t.Fatalf("provisioning calls = %v, want %v", got, want)
	}
	var group privproto.EnsureGroupArgs
	decodeCall(t, calls[0], &group)
	if group.Name != wantName || group.GID != account.GID {
		t.Fatalf("private group = %+v", group)
	}
	var user privproto.EnsureUserArgs
	decodeCall(t, calls[1], &user)
	if user.Username != account.Username || user.UID != account.UID || user.GID != account.GID || user.Home != account.Home {
		t.Fatalf("ensured user = %+v", user)
	}
	var settings privproto.WriteFileAsArgs
	decodeCall(t, calls[4], &settings)
	content, err := base64.StdEncoding.DecodeString(settings.ContentBase64)
	if err != nil {
		t.Fatal(err)
	}
	if settings.Path != filepath.Join(account.Home, ".omo", "agent", "settings.json") ||
		string(content) != `{"skills":[]}` || settings.Mode != 0o600 {
		t.Fatalf("agent settings write = %+v with content %s", settings, content)
	}
	decodeCall(t, calls[10], &settings)
	content, err = base64.StdEncoding.DecodeString(settings.ContentBase64)
	if err != nil {
		t.Fatal(err)
	}
	if settings.Path != filepath.Join(account.Home, ".omo", "agent", "settings.json") ||
		string(content) != `{"extensions":[],"skills":[],"webchatManaged":{"extensions":[],"skills":[]}}` {
		t.Fatalf("composed settings write = %+v with content %s", settings, content)
	}
	var models privproto.WriteFileAsArgs
	decodeCall(t, calls[11], &models)
	modelsContent, err := base64.StdEncoding.DecodeString(models.ContentBase64)
	if err != nil {
		t.Fatal(err)
	}
	if models.Path != filepath.Join(account.Home, ".omo", "agent", "models.json") || string(modelsContent) != "{}" {
		t.Fatalf("preserved model settings write = %+v with content %s", models, modelsContent)
	}
}

func TestLazyProvision_returnsProvisioningErrorWhenEnsureUserFails(t *testing.T) {
	identities := openIdentityStore(t)
	putUser(t, identities, "u-editor")
	supervisor := privhelper.NewFake()
	supervisor.Fail(privproto.OpEnsureUser, errors.New("uid collision"))
	manager := newManager(t, identities, supervisor)

	_, err := manager.Provision(context.Background(), "u-editor")
	if !errors.Is(err, ErrProvisioning) {
		t.Fatalf("Provision error = %v, want ErrProvisioning", err)
	}
	account, ok := identities.Account("u-editor")
	if !ok || account.Provisioned {
		t.Fatalf("failed provisioning state = %+v, %v; want reserved but unprovisioned", account, ok)
	}
	if got := operationNames(supervisor.Calls()); !reflect.DeepEqual(got, []privproto.Op{
		privproto.OpEnsureGroup,
		privproto.OpEnsureUser,
	}) {
		t.Fatalf("failure calls = %v", got)
	}
}

func TestProvision_returnsCapacityErrorWhenUIDRangeIsExhausted(t *testing.T) {
	identities := openIdentityStore(t)
	putUser(t, identities, "u-first")
	putUser(t, identities, "u-second")
	supervisor := privhelper.NewFake()
	manager, err := New(identities, supervisor, accountConfig(20_000, 20_000), slog.Default())
	if err != nil {
		t.Fatal(err)
	}

	if _, err := manager.Provision(context.Background(), "u-first"); err != nil {
		t.Fatal(err)
	}
	calls := len(supervisor.Calls())
	if _, err := manager.Provision(context.Background(), "u-second"); !errors.Is(err, ErrCapacity) {
		t.Fatalf("second Provision error = %v, want ErrCapacity", err)
	}
	if got := len(supervisor.Calls()); got != calls {
		t.Fatalf("supervisor calls after exhausted allocation = %d, want %d", got, calls)
	}
}
