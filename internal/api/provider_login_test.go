// allow: SIZE_OK — Required provider lifecycle cases share one API seam and real wire fixture.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/auth"
	"github.com/DevNewbie1826/omo-webchat/internal/omorpc"
	"github.com/DevNewbie1826/omo-webchat/internal/omorpc/omorpctest"
	"github.com/DevNewbie1826/omo-webchat/internal/wsbridge"
	"github.com/DevNewbie1826/omo-webchat/internal/wscontract"
)

type providerRPCStub struct {
	call   func(context.Context, omorpc.Command) (*omorpc.Response, error)
	notify func(context.Context, omorpc.Notification) error
	events <-chan *omorpc.Event
	close  func() error
}

func (s providerRPCStub) Call(ctx context.Context, command omorpc.Command) (*omorpc.Response, error) {
	switch command.(type) {
	case omorpc.ListSessions:
		return &omorpc.Response{
			Success: true,
			Data:    json.RawMessage(`{"sessions":[{"sessionId":"rpc-test","durableSessionId":"durable-test"}]}`),
		}, nil
	case omorpc.AttachSession, omorpc.DetachConnection:
		return &omorpc.Response{Success: true}, nil
	}
	return s.call(ctx, command)
}

func (s providerRPCStub) Notify(ctx context.Context, notification omorpc.Notification) error {
	if s.notify != nil {
		return s.notify(ctx, notification)
	}
	return nil
}
func (s providerRPCStub) Events() <-chan *omorpc.Event { return s.events }
func (s providerRPCStub) Close() error {
	if s.close != nil {
		return s.close()
	}
	return nil
}

func TestProviderLoginManagerListsSafeProviderData(t *testing.T) {
	// Given an engine whose provider listing includes a configured provider.
	const providerData = `{"providers":[{"id":"openai","name":"OpenAI","authenticated":true}]}`
	engine := ProviderLoginEngine{Client: providerRPCStub{
		call: func(_ context.Context, command omorpc.Command) (*omorpc.Response, error) {
			if command != (omorpc.GetAuthProviders{SessionID: "rpc-test"}) {
				t.Fatalf("command = %#v, want session-scoped GetAuthProviders", command)
			}
			return &omorpc.Response{Success: true, Data: json.RawMessage(providerData)}, nil
		},
	}}
	engine.DialAttach = func(context.Context) (ProviderRPCClient, error) { return nil, nil }
	engine.Done = make(chan struct{})
	manager := newTestProviderLoginManager(
		func(context.Context, string) (ProviderLoginEngine, func(), error) {
			return engine, func() {}, nil
		},
		nil,
		nil,
	)

	// When the authenticated user lists providers.
	got, err := manager.List(context.Background(), auth.Principal{UserID: "user-a"})

	// Then only the safe providers response data is returned.
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != providerData {
		t.Fatalf("provider data = %s, want %s", got, providerData)
	}
}

func TestProviderLoginManagerCompletesOAuthForOnlyOwningUser(t *testing.T) {
	// Given a held user engine with a dedicated event stream.
	started := make(chan struct{})
	events := make(chan *omorpc.Event)
	released := false
	engine := ProviderLoginEngine{
		Client: providerRPCStub{call: func(context.Context, omorpc.Command) (*omorpc.Response, error) {
			return nil, errors.New("OAuth login used the shared session connection")
		}},
		DialAttach: func(context.Context) (ProviderRPCClient, error) {
			return providerRPCStub{
				call: func(_ context.Context, command omorpc.Command) (*omorpc.Response, error) {
					if _, ok := command.(omorpc.LoginStart); ok {
						close(started)
					}
					return &omorpc.Response{Success: true}, nil
				},
				events: events,
			}, nil
		},
		Done: make(chan struct{}),
	}
	frames := make(chan struct {
		user  string
		frame wscontract.ServerFrame
	}, 2)
	recomposed := make(chan string, 1)
	manager := newTestProviderLoginManager(
		func(context.Context, string) (ProviderLoginEngine, func(), error) {
			return engine, func() { released = true }, nil
		},
		func(user string, frame wscontract.ServerFrame) {
			frames <- struct {
				user  string
				frame wscontract.ServerFrame
			}{user, frame}
		},
		func(_ context.Context, user string) error {
			if !released {
				t.Error("engine hold remained during recomposition")
			}
			recomposed <- user
			return nil
		},
	)

	// When OAuth returns a URL and the dedicated stream reports completion.
	type loginResult struct {
		url string
		err error
	}
	result := make(chan loginResult, 1)
	go func() {
		loginURL, err := manager.LoginStart(t.Context(), auth.Principal{UserID: "alice"}, "provider-a")
		result <- loginResult{loginURL, err}
	}()
	awaitProviderSignal(t, started)
	events <- providerEvent("auth_login_url", `{"provider":"provider-a","url":"https://auth.example/login"}`)
	got := awaitProviderValue(t, result)
	if got.err != nil || got.url != "https://auth.example/login" {
		t.Fatalf("OAuth start = %q, %v", got.url, got.err)
	}
	events <- providerEvent("auth_login_end", `{"provider":"provider-a","success":true}`)

	// Then completion and recomposition are delivered only for the owner.
	if user := awaitProviderValue(t, recomposed); user != "alice" {
		t.Fatalf("recomposed user = %q", user)
	}
	completion := awaitProviderValue(t, frames)
	loginFrame, ok := completion.frame.(wscontract.ProviderLoginFrame)
	if !ok || completion.user != "alice" || !loginFrame.Success || loginFrame.Provider != "provider-a" {
		t.Fatalf("completion broadcast = %#v to %q", completion.frame, completion.user)
	}
	if !released {
		t.Fatal("engine hold was not released")
	}
}

func TestProviderLoginManagerAnswersManualCodePromptOnce(t *testing.T) {
	// Given an OAuth flow with a native prompt ID and a manual-code input.
	events := make(chan *omorpc.Event, 1)
	notifications := make(chan omorpc.Notification, 1)
	started := make(chan struct{})
	engine := ProviderLoginEngine{
		Client: providerRPCStub{call: func(context.Context, omorpc.Command) (*omorpc.Response, error) {
			return nil, errors.New("OAuth login used the shared session connection")
		}},
		DialAttach: func(context.Context) (ProviderRPCClient, error) {
			return providerRPCStub{
				call: func(_ context.Context, command omorpc.Command) (*omorpc.Response, error) {
					if _, ok := command.(omorpc.LoginStart); ok {
						close(started)
					}
					return &omorpc.Response{Success: true}, nil
				},
				events: events,
				notify: func(_ context.Context, n omorpc.Notification) error {
					notifications <- n
					return nil
				},
			}, nil
		},
		Done: make(chan struct{}),
	}
	prompts := make(chan struct {
		user  string
		frame wscontract.ServerFrame
	}, 1)
	manager := newTestProviderLoginManager(
		func(context.Context, string) (ProviderLoginEngine, func(), error) {
			return engine, func() {}, nil
		},
		func(user string, frame wscontract.ServerFrame) {
			prompts <- struct {
				user  string
				frame wscontract.ServerFrame
			}{user, frame}
		},
		nil,
	)
	result := make(chan error, 1)
	go func() {
		_, err := manager.LoginStart(t.Context(), auth.Principal{UserID: "alice"}, "provider-a")
		result <- err
	}()
	awaitProviderSignal(t, started)
	events <- providerEvent("extension_ui_request", `{"id":"native-42","method":"input","title":"Enter manual code","placeholder":"Manual code"}`)
	prompt := awaitProviderValue(t, prompts)
	promptFrame, ok := prompt.frame.(wscontract.ProviderPromptFrame)
	if !ok || prompt.user != "alice" || promptFrame.RequestID != "native-42" || promptFrame.Kind != "manual_code" {
		t.Fatalf("prompt broadcast = %#v to %q", prompt.frame, prompt.user)
	}
	encodedPrompt, err := json.Marshal(prompt.frame)
	if err != nil || strings.Contains(string(encodedPrompt), "secret-answer") {
		t.Fatalf("prompt frame exposed an answer: %s", encodedPrompt)
	}

	// When another principal, a stale ID, and then the owning answer arrive.
	if err := manager.Answer(t.Context(), wsbridge.ProviderPromptAnswer{
		Principal: auth.Principal{UserID: "bob"}, RequestID: "native-42", Value: "secret-answer",
	}); !errors.Is(err, ErrProviderPromptRefused) {
		t.Fatalf("cross-user answer error = %v", err)
	}
	answer := wsbridge.ProviderPromptAnswer{
		Principal: auth.Principal{UserID: "alice"}, RequestID: "native-42", Value: "secret-answer",
	}
	if err := manager.Answer(t.Context(), answer); err != nil {
		t.Fatal(err)
	}
	if err := manager.Answer(t.Context(), answer); !errors.Is(err, ErrProviderPromptRefused) {
		t.Fatalf("stale answer error = %v", err)
	}
	notification := awaitProviderValue(t, notifications)
	response, ok := notification.(omorpc.ExtensionUIResponse)
	var encodedAnswer string
	if !ok || response.SessionID != "rpc-test" || response.ID != "native-42" ||
		json.Unmarshal(response.Value, &encodedAnswer) != nil || encodedAnswer != "secret-answer" {
		t.Fatalf("native prompt response = %#v", notification)
	}
	events <- providerEvent("auth_login_url", `{"provider":"provider-a","url":"https://auth.example/login"}`)
	if err := awaitProviderValue(t, result); err != nil {
		t.Fatalf("login URL result = %v", err)
	}
	if err := manager.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestProviderLoginManagerRejectsLocalCallback(t *testing.T) {
	// Given an OAuth login URL that expects a loopback redirect.
	started := make(chan struct{})
	events := make(chan *omorpc.Event, 1)
	cancelled := make(chan struct{}, 1)
	engine := ProviderLoginEngine{
		Client: providerRPCStub{call: func(context.Context, omorpc.Command) (*omorpc.Response, error) {
			return nil, errors.New("OAuth login used the shared session connection")
		}},
		DialAttach: func(context.Context) (ProviderRPCClient, error) {
			return providerRPCStub{
				call: func(_ context.Context, command omorpc.Command) (*omorpc.Response, error) {
					switch command.(type) {
					case omorpc.LoginStart:
						close(started)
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
	}, func(string, wscontract.ServerFrame) {}, nil)

	// When the provider reports a local callback URL.
	result := make(chan error, 1)
	go func() {
		_, err := manager.LoginStart(t.Context(), auth.Principal{UserID: "alice"}, "provider-a")
		result <- err
	}()
	awaitProviderSignal(t, started)
	events <- providerEvent("auth_login_url", `{"provider":"provider-a","url":"https://auth.example/login?redirect_uri=http%3A%2F%2F127.0.0.1%3A4312%2Fcallback"}`)

	// Then it is cancelled and mapped to the route's 409 sentinel.
	if err := awaitProviderValue(t, result); !errors.Is(err, ErrLoginUnsupportedRemote) {
		t.Fatalf("local callback error = %v", err)
	}
	awaitProviderSignal(t, cancelled)
}

func TestProviderLoginManagerRejectsProgressLocalCallback(t *testing.T) {
	started := make(chan struct{})
	events := make(chan *omorpc.Event, 1)
	cancelled := make(chan struct{}, 1)
	engine := ProviderLoginEngine{
		Client: providerRPCStub{call: func(context.Context, omorpc.Command) (*omorpc.Response, error) {
			return nil, errors.New("OAuth login used the shared session connection")
		}},
		DialAttach: func(context.Context) (ProviderRPCClient, error) {
			return providerRPCStub{
				call: func(_ context.Context, command omorpc.Command) (*omorpc.Response, error) {
					switch command.(type) {
					case omorpc.LoginStart:
						close(started)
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
	result := make(chan error, 1)
	go func() {
		_, err := manager.LoginStart(t.Context(), auth.Principal{UserID: "alice"}, "provider-a")
		result <- err
	}()
	awaitProviderSignal(t, started)

	// Progress can reveal a loopback callback before the login URL arrives.
	events <- providerEvent("auth_login_progress", `{"provider":"provider-a","text":"Listening for OAuth callback on http://localhost:4312/callback"}`)
	if err := awaitProviderValue(t, result); !errors.Is(err, ErrLoginUnsupportedRemote) {
		t.Fatalf("progress callback error = %v", err)
	}
	awaitProviderSignal(t, cancelled)
}

func TestProviderLoginManagerRedactsAPIKeyCallErrors(t *testing.T) {
	// Given a provider RPC failure that includes the submitted key.
	const key = "secret-api-key-value"
	client := providerRPCStub{
		call: func(_ context.Context, command omorpc.Command) (*omorpc.Response, error) {
			if login, ok := command.(omorpc.LoginAPIKey); !ok || login.SessionID != "rpc-test" || login.Key != key {
				t.Fatalf("API key command = %#v", command)
			}
			return nil, fmt.Errorf("provider rejected %s", key)
		},
	}
	engine := ProviderLoginEngine{Client: client, DialAttach: func(context.Context) (ProviderRPCClient, error) { return client, nil }}
	released := false
	recomposed := false
	manager := newTestProviderLoginManager(func(context.Context, string) (ProviderLoginEngine, func(), error) {
		return engine, func() { released = true }, nil
	}, nil, func(context.Context, string) error {
		recomposed = true
		return nil
	})

	// When the one-shot API-key command fails.
	err := manager.LoginAPIKey(t.Context(), auth.Principal{UserID: "alice"}, ProviderAPIKeyLogin{
		Provider: "provider-a", Key: key, Region: "region-a",
	})

	// Then the key is absent from the returned error and recomposition is skipped.
	if err == nil || strings.Contains(err.Error(), key) || !released || recomposed {
		t.Fatalf("API key error=%v released=%v recomposed=%v", err, released, recomposed)
	}
}

func TestProviderLoginManagerRecomposesAfterSuccessfulCredentialChanges(t *testing.T) {
	commands := make(chan omorpc.Command, 2)
	released := false
	client := providerRPCStub{
		call: func(_ context.Context, command omorpc.Command) (*omorpc.Response, error) {
			commands <- command
			return &omorpc.Response{Success: true}, nil
		},
	}
	engine := ProviderLoginEngine{Client: client, DialAttach: func(context.Context) (ProviderRPCClient, error) { return client, nil }}
	manager := newTestProviderLoginManager(func(context.Context, string) (ProviderLoginEngine, func(), error) {
		return engine, func() { released = true }, nil
	}, nil, func(context.Context, string) error {
		if !released {
			return errors.New("recomposition happened before engine release")
		}
		released = false
		return nil
	})

	// API-key login and logout are one-shot RPC operations.
	if err := manager.LoginAPIKey(t.Context(), auth.Principal{UserID: "alice"}, ProviderAPIKeyLogin{
		Provider: "provider-a", Key: "key-value", Region: "eu",
	}); err != nil {
		t.Fatal(err)
	}
	if command := awaitProviderValue(t, commands); command != (omorpc.LoginAPIKey{SessionID: "rpc-test", Provider: "provider-a", Key: "key-value", Region: "eu"}) {
		t.Fatalf("API-key command = %#v", command)
	}
	if err := manager.Logout(t.Context(), auth.Principal{UserID: "alice"}, ProviderLogoutRequest{
		Provider: "provider-a", SlotID: "slot-2",
	}); err != nil {
		t.Fatal(err)
	}
	if command := awaitProviderValue(t, commands); command != (omorpc.Logout{SessionID: "rpc-test", Provider: "provider-a", SlotID: "slot-2"}) {
		t.Fatalf("logout command = %#v", command)
	}
}

func TestProviderLoginManagerAcceptsOnlySelectLabels(t *testing.T) {
	events := make(chan *omorpc.Event, 2)
	notified := make(chan omorpc.Notification, 1)
	started := make(chan struct{})
	engine := ProviderLoginEngine{
		Client: providerRPCStub{call: func(context.Context, omorpc.Command) (*omorpc.Response, error) {
			return nil, errors.New("OAuth login used the shared session connection")
		}},
		DialAttach: func(context.Context) (ProviderRPCClient, error) {
			return providerRPCStub{
				call: func(_ context.Context, command omorpc.Command) (*omorpc.Response, error) {
					if _, ok := command.(omorpc.LoginStart); ok {
						close(started)
					}
					return &omorpc.Response{Success: true}, nil
				},
				events: events,
				notify: func(_ context.Context, n omorpc.Notification) error {
					notified <- n
					return nil
				},
			}, nil
		},
		Done: make(chan struct{}),
	}
	prompts := make(chan wscontract.ServerFrame, 1)
	manager := newTestProviderLoginManager(func(context.Context, string) (ProviderLoginEngine, func(), error) {
		return engine, func() {}, nil
	}, func(_ string, frame wscontract.ServerFrame) { prompts <- frame }, nil)
	result := make(chan error, 1)
	go func() {
		_, err := manager.LoginStart(t.Context(), auth.Principal{UserID: "alice"}, "provider-a")
		result <- err
	}()
	awaitProviderSignal(t, started)
	events <- providerEvent("extension_ui_request", `{"id":"select-7","method":"select","title":"Choose a region","options":["north","south"]}`)
	frame := awaitProviderValue(t, prompts).(wscontract.ProviderPromptFrame)
	if frame.Kind != "select" || frame.RequestID != "select-7" || len(frame.Options) != 2 {
		t.Fatalf("select prompt = %#v", frame)
	}
	if err := manager.Answer(t.Context(), wsbridge.ProviderPromptAnswer{
		Principal: auth.Principal{UserID: "alice"}, RequestID: "select-7", Value: "east",
	}); !errors.Is(err, ErrProviderPromptRefused) {
		t.Fatalf("unknown select label error = %v", err)
	}
	if err := manager.Answer(t.Context(), wsbridge.ProviderPromptAnswer{
		Principal: auth.Principal{UserID: "alice"}, RequestID: "select-7", Value: "south",
	}); err != nil {
		t.Fatal(err)
	}
	if notification := awaitProviderValue(t, notified); notification.(omorpc.ExtensionUIResponse).ID != "select-7" {
		t.Fatalf("select response = %#v", notification)
	}
	events <- providerEvent("auth_login_url", `{"provider":"provider-a","url":"https://auth.example/login"}`)
	if err := awaitProviderValue(t, result); err != nil {
		t.Fatal(err)
	}
	if err := manager.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestProviderLoginManagerCancelReleasesHeldEngine(t *testing.T) {
	started := make(chan struct{})
	events := make(chan *omorpc.Event)
	cancelCalled := make(chan struct{}, 1)
	released := make(chan struct{}, 1)
	engine := ProviderLoginEngine{
		Client: providerRPCStub{call: func(context.Context, omorpc.Command) (*omorpc.Response, error) {
			return nil, errors.New("OAuth login used the shared session connection")
		}},
		DialAttach: func(context.Context) (ProviderRPCClient, error) {
			return providerRPCStub{
				call: func(_ context.Context, command omorpc.Command) (*omorpc.Response, error) {
					switch command.(type) {
					case omorpc.LoginStart:
						close(started)
					case omorpc.LoginCancel:
						cancelCalled <- struct{}{}
						events <- providerEvent("auth_login_end", `{"provider":"provider-a","success":false}`)
					}
					return &omorpc.Response{Success: true}, nil
				},
				events: events,
			}, nil
		},
		Done: make(chan struct{}),
	}
	frames := make(chan wscontract.ServerFrame, 1)
	manager := newTestProviderLoginManager(func(context.Context, string) (ProviderLoginEngine, func(), error) {
		return engine, func() { released <- struct{}{} }, nil
	}, func(_ string, frame wscontract.ServerFrame) { frames <- frame }, nil)
	result := make(chan error, 1)
	go func() {
		_, err := manager.LoginStart(t.Context(), auth.Principal{UserID: "alice"}, "provider-a")
		result <- err
	}()
	awaitProviderSignal(t, started)
	if err := manager.Cancel(t.Context(), auth.Principal{UserID: "alice"}); err != nil {
		t.Fatal(err)
	}
	awaitProviderSignal(t, cancelCalled)
	awaitProviderSignal(t, released)
	if err := awaitProviderValue(t, result); !errors.Is(err, ErrProviderLogin) {
		t.Fatalf("cancelled login result = %v", err)
	}
	if frame := awaitProviderValue(t, frames); frame.(wscontract.ProviderLoginFrame).Success {
		t.Fatalf("cancel frame reports success: %#v", frame)
	}
}

func TestProviderLoginManagerRejectsConcurrentFlowForSameUser(t *testing.T) {
	started := make(chan struct{})
	events := make(chan *omorpc.Event)
	releases := make(chan struct{}, 2)
	dials := 0
	engine := ProviderLoginEngine{
		Client: providerRPCStub{call: func(context.Context, omorpc.Command) (*omorpc.Response, error) {
			return nil, errors.New("OAuth login used the shared session connection")
		}},
		DialAttach: func(context.Context) (ProviderRPCClient, error) {
			dials++
			return providerRPCStub{
				call: func(_ context.Context, command omorpc.Command) (*omorpc.Response, error) {
					switch command.(type) {
					case omorpc.LoginStart:
						close(started)
					case omorpc.LoginCancel:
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
		return engine, func() { releases <- struct{}{} }, nil
	}, func(string, wscontract.ServerFrame) {}, nil)
	result := make(chan error, 1)
	go func() {
		_, err := manager.LoginStart(t.Context(), auth.Principal{UserID: "alice"}, "provider-a")
		result <- err
	}()
	awaitProviderSignal(t, started)

	// A second flow cannot receive a provider-less extension prompt.
	if _, err := manager.LoginStart(t.Context(), auth.Principal{UserID: "alice"}, "provider-b"); !errors.Is(err, ErrProviderLoginConflict) {
		t.Fatalf("concurrent login error = %v", err)
	}
	awaitProviderSignal(t, releases)
	if dials != 2 {
		t.Fatalf("dedicated streams acquired = %d, want first and rejected flow", dials)
	}
	if err := manager.Cancel(t.Context(), auth.Principal{UserID: "alice"}); err != nil {
		t.Fatal(err)
	}
	awaitProviderValue(t, result)
}

func TestProviderLoginManagerUsesNativePromptIDOnRPCWire(t *testing.T) {
	// Given real omorpctest RPC connections and a scripted login response.
	dir, err := os.MkdirTemp("", "provider-login-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Error(err)
		}
	})
	daemon := omorpctest.New(dir)
	if err := daemon.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(daemon.Stop)
	dial := func() *omorpc.Client {
		client, err := omorpc.DialWithConfig(t.Context(), daemon.SocketPath(), omorpc.Config{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = client.Close() })
		return client
	}
	started := make(chan struct{})
	attached := dial()
	events := providerRPCStub{
		call: func(ctx context.Context, command omorpc.Command) (*omorpc.Response, error) {
			switch command.(type) {
			case omorpc.LoginStart:
				close(started)
				return &omorpc.Response{Success: true}, nil
			case omorpc.LoginCancel:
				return &omorpc.Response{Success: true}, nil
			default:
				return attached.Call(ctx, command)
			}
		},
		notify: func(ctx context.Context, notification omorpc.Notification) error {
			return attached.Notify(ctx, notification)
		},
		events: attached.Events(),
		close:  attached.Close,
	}
	prompts := make(chan wscontract.ServerFrame, 1)
	manager := newTestProviderLoginManager(func(context.Context, string) (ProviderLoginEngine, func(), error) {
		return ProviderLoginEngine{
			Client: providerRPCStub{call: func(context.Context, omorpc.Command) (*omorpc.Response, error) {
				return nil, errors.New("OAuth login used the shared session connection")
			}},
			DialAttach: func(context.Context) (ProviderRPCClient, error) {
				return events, nil
			},
			Done: make(chan struct{}),
		}, func() {}, nil
	}, func(_ string, frame wscontract.ServerFrame) { prompts <- frame }, nil)
	result := make(chan error, 1)
	go func() {
		_, err := manager.LoginStart(t.Context(), auth.Principal{UserID: "alice"}, "provider-a")
		result <- err
	}()
	awaitProviderSignal(t, started)

	// When the real RPC fixture emits a prompt and the browser answers it.
	daemon.Emit(map[string]any{
		"type": "extension_ui_request", "id": "native-wire-99", "method": "input", "title": "Code",
	})
	if frame := awaitProviderValue(t, prompts).(wscontract.ProviderPromptFrame); frame.RequestID != "native-wire-99" {
		t.Fatalf("prompt frame = %#v", frame)
	}
	if err := manager.Answer(t.Context(), wsbridge.ProviderPromptAnswer{
		Principal: auth.Principal{UserID: "alice"}, RequestID: "native-wire-99", Value: "wire-answer",
	}); err != nil {
		t.Fatal(err)
	}

	// Then the fixture observes an uncorrelated response using the native ID.
	if !daemon.AwaitRequestCount(omorpc.CmdExtensionUIResponse, 1, time.Second) {
		t.Fatal("extension_ui_response did not reach the RPC fixture")
	}
	request := daemon.LastRequest(omorpc.CmdExtensionUIResponse)
	if request["id"] != "native-wire-99" || request["type"] != omorpc.CmdExtensionUIResponse {
		t.Fatalf("wire prompt response = %#v", request)
	}
	daemon.Emit(map[string]any{
		"type": "auth_login_url", "provider": "provider-a", "url": "https://auth.example/login",
	})
	if err := awaitProviderValue(t, result); err != nil {
		t.Fatal(err)
	}
	if err := manager.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func awaitProviderSignal(t *testing.T, signal <-chan struct{}) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for provider event")
	}
}

func awaitProviderValue[T any](t *testing.T, values <-chan T) T {
	t.Helper()
	select {
	case value := <-values:
		return value
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for provider result")
		var zero T
		return zero
	}
}

func providerEvent(kind, raw string) *omorpc.Event {
	return &omorpc.Event{Type: kind, Raw: json.RawMessage(raw)}
}
