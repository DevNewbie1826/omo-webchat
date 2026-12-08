package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func takeoverRequest(f authzFixture, userID, chatID string) *httptest.ResponseRecorder {
	return serveAs(f.server.Handler(), f.tokens[userID], httptest.NewRequest(
		http.MethodPost, "/api/workspaces/ws-matrix/chats/"+chatID+"/takeover", nil,
	))
}

func TestChatTakeoverRequiresMultiUserMode(t *testing.T) {
	fixture := newAuthzFixture(t)
	response := takeoverRequest(fixture, "owner", "chat-owned")
	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), `"code":"requires_multi_user"`) {
		t.Fatalf("password-mode takeover = %d %s, want requires_multi_user", response.Code, response.Body.String())
	}
}
