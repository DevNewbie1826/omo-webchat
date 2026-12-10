//go:build !windows

package accounts

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/privhelper"
)

// Regression: a global git install once renamed the checkout onto its own parent.
func TestSharedGitInstallPublishesCheckout(t *testing.T) {
	bin := t.TempDir()
	fakeGit := "#!/bin/sh\nfor dst; do :; done\nmkdir -p \"$dst/.git\" && echo skill > \"$dst/SKILL.md\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(fakeGit), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	cfg := accountConfig(20_000, 20_020)
	cfg.StateDir = t.TempDir()
	manager, err := New(openIdentityStore(t), privhelper.NewFake(), cfg, testLogger())
	if err != nil {
		t.Fatal(err)
	}
	request := ResourceRequest{
		Scope: ScopeGlobal, Kind: "extensions", Name: "MattPocock-Skills",
		Source: "git", URL: "https://github.com/mattpocock/skills.git",
	}
	if err := manager.InstallResource(context.Background(), "admin", request); err != nil {
		t.Fatalf("InstallResource: %v", err)
	}
	listed, err := manager.ListResources(context.Background(), "admin", request)
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 1 || listed[0].Name != request.Name || !listed[0].Enabled {
		t.Fatalf("listed = %+v, want one enabled %s", listed, request.Name)
	}
	root, _, err := manager.resourceRoot("admin", request)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, request.Name, "SKILL.md")); err != nil {
		t.Fatalf("checkout not published: %v", err)
	}
}
