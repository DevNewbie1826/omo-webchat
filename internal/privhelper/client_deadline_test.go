//go:build unix || darwin || linux

package privhelper

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

func TestClient_Ping_returns_deadline_exceeded_when_supervisor_never_replies(t *testing.T) {
	listener, path := listenSupervisor(t)
	defer listener.Close()
	requests, release := holdSupervisorRequest(listener)
	defer release()

	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	client := NewClient(path)
	defer client.Close()
	result := make(chan error, 1)
	go func() { result <- client.Ping(ctx) }()
	select {
	case <-requests:
	case <-time.After(time.Second):
		t.Fatal("supervisor did not receive request")
	}
	select {
	case err := <-result:
		if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrUnavailable) {
			t.Fatalf("Ping() error = %v, want context.DeadlineExceeded", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Ping() remained blocked after caller deadline")
	}
}

func TestClient_Ping_sends_default_timeout_without_caller_deadline(t *testing.T) {
	listener, path := listenSupervisor(t)
	defer listener.Close()
	requests, release := holdSupervisorRequest(listener)
	defer release()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	client := NewClient(path)
	defer client.Close()
	result := make(chan error, 1)
	go func() { result <- client.Ping(ctx) }()
	select {
	case req := <-requests:
		if req.TimeoutMs < privproto.DefaultTimeoutMs-100 || req.TimeoutMs > privproto.DefaultTimeoutMs {
			t.Fatalf("timeoutMs = %d, want close to default %d", req.TimeoutMs, privproto.DefaultTimeoutMs)
		}
	case <-time.After(time.Second):
		t.Fatal("supervisor did not receive request")
	}
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Ping() error = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Ping() remained blocked after cancellation")
	}
}

func TestClient_Ping_returns_canceled_when_silent_supervisor_keeps_connection_open(t *testing.T) {
	listener, path := listenSupervisor(t)
	defer listener.Close()
	requests, release := holdSupervisorRequest(listener)
	defer release()

	ctx, cancel := context.WithCancel(context.Background())
	client := NewClient(path)
	defer client.Close()
	result := make(chan error, 1)
	go func() { result <- client.Ping(ctx) }()
	select {
	case <-requests:
	case <-time.After(time.Second):
		t.Fatal("supervisor did not receive request")
	}
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) || errors.Is(err, ErrUnavailable) {
			t.Fatalf("Ping() error = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Ping() remained blocked after cancellation")
	}
}

func holdSupervisorRequest(listener *net.UnixListener) (<-chan privproto.Request, func()) {
	requests := make(chan privproto.Request, 1)
	release := make(chan struct{})
	go func() {
		conn, err := listener.AcceptUnix()
		if err != nil {
			return
		}
		defer conn.Close()
		request, err := readRequest(conn)
		if err != nil {
			return
		}
		requests <- request
		<-release
	}()
	return requests, func() { close(release) }
}
