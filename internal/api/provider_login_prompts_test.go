package api

import (
	"context"
	"errors"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/auth"
	"github.com/DevNewbie1826/omo-webchat/internal/omorpc"
	"github.com/DevNewbie1826/omo-webchat/internal/wscontract"
)

func TestProviderLoginRejectsLoopbackURLAndCancelsTheFlow(t *testing.T) {
	events := make(chan *omorpc.Event, 2)
	cancelled := make(chan struct{}, 1)
	engine := ProviderLoginEngine{
		Client: providerRPCStub{call: func(_ context.Context, _ omorpc.Command) (*omorpc.Response, error) {
			return &omorpc.Response{Success: true}, nil
		}},
		DialAttach: func(context.Context) (ProviderRPCClient, error) {
			return providerRPCStub{
				call: func(_ context.Context, command omorpc.Command) (*omorpc.Response, error) {
					switch command.(type) {
					case omorpc.LoginStart:
						events <- providerEvent("auth_login_url", `{"provider":"provider-a","url":"http://127.0.0.1:4312/callback"}`)
					case omorpc.LoginCancel:
						cancelled <- struct{}{}
						events <- providerEvent("auth_login_end", `{"provider":"provider-a","success":false}`)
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
	}, nil, nil)
	t.Cleanup(func() { _ = manager.Shutdown(context.Background()) })

	_, err := manager.LoginStart(t.Context(), auth.Principal{UserID: "alice"}, "provider-a")
	if !errors.Is(err, ErrLoginUnsupportedRemote) {
		t.Fatalf("loopback callback error = %v, want ErrLoginUnsupportedRemote", err)
	}
	awaitProviderSignal(t, cancelled)
}

func TestProviderLoginRejectsLoopbackCallbackInProgressText(t *testing.T) {
	events := make(chan *omorpc.Event, 3)
	cancelled := make(chan struct{}, 1)
	engine := ProviderLoginEngine{
		Client: providerRPCStub{call: func(_ context.Context, _ omorpc.Command) (*omorpc.Response, error) {
			return &omorpc.Response{Success: true}, nil
		}},
		DialAttach: func(context.Context) (ProviderRPCClient, error) {
			return providerRPCStub{
				call: func(_ context.Context, command omorpc.Command) (*omorpc.Response, error) {
					switch command.(type) {
					case omorpc.LoginStart:
						events <- providerEvent(
							"auth_login_progress",
							`{"provider":"provider-a","text":"Listening for OAuth callback on http://localhost:4312/callback"}`,
						)
						events <- providerEvent("auth_login_url", `{"provider":"provider-a","url":"https://auth.example/login"}`)
					case omorpc.LoginCancel:
						cancelled <- struct{}{}
						events <- providerEvent("auth_login_end", `{"provider":"provider-a","success":false}`)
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
	}, nil, nil)
	t.Cleanup(func() { _ = manager.Shutdown(context.Background()) })

	_, err := manager.LoginStart(t.Context(), auth.Principal{UserID: "alice"}, "provider-a")
	if !errors.Is(err, ErrLoginUnsupportedRemote) {
		t.Fatalf("local callback progress error = %v, want ErrLoginUnsupportedRemote", err)
	}
	awaitProviderSignal(t, cancelled)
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
