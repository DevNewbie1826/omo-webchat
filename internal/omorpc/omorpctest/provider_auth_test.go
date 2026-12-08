package omorpctest

import (
	"context"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/omorpc"
)

func TestProviderAuthCommandsRequireSessionAndMutationAttachment(t *testing.T) {
	// Given an attachment-scoped mock host, an unattached connection, and a live session.
	h := newAttachHarness(t, true)
	unattached := h.dial()
	owner := h.dial()
	opened := owner.open(omorpc.OpenSession{CWD: h.dir})

	// When every provider auth command omits its session ID.
	missingSession := []omorpc.Command{
		omorpc.GetAuthProviders{},
		omorpc.LoginStart{Provider: "openai"},
		omorpc.LoginAPIKey{Provider: "openai", Key: "test-key"},
		omorpc.Logout{Provider: "openai"},
		omorpc.LoginCancel{Provider: "openai"},
		omorpc.ExtensionUIResponse{ID: "provider-prompt"},
	}
	for _, command := range missingSession {
		response, err := unattached.c.Call(context.Background(), command)
		if response == nil || response.Success || response.Error != omorpc.ErrCodeMissingSessionID || err == nil {
			t.Errorf("%T without sessionId = %#v, %v", command, response, err)
		}
	}

	// Then the effect-based provider read works with a session ID, while mutations need attachment.
	read, err := unattached.c.Call(context.Background(), omorpc.GetAuthProviders{SessionID: opened.rpcID})
	if err != nil || read == nil || !read.Success {
		t.Fatalf("provider read on unattached session = %#v, %v", read, err)
	}
	gated := []omorpc.Command{
		omorpc.LoginStart{SessionID: opened.rpcID, Provider: "openai"},
		omorpc.LoginAPIKey{SessionID: opened.rpcID, Provider: "openai", Key: "test-key"},
		omorpc.Logout{SessionID: opened.rpcID, Provider: "openai"},
		omorpc.LoginCancel{SessionID: opened.rpcID, Provider: "openai"},
	}
	for _, command := range gated {
		response, err := unattached.c.Call(context.Background(), command)
		if response == nil || response.Success || response.Error != "session_not_attached" || err == nil {
			t.Errorf("%T without attachment = %#v, %v", command, response, err)
		}
	}
	promptResponse, promptErr := unattached.c.Call(context.Background(), omorpc.ExtensionUIResponse{
		SessionID: opened.rpcID, ID: "provider-prompt",
	})
	if promptResponse == nil || promptResponse.Success ||
		promptResponse.Error != "session_not_attached" || promptErr == nil {
		t.Fatalf("provider prompt answer without attachment = %#v, %v", promptResponse, promptErr)
	}

	// When the connection attaches, the same gated writes are admitted.
	attached := h.dial()
	attached.callOK(omorpc.AttachSession{
		SessionID: opened.rpcID, DurableSessionID: opened.durable,
	})
	for _, command := range gated {
		attached.callOK(command)
	}
}
