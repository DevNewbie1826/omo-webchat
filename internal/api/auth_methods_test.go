package api

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/auth"
	"github.com/DevNewbie1826/omo-webchat/internal/config"
)

func TestAuthMethodsReportsEnabledSignInMethods(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	tests := []struct {
		name string
		cfg  config.Config
		want map[string]bool
	}{
		{
			name: "password and SSO",
			cfg: config.Config{Password: "pw", OIDCIssuer: "https://idp.example"},
			want: map[string]bool{"oidc": true, "password": true},
		},
		{
			name: "SSO only",
			cfg: config.Config{OIDCIssuer: "https://idp.example", OIDCOnly: true},
			want: map[string]bool{"oidc": true, "password": false},
		},
		{
			name: "password only",
			cfg: config.Config{Password: "pw"},
			want: map[string]bool{"oidc": false, "password": true},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := &Server{
				cfg:      &test.cfg,
				sessions: auth.NewSessionStore(t.Context(), test.cfg.Password, logger),
				logger:   logger,
			}
			response := httptest.NewRecorder()
			server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/auth/methods", nil))
			if response.Code != http.StatusOK {
				t.Fatalf("GET /api/auth/methods status = %d, want %d: %s", response.Code, http.StatusOK, response.Body.String())
			}

			var got map[string]bool
			if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if len(got) != len(test.want) {
				t.Fatalf("auth methods = %#v, want exactly %#v", got, test.want)
			}
			for key, want := range test.want {
				if got[key] != want {
					t.Errorf("auth methods %s = %t, want %t", key, got[key], want)
				}
			}
		})
	}
}
