package api

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/auth"
)

func TestPasswordLoginResolvesLocalAdminAndRejectsUnknownUser(t *testing.T) {
	sessions := auth.NewSessionStore(t.Context(), "dev123", slog.New(slog.NewTextHandler(io.Discard, nil)))
	server := &Server{sessions: sessions, bridge: http.NotFoundHandler(), logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	handler := server.Handler()

	login := httptest.NewRecorder()
	handler.ServeHTTP(login, httptest.NewRequest(http.MethodPost, "/api/login", bytes.NewBufferString(`{"password":"dev123"}`)))
	if login.Code != http.StatusOK {
		t.Fatalf("valid password login status = %d, want %d: %s", login.Code, http.StatusOK, login.Body.String())
	}
	cookies := login.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != auth.CookieName || cookies[0].Value == "" {
		t.Fatalf("valid password login cookies = %v, want one %q session cookie", cookies, auth.CookieName)
	}
	if userID, ok := sessions.Validate(cookies[0].Value); !ok || userID != "local" {
		t.Fatalf("valid login token identity = (%q, %v), want (%q, true)", userID, ok, "local")
	}
	resolved, ok := localPrincipal("local")
	if !ok || resolved != (auth.Principal{UserID: "local", Admin: true}) {
		t.Fatalf("local principal = (%+v, %v), want local admin", resolved, ok)
	}

	unknownToken, err := sessions.Create(t.Context(), "unknown-user")
	if err != nil {
		t.Fatalf("create unknown-user token: %v", err)
	}
	unknown := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/auth/check", nil)
	request.AddCookie(&http.Cookie{Name: auth.CookieName, Value: unknownToken})
	handler.ServeHTTP(unknown, request)
	if unknown.Code != http.StatusUnauthorized {
		t.Fatalf("unknown user status = %d, want %d: %s", unknown.Code, http.StatusUnauthorized, unknown.Body.String())
	}
	if _, ok := sessions.Validate(unknownToken); ok {
		t.Fatal("unknown-user token remained valid after middleware rejection")
	}
}
