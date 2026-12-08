package api

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/config"
)

func TestLegacyImportReportIsAdminOnly(t *testing.T) {
	fixture := newAuthzFixture(t)
	report := &LegacyImportReport{
		Version: 1, Imported: true, ImportedWorkspaces: []string{"ws-imported"},
		ImportedChats: []string{"chat-imported"},
	}
	server := New(t.Context(), &config.Config{MultiUser: true}, nil, fixture.server.sessions, nil,
		http.NotFoundHandler(), slog.New(slog.NewTextHandler(io.Discard, nil)),
		WithIdentity(fixture.identities, nil), WithLegacyImportReport(report))
	handler := server.Handler()

	admin := serveAs(handler, fixture.tokens["admin"], httptest.NewRequest(http.MethodGet, "/api/admin/legacy-import", nil))
	var got LegacyImportReport
	if err := json.Unmarshal(admin.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if admin.Code != http.StatusOK || !got.Imported || got.Version != 1 ||
		len(got.ImportedWorkspaces) != 1 || got.ImportedWorkspaces[0] != "ws-imported" {
		t.Fatalf("admin legacy report = %d %+v", admin.Code, got)
	}

	owner := serveAs(handler, fixture.tokens["owner"], httptest.NewRequest(http.MethodGet, "/api/admin/legacy-import", nil))
	if owner.Code != http.StatusForbidden {
		t.Fatalf("owner legacy report status = %d, want 403: %s", owner.Code, owner.Body)
	}
	anonymous := httptest.NewRecorder()
	handler.ServeHTTP(anonymous, httptest.NewRequest(http.MethodGet, "/api/admin/legacy-import", nil))
	if anonymous.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous legacy report status = %d, want 401: %s", anonymous.Code, anonymous.Body)
	}
}

func TestLegacyImportReportRouteIsMultiUserOnly(t *testing.T) {
	fixture := newAuthzFixture(t)
	for _, route := range fixture.server.routes() {
		if route.method == http.MethodGet && route.pattern == "/api/admin/legacy-import" {
			t.Fatal("legacy import report route is registered in password-only mode")
		}
	}
}
