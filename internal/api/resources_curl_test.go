//go:build unix || darwin || linux

package api

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/accounts"
	"github.com/DevNewbie1826/omo-webchat/internal/auth"
	"github.com/DevNewbie1826/omo-webchat/internal/config"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/privhelper"
	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

type curlRequest struct {
	method string
	url    string
	token  string
	fields []string
}

func TestResourcesCurlManualQA(t *testing.T) {
	fixture := newAuthzFixture(t)
	cfg := &config.Config{
		MultiUser: true, HomesDir: t.TempDir(), StateDir: t.TempDir(), Root: t.TempDir(),
		UIDMin: 30_000, UIDMax: 30_020,
	}
	supervisor := privhelper.NewFake()
	manager, err := accounts.New(fixture.identities, supervisor, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Provision(t.Context(), "owner"); err != nil {
		t.Fatal(err)
	}
	fixture.server.cfg.MultiUser = true
	fixture.server.resources = manager
	if err := fixture.identities.PutTeam(identity.Team{
		ID: "t-resource", Name: "Resources", OwnerID: "owner",
		Members: map[string]identity.TeamRole{"editor": identity.TeamMember},
	}); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(fixture.server.Handler())
	defer server.Close()

	validPath := filepath.Join(t.TempDir(), "valid.zip")
	if err := os.WriteFile(validPath, resourceZipBytes(t, "SKILL.md", "# Valid"), 0o600); err != nil {
		t.Fatal(err)
	}
	valid := curlAPI(t, curlRequest{
		url: server.URL + "/api/resources/user/skills", token: fixture.tokens["owner"],
		fields: []string{"-F", "name=demo", "-F", "source=zip", "-F", "file=@" + validPath},
	})
	t.Logf("curl -i valid personal skill upload:\n%s", valid)
	if !strings.HasPrefix(valid, "HTTP/1.1 200 ") {
		t.Fatalf("valid personal skill upload response = %s", valid)
	}
	if !slices.ContainsFunc(supervisor.Calls(), func(call privhelper.Call) bool {
		return call.Op == privproto.OpExtractZipAs
	}) {
		t.Fatal("valid upload did not call supervisor extract-zip-as")
	}

	unsafePath := filepath.Join(t.TempDir(), "unsafe.zip")
	if err := os.WriteFile(unsafePath, resourceZipBytes(t, "../evil/SKILL.md", "# Unsafe"), 0o600); err != nil {
		t.Fatal(err)
	}
	beforeUnsafe := len(supervisor.Calls())
	unsafe := curlAPI(t, curlRequest{
		url: server.URL + "/api/resources/user/skills", token: fixture.tokens["owner"],
		fields: []string{"-F", "name=evil", "-F", "source=zip", "-F", "file=@" + unsafePath},
	})
	t.Logf("curl -i traversal archive:\n%s", unsafe)
	if !strings.HasPrefix(unsafe, "HTTP/1.1 400 ") {
		t.Fatalf("traversal upload response = %s", unsafe)
	}
	if got := len(supervisor.Calls()); got != beforeUnsafe {
		t.Fatalf("traversal archive caused %d supervisor filesystem operations", got-beforeUnsafe)
	}

	for _, listing := range []struct {
		name   string
		token  string
		target string
	}{
		{name: "team member read-only listing", token: fixture.tokens["editor"], target: "/api/resources/team:t-resource/skills"},
		{name: "non-admin global read-only listing", token: fixture.tokens["owner"], target: "/api/resources/global/skills"},
	} {
		response := curlAPI(t, curlRequest{url: server.URL + listing.target, token: listing.token})
		t.Logf("curl -i %s:\n%s", listing.name, response)
		if !strings.HasPrefix(response, "HTTP/1.1 200 ") {
			t.Fatalf("%s response = %s, want read-only listing", listing.name, response)
		}
	}

	for _, mutation := range []struct {
		name   string
		token  string
		target string
	}{
		{name: "team member install", token: fixture.tokens["editor"], target: "/api/resources/team:t-resource/skills"},
		{name: "non-admin global install", token: fixture.tokens["owner"], target: "/api/resources/global/skills"},
	} {
		response := curlAPI(t, curlRequest{
			method: http.MethodPost, url: server.URL + mutation.target, token: mutation.token,
		})
		t.Logf("curl -i %s denial:\n%s", mutation.name, response)
		if !strings.HasPrefix(response, "HTTP/1.1 403 ") {
			t.Fatalf("%s response = %s, want role-gated mutation", mutation.name, response)
		}
	}
}

func curlAPI(t *testing.T, request curlRequest) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	args := []string{"-i", "-sS", "-H", "Cookie: " + auth.CookieName + "=" + request.token}
	if request.method != "" {
		args = append(args, "-X", request.method)
	}
	args = append(args, request.fields...)
	args = append(args, request.url)
	output, err := exec.CommandContext(ctx, "curl", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("curl request: %v: %s", err, output)
	}
	return string(output)
}
