package api

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/lxzan/gws"

	"github.com/DevNewbie1826/omo-webchat/internal/auth"
	"github.com/DevNewbie1826/omo-webchat/internal/config"
)

func TestLogoutClosesSocketsOnlyInSSOModes(t *testing.T) {
	for _, tc := range []struct {
		name   string
		cfg    config.Config
		closes bool
	}{
		{name: "password-only", cfg: config.Config{}, closes: false},
		{name: "sso-dev", cfg: config.Config{OIDCIssuer: "https://idp.test"}, closes: true},
		{name: "multi-user", cfg: config.Config{OIDCIssuer: "https://idp.test", MultiUser: true}, closes: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newWSAuthzFixture(t)
			closeRevokedSockets(&tc.cfg, f.server.sessions, f.bridge)
			conn, frames := f.connect(t, "follower")

			logout := httptest.NewRequest(http.MethodPost, "/api/logout", nil)
			logout.AddCookie(&http.Cookie{Name: auth.CookieName, Value: f.tokens["follower"]})
			recorder := httptest.NewRecorder()
			f.server.Handler().ServeHTTP(recorder, logout)
			if recorder.Code != http.StatusOK {
				t.Fatalf("logout status = %d", recorder.Code)
			}

			if !tc.closes {
				writeActivityE2EFrame(t, conn, map[string]any{"type": "chat.queue.clear", "sessionId": "fence", "scope": "webchat", "requestId": "after-logout"})
				frames.nextMatching(t, "error", func(got map[string]any) bool { return got["requestId"] == "after-logout" })
				return
			}
			select {
			case <-frames.closed:
			case <-time.After(5 * time.Second):
				t.Fatal("logout left the socket open")
			}
			var closeErr *gws.CloseError
			if !errors.As(frames.closeErr, &closeErr) || closeErr.Code != 4401 {
				t.Fatalf("logout close = %v, want code 4401", frames.closeErr)
			}
		})
	}
}
