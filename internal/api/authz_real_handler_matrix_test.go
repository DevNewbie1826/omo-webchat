package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/identity"
)

func TestPermissionMatrixAdminTransferOnRealHandler(t *testing.T) {
	t.Run("admin without a direct owner grant", func(t *testing.T) {
		f := newAuthzFixture(t)
		if err := f.identities.PutUser(identity.User{ID: "transfer-target"}); err != nil {
			t.Fatal(err)
		}

		response := serveAs(f.server.Handler(), f.tokens["admin"], httptest.NewRequest(
			http.MethodPost, "/api/workspaces/ws-matrix/owner",
			strings.NewReader(`{"userId":"transfer-target","keepAs":"editor"}`),
		))
		if response.Code != http.StatusOK {
			t.Fatalf("admin ownership transfer = %d %s, want 200", response.Code, response.Body.String())
		}
		if grant, ok := f.identities.Grant("ws-matrix", "user:transfer-target"); !ok || grant.Role != identity.RoleOwner {
			t.Fatalf("target grant = %+v, exists %v, want direct owner", grant, ok)
		}
		if _, ok := f.identities.Grant("ws-matrix", "user:admin"); ok {
			t.Fatal("admin ownership transfer added a direct grant")
		}
		if grant, ok := f.identities.Grant("ws-matrix", "user:owner"); !ok || grant.Role != identity.RoleOwner {
			t.Fatalf("existing owner grant = %+v, exists %v, want unchanged direct owner", grant, ok)
		}
	})
}
