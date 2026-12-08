package omorpc

import "testing"

func TestProviderAuthCommandsEncodeSessionID(t *testing.T) {
	// Given provider auth commands with one live session routing ID.
	cases := []struct {
		name string
		cmd  Command
		want string
	}{
		{"get_auth_providers", GetAuthProviders{SessionID: "rpc-1"}, `{"id":"r1","sessionId":"rpc-1","type":"get_auth_providers"}`},
		{"login_start", LoginStart{SessionID: "rpc-1", Provider: "openai"}, `{"id":"r1","provider":"openai","sessionId":"rpc-1","type":"login_start"}`},
		{"login_api_key", LoginAPIKey{SessionID: "rpc-1", Provider: "openai", Key: "key"}, `{"id":"r1","key":"key","provider":"openai","sessionId":"rpc-1","type":"login_api_key"}`},
		{"logout", Logout{SessionID: "rpc-1", Provider: "openai"}, `{"id":"r1","provider":"openai","sessionId":"rpc-1","type":"logout"}`},
		{"login_cancel", LoginCancel{SessionID: "rpc-1", Provider: "openai"}, `{"id":"r1","provider":"openai","sessionId":"rpc-1","type":"login_cancel"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// When the command is encoded on the RPC wire.
			got, err := EncodeRequest("r1", tc.cmd)

			// Then the frame names the selected session.
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tc.want+"\n" {
				t.Fatalf("encoded command = %s, want %s", got, tc.want)
			}
		})
	}
}

func TestAttachmentCommandsEncodeRoutingAndDurableIDs(t *testing.T) {
	// Given a live routing ID and its durable identity.
	cases := []struct {
		name string
		cmd  Command
		want string
	}{
		{"attach_session", AttachSession{SessionID: "rpc-1", DurableSessionID: "durable-1"}, `{"durableSessionId":"durable-1","id":"r1","sessionId":"rpc-1","type":"attach_session"}`},
		{"detach_connection", DetachConnection{}, `{"id":"r1","type":"detach_connection"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// When the command is encoded on the RPC wire.
			got, err := EncodeRequest("r1", tc.cmd)

			// Then the attachment protocol fields are preserved.
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tc.want+"\n" {
				t.Fatalf("encoded command = %s, want %s", got, tc.want)
			}
		})
	}
}
