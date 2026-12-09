package api

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/auth"
	"github.com/DevNewbie1826/omo-webchat/internal/omorpc"
	"github.com/DevNewbie1826/omo-webchat/internal/wscontract"
)

func TestProviderLoginReturnsURLFromTheConnectionThatStartedOAuth(t *testing.T) {
	sharedCalls := make(chan omorpc.Command, 1)
	events := make(chan *omorpc.Event, 2)
	attachedStarts := make(chan struct{}, 1)
	engine := ProviderLoginEngine{
		Client: providerRPCStub{call: func(_ context.Context, command omorpc.Command) (*omorpc.Response, error) {
			sharedCalls <- command
			return nil, errors.New("OAuth login used the shared session connection")
		}},
		DialAttach: func(context.Context) (ProviderRPCClient, error) {
			return providerRPCStub{
				call: func(_ context.Context, command omorpc.Command) (*omorpc.Response, error) {
					if _, ok := command.(omorpc.LoginStart); !ok {
						return nil, errors.New("unexpected attached command")
					}
					attachedStarts <- struct{}{}
					events <- providerEvent("auth_login_url", `{"provider":"provider-a","url":"https://auth.example/login"}`)
					return &omorpc.Response{Success: true}, nil
				},
				events: events,
			}, nil
		},
		Done: make(chan struct{}),
	}
	completed := make(chan wscontract.ProviderLoginFrame, 1)
	manager := newTestProviderLoginManager(func(context.Context, string) (ProviderLoginEngine, func(), error) {
		return engine, func() {}, nil
	}, func(_ string, frame wscontract.ServerFrame) {
		if login, ok := frame.(wscontract.ProviderLoginFrame); ok {
			completed <- login
		}
	}, nil)

	started, err := manager.LoginStart(t.Context(), auth.Principal{UserID: "alice"}, "provider-a")
	var attachedStart bool
	select {
	case <-attachedStarts:
		attachedStart = true
	default:
	}
	if err != nil || started.URL != "https://auth.example/login" {
		t.Fatalf("login start = %q, %v; dedicated command sent=%t", started.URL, err, attachedStart)
	}
	select {
	case command := <-sharedCalls:
		t.Fatalf("shared session connection received OAuth command %T", command)
	default:
	}

	events <- providerEvent("auth_login_end", `{"provider":"provider-a","success":true}`)
	if login := awaitProviderValue(t, completed); !login.Success || login.Provider != "provider-a" {
		t.Fatalf("provider completion = %#v", login)
	}
	if err := manager.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestProviderLoginCancelKeepsTheLeaseUntilCompletion(t *testing.T) {
	events := make(chan *omorpc.Event, 3)
	cancelClients := make(chan string, 2)
	allowCancelReturn := make(chan struct{})
	var allowCancelOnce sync.Once
	released := make(chan struct{}, 1)
	started := make(chan struct{}, 1)
	rpcCall := func(client string, command omorpc.Command) (*omorpc.Response, error) {
		switch command.(type) {
		case omorpc.LoginStart:
			if client != "attached" {
				return nil, errors.New("OAuth login used the shared session connection")
			}
			started <- struct{}{}
			events <- providerEvent("auth_login_url", `{"provider":"provider-a","url":"https://auth.example/login"}`)
		case omorpc.LoginCancel:
			cancelClients <- client
			<-allowCancelReturn
		default:
			return nil, errors.New("unexpected provider command")
		}
		return &omorpc.Response{Success: true}, nil
	}
	engine := ProviderLoginEngine{
		Client: providerRPCStub{call: func(_ context.Context, command omorpc.Command) (*omorpc.Response, error) {
			return rpcCall("shared", command)
		}},
		DialAttach: func(context.Context) (ProviderRPCClient, error) {
			return providerRPCStub{
				call: func(_ context.Context, command omorpc.Command) (*omorpc.Response, error) {
					return rpcCall("attached", command)
				},
				events: events,
			}, nil
		},
		Done: make(chan struct{}),
	}
	manager := newTestProviderLoginManager(func(context.Context, string) (ProviderLoginEngine, func(), error) {
		return engine, func() { released <- struct{}{} }, nil
	}, nil, nil)
	t.Cleanup(func() {
		allowCancelOnce.Do(func() { close(allowCancelReturn) })
		_ = manager.Shutdown(context.Background())
	})

	if login, err := manager.LoginStart(t.Context(), auth.Principal{UserID: "alice"}, "provider-a"); err != nil ||
		login.URL != "https://auth.example/login" {
		t.Fatalf("login start = %q, %v", login.URL, err)
	}
	awaitProviderSignal(t, started)

	cancelCtx, cancelRequest := context.WithCancel(t.Context())
	cancelResult := make(chan error, 1)
	go func() {
		cancelResult <- manager.Cancel(cancelCtx, auth.Principal{UserID: "alice"})
	}()
	cancelClient := awaitProviderValue(t, cancelClients)
	cancelRequest()
	allowCancelOnce.Do(func() { close(allowCancelReturn) })
	cancelErr := awaitProviderValue(t, cancelResult)

	if cancelClient != "attached" {
		t.Errorf("login_cancel used %s RPC connection, want the dedicated event connection", cancelClient)
	}
	if !errors.Is(cancelErr, ErrProviderLogin) {
		t.Errorf("cancel result = %v, want request-context cancellation", cancelErr)
	}
	releasedBeforeEnd := false
	select {
	case <-released:
		releasedBeforeEnd = true
		t.Error("engine lease released before auth_login_end")
	default:
	}

	events <- providerEvent("auth_login_end", `{"provider":"provider-a","success":false}`)
	if !releasedBeforeEnd {
		awaitProviderSignal(t, released)
	}
}

func TestProviderLoginCancelWaitsForEndEventOnDedicatedConnection(t *testing.T) {
	events := make(chan *omorpc.Event, 3)
	cancelClients := make(chan string, 4)
	allowCancelReturn := make(chan struct{})
	var allowCancelOnce sync.Once
	released := make(chan struct{}, 1)
	started := make(chan struct{}, 1)
	cancelCall := func(client string, command omorpc.Command) (*omorpc.Response, error) {
		switch command.(type) {
		case omorpc.LoginStart:
			started <- struct{}{}
			events <- providerEvent("auth_login_url", `{"provider":"provider-a","url":"https://auth.example/login"}`)
		case omorpc.LoginCancel:
			cancelClients <- client
			<-allowCancelReturn
		}
		return &omorpc.Response{Success: true}, nil
	}
	engine := ProviderLoginEngine{
		Client: providerRPCStub{call: func(_ context.Context, command omorpc.Command) (*omorpc.Response, error) {
			return cancelCall("shared", command)
		}},
		DialAttach: func(context.Context) (ProviderRPCClient, error) {
			return providerRPCStub{
				call: func(_ context.Context, command omorpc.Command) (*omorpc.Response, error) {
					return cancelCall("attached", command)
				},
				events: events,
			}, nil
		},
		Done: make(chan struct{}),
	}
	manager := newTestProviderLoginManager(func(context.Context, string) (ProviderLoginEngine, func(), error) {
		return engine, func() { released <- struct{}{} }, nil
	}, nil, nil)
	t.Cleanup(func() {
		allowCancelOnce.Do(func() { close(allowCancelReturn) })
		_ = manager.Shutdown(context.Background())
	})

	if login, err := manager.LoginStart(t.Context(), auth.Principal{UserID: "alice"}, "provider-a"); err != nil ||
		login.URL != "https://auth.example/login" {
		t.Fatalf("login start = %q, %v", login.URL, err)
	}
	awaitProviderSignal(t, started)

	cancelCtx, cancelRequest := context.WithCancel(t.Context())
	cancelResult := make(chan error, 1)
	go func() {
		cancelResult <- manager.Cancel(cancelCtx, auth.Principal{UserID: "alice"})
	}()
	cancelClient := awaitProviderValue(t, cancelClients)
	cancelRequest()
	allowCancelOnce.Do(func() { close(allowCancelReturn) })
	cancelErr := awaitProviderValue(t, cancelResult)

	if cancelClient != "attached" {
		t.Errorf("login_cancel used %s RPC connection, want the dedicated event connection", cancelClient)
	}
	if !errors.Is(cancelErr, ErrProviderLogin) {
		t.Errorf("cancel result = %v, want request-context cancellation", cancelErr)
	}
	releasedBeforeEnd := false
	select {
	case <-released:
		releasedBeforeEnd = true
		t.Error("engine lease released before auth_login_end")
	default:
	}

	events <- providerEvent("auth_login_end", `{"provider":"provider-a","success":false}`)
	if !releasedBeforeEnd {
		awaitProviderSignal(t, released)
	}
}
