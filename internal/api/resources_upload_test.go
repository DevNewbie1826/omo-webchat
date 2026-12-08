//go:build unix || darwin || linux

package api

import (
	"archive/zip"
	"bytes"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/accounts"
	"github.com/DevNewbie1826/omo-webchat/internal/config"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/privhelper"
	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

func TestResourceUploadInstallsPersonalSkillAndRejectsTraversalBeforeWrites(t *testing.T) {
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
	handler := fixture.server.Handler()

	validBody, validType := resourceZipForm(t, resourceZipFixture{name: "demo", entry: "SKILL.md", content: "# Demo"})
	valid := httptest.NewRequest(http.MethodPost, "/api/resources/user/skills", validBody)
	valid.Header.Set("Content-Type", validType)
	validResponse := serveAs(handler, fixture.tokens["owner"], valid)
	if validResponse.Code != http.StatusOK {
		t.Fatalf("valid personal skill install = %d %s, want 200", validResponse.Code, validResponse.Body.String())
	}
	if !slices.ContainsFunc(supervisor.Calls(), func(call privhelper.Call) bool {
		return call.Op == privproto.OpExtractZipAs
	}) {
		t.Fatal("valid personal skill did not use supervisor extract-zip-as")
	}

	beforeUnsafe := len(supervisor.Calls())
	unsafeBody, unsafeType := resourceZipForm(t, resourceZipFixture{name: "evil", entry: "../evil/SKILL.md", content: "# Unsafe"})
	unsafe := httptest.NewRequest(http.MethodPost, "/api/resources/user/skills", unsafeBody)
	unsafe.Header.Set("Content-Type", unsafeType)
	unsafeResponse := serveAs(handler, fixture.tokens["owner"], unsafe)
	if unsafeResponse.Code != http.StatusBadRequest {
		t.Fatalf("traversal upload = %d %s, want 400", unsafeResponse.Code, unsafeResponse.Body.String())
	}
	if got := len(supervisor.Calls()); got != beforeUnsafe {
		t.Fatalf("unsafe archive issued %d supervisor filesystem calls, want none", got-beforeUnsafe)
	}

	teamMutationDenied := serveAs(handler, fixture.tokens["editor"], httptest.NewRequest(
		http.MethodPost, "/api/resources/team:t-resource/skills", nil,
	))
	globalMutationDenied := serveAs(handler, fixture.tokens["owner"], httptest.NewRequest(
		http.MethodPost, "/api/resources/global/skills", nil,
	))
	if teamMutationDenied.Code != http.StatusForbidden || globalMutationDenied.Code != http.StatusForbidden {
		t.Fatalf("team/global mutation denials = %d / %d, want 403 / 403",
			teamMutationDenied.Code, globalMutationDenied.Code)
	}
}

type resourceZipFixture struct {
	name    string
	entry   string
	content string
}

func resourceZipForm(t *testing.T, fixture resourceZipFixture) (*bytes.Buffer, string) {
	t.Helper()
	archive := resourceZipBytes(t, fixture.entry, fixture.content)
	body := new(bytes.Buffer)
	form := multipart.NewWriter(body)
	if err := form.WriteField("name", fixture.name); err != nil {
		t.Fatal(err)
	}
	if err := form.WriteField("source", "zip"); err != nil {
		t.Fatal(err)
	}
	part, err := form.CreateFormFile("file", "skill.zip")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(archive); err != nil {
		t.Fatal(err)
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	return body, form.FormDataContentType()
}

func resourceZipBytes(t *testing.T, entry, content string) []byte {
	t.Helper()
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	file, err := writer.Create(entry)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write([]byte(content)); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return archive.Bytes()
}
