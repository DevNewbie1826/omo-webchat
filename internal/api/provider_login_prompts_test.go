package api

import (
	"context"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/auth"
	"github.com/DevNewbie1826/omo-webchat/internal/omorpc"
	"github.com/DevNewbie1826/omo-webchat/internal/wsbridge"
	"github.com/DevNewbie1826/omo-webchat/internal/wscontract"
)

func TestProviderLoginDeliversPromptsRaisedBeforeTheSignInURL(t *testing.T) {
	// Given a provider that asks for a login method before it has a sign-in URL.
	events := make(chan *omorpc.Event, 2)
	answered := make(chan omorpc.ExtensionUIResponse, 1)
	engine := ProviderLoginEngine{
		Client: providerRPCStub{call: func(_ context.Context, _ omorpc.Command) (*omorpc.Response, error) {
			return &omorpc.Response{Success: true}, nil
		}},
		DialAttach: func(context.Context) (ProviderRPCClient, error) {
			return providerRPCStub{
				call: func(_ context.Context, command omorpc.Command) (*omorpc.Response, error) {
					if _, ok := command.(omorpc.LoginStart); ok {
						events <- providerEvent("extension_ui_request", `{"id":"method-1","method":"select","title":"Select Anthropic login method:","options":["Browser login (default)","Copy code login (headless)"]}`)
					}
					return &omorpc.Response{Success: true}, nil
				},
				notify: func(_ context.Context, notification omorpc.Notification) error {
					if response, ok := notification.(omorpc.ExtensionUIResponse); ok {
						answered <- response
						events <- providerEvent("auth_login_url", `{"provider":"provider-a","url":"https://claude.ai/oauth/authorize"}`)
					}
					return nil
				},
				events: events,
			}, nil
		},
		Done: make(chan struct{}),
	}
	prompts := make(chan wscontract.ServerFrame, 1)
	manager := newTestProviderLoginManager(func(context.Context, string) (ProviderLoginEngine, func(), error) {
		return engine, func() {}, nil
	}, func(_ string, frame wscontract.ServerFrame) { prompts <- frame }, nil)
	t.Cleanup(func() { _ = manager.Shutdown(context.Background()) })

	// When the login starts, the user sees the method prompt while the start call is still waiting.
	type loginResult struct {
		started ProviderLoginStarted
		err     error
	}
	result := make(chan loginResult, 1)
	go func() {
		login, err := manager.LoginStart(t.Context(), auth.Principal{UserID: "alice"}, "provider-a")
		result <- loginResult{login, err}
	}()
	frame, ok := awaitProviderValue(t, prompts).(wscontract.ProviderPromptFrame)
	if !ok || frame.RequestID != "method-1" || frame.Kind != "select" {
		t.Fatalf("early prompt = %#v, want the method select", frame)
	}
	if err := manager.Answer(t.Context(), wsbridge.ProviderPromptAnswer{
		Principal: auth.Principal{UserID: "alice"}, RequestID: "method-1", Value: "Copy code login (headless)",
	}); err != nil {
		t.Fatal(err)
	}

	// Then the answer reaches the engine and the start call returns the URL that follows it.
	if response := awaitProviderValue(t, answered); response.ID != "method-1" || string(response.Value) != `"Copy code login (headless)"` {
		t.Fatalf("method answer = %#v", response)
	}
	if got := awaitProviderValue(t, result); got.err != nil ||
		got.started != (ProviderLoginStarted{URL: "https://claude.ai/oauth/authorize"}) {
		t.Fatalf("login start = %#v, %v", got.started, got.err)
	}
}

func TestProviderLoginMarksOmoCodePromptAsManualCode(t *testing.T) {
	events := make(chan *omorpc.Event, 3)
	prompts := make(chan wscontract.ServerFrame, 1)
	engine := ProviderLoginEngine{
		Client: providerRPCStub{call: func(_ context.Context, _ omorpc.Command) (*omorpc.Response, error) {
			return &omorpc.Response{Success: true}, nil
		}},
		DialAttach: func(context.Context) (ProviderRPCClient, error) {
			return providerRPCStub{
				call: func(_ context.Context, command omorpc.Command) (*omorpc.Response, error) {
					switch command.(type) {
					case omorpc.LoginStart:
						events <- providerEvent("extension_ui_request", `{"id":"native-code-7","method":"input","title":"Paste the code Anthropic shows after you sign in:","placeholder":"https://claude.ai/oauth/authorize"}`)
						events <- providerEvent("auth_login_url", `{"provider":"provider-a","url":"https://claude.ai/oauth/authorize"}`)
					}
					return &omorpc.Response{Success: true}, nil
				},
				events: events,
			}, nil
		},
		Done: make(chan struct{}),
	}
	manager := newTestProviderLoginManager(func(context.Context, string) (ProviderLoginEngine, func(), error) {
		return engine, func() {}, nil
	}, func(_ string, frame wscontract.ServerFrame) { prompts <- frame }, nil)
	t.Cleanup(func() { _ = manager.Shutdown(context.Background()) })

	if _, err := manager.LoginStart(t.Context(), auth.Principal{UserID: "alice"}, "provider-a"); err != nil {
		t.Fatal(err)
	}
	frame, ok := awaitProviderValue(t, prompts).(wscontract.ProviderPromptFrame)
	if !ok || frame.RequestID != "native-code-7" || frame.Kind != "manual_code" {
		t.Fatalf("Omo manual-code prompt = %#v, want the native id and manual_code kind", frame)
	}
}
