package wsbridge

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/auth"
	"github.com/DevNewbie1826/omo-webchat/internal/cursorstore"
	"github.com/DevNewbie1826/omo-webchat/internal/session"
)

func TestWSPrincipalRequiredBeforeUpgrade(t *testing.T) {
	store, err := cursorstore.Open(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name      string
		principal func(*http.Request) (auth.Principal, bool)
	}{
		{name: "missing resolver"},
		{name: "resolver rejects request", principal: func(*http.Request) (auth.Principal, bool) { return auth.Principal{}, false }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			handler := New(Config{
				Context: t.Context(), Manager: session.NewManager(session.Config{Store: (*CursorStore)(store)}), Store: store,
				Principal: tc.principal,
				Authorize: AllowAllForTests,
			})
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v2/ws", nil))
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("upgrade without a principal = %d, want 401", rec.Code)
			}
		})
	}
}
