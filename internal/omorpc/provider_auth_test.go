package omorpc

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestProviderAuthCommandsUseTypedWireShapes(t *testing.T) {
	tests := []struct {
		name string
		cmd  Command
		want string
	}{
		{"get auth providers", GetAuthProviders{SessionID: "rpc-1"}, `{"id":"r1","sessionId":"rpc-1","type":"get_auth_providers"}`},
		{"login start", LoginStart{SessionID: "rpc-1", Provider: "openai"}, `{"id":"r1","provider":"openai","sessionId":"rpc-1","type":"login_start"}`},
		{"login API key", LoginAPIKey{SessionID: "rpc-1", Provider: "openai", Key: "secret-key", Region: "global"}, `{"id":"r1","key":"secret-key","provider":"openai","region":"global","sessionId":"rpc-1","type":"login_api_key"}`},
		{"logout", Logout{SessionID: "rpc-1", Provider: "openai", SlotID: "slot-1"}, `{"id":"r1","provider":"openai","sessionId":"rpc-1","slotId":"slot-1","type":"logout"}`},
		{"login cancel", LoginCancel{SessionID: "rpc-1", Provider: "openai"}, `{"id":"r1","provider":"openai","sessionId":"rpc-1","type":"login_cancel"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := EncodeRequest("r1", tt.cmd)
			if err != nil {
				t.Fatalf("EncodeRequest: %v", err)
			}
			if strings.TrimSpace(string(got)) != tt.want {
				t.Fatalf("encoded = %s, want %s", got, tt.want)
			}
		})
	}
}

func TestExtensionUIResponseOmitsEmptySessionIDOnlyWhenUnscoped(t *testing.T) {
	got, err := EncodeNotification(ExtensionUIResponse{ID: "request-1", Value: json.RawMessage(`"answer"`)})
	if err != nil {
		t.Fatalf("EncodeNotification: %v", err)
	}
	if string(got) != "{\"id\":\"request-1\",\"type\":\"extension_ui_response\",\"value\":\"answer\"}\n" {
		t.Fatalf("unscoped response = %s", got)
	}

	got, err = EncodeNotification(ExtensionUIResponse{SessionID: "chat-1", ID: "request-1", Value: json.RawMessage(`"answer"`)})
	if err != nil {
		t.Fatalf("EncodeNotification chat-scoped: %v", err)
	}
	if !strings.Contains(string(got), `"sessionId":"chat-1"`) {
		t.Fatalf("chat-scoped response lost sessionId: %s", got)
	}
}
