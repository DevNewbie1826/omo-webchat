//go:build unix || darwin || linux

package api

import (
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/accounts"
	"github.com/DevNewbie1826/omo-webchat/internal/config"
	"github.com/DevNewbie1826/omo-webchat/internal/cursorstore"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/privhelper"
	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

func TestImportedWorkspaceEntersProjectProvisioningBeforeStartupCompletes(t *testing.T) {
	fixture := newLegacyImportFixture(t)
	if _, err := prepareLegacyImport(fixture.targetDir, fixture.config); err != nil {
		t.Fatal(err)
	}
	cursors, err := cursorstore.Open(filepath.Join(fixture.targetDir, "state-v2.json"))
	if err != nil {
		t.Fatal(err)
	}
	identities, err := openIdentityStore(filepath.Join(fixture.targetDir, "identity-v1.json"), cursors)
	if err != nil {
		t.Fatal(err)
	}

	homes := filepath.Join(fixture.targetDir, "homes")
	if err := os.MkdirAll(homes, 0o700); err != nil {
		t.Fatal(err)
	}
	supervisor := privhelper.NewFake()
	if err := supervisor.SetResult(privproto.OpProbeACL, privproto.ProbeACLResult{Supported: true}); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		MultiUser: true, Root: fixture.config.Root, StateDir: fixture.targetDir, HomesDir: homes,
		UIDMin: 20_000, UIDMax: 20_010,
	}
	manager, err := accounts.New(identities, supervisor, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.Startup(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := (projectLifecycleRuntime{
		context: t.Context(), accounts: manager, cursors: cursors, identities: identities,
	}).start(); err != nil {
		t.Fatal(err)
	}

	settings, ok := identities.ProjectSettings("ws-mapped")
	if !ok || settings.Provisioning != identity.ProjectProvisioningReady {
		t.Fatalf("imported workspace provisioning = %+v, exists=%v", settings, ok)
	}
	var projectACL bool
	for _, call := range supervisor.Calls() {
		if call.Op != privproto.OpApplyACL {
			continue
		}
		var args privproto.ApplyACLArgs
		if err := json.Unmarshal(call.Args, &args); err != nil {
			t.Fatal(err)
		}
		projectACL = projectACL || args.Path == fixture.projectDir
	}
	if !projectACL {
		t.Fatalf("project ACL was not applied to imported workspace %s", fixture.projectDir)
	}
}
