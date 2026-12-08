//go:build unix || darwin || linux

package privhelper

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

func TestClient_Ping_rejects_oversized_supervisor_response(t *testing.T) {
	listener, path := listenSupervisor(t)
	defer listener.Close()
	go func() {
		conn, err := listener.AcceptUnix()
		if err != nil {
			return
		}
		defer conn.Close()
		if _, err := readRequest(conn); err != nil {
			return
		}
		line := strings.Repeat("x", privproto.MaxFrameBytes+1) + "\n"
		for len(line) > 0 {
			written, err := conn.Write([]byte(line))
			if err != nil {
				if !errors.Is(err, syscall.EPIPE) {
					t.Errorf("write oversized response: %v", err)
				}
				return
			}
			line = line[written:]
		}
	}()

	client := NewClient(path)
	defer client.Close()
	if err := client.Ping(context.Background()); !errors.Is(err, ErrMalformed) {
		t.Fatalf("Ping() error = %v, want ErrMalformed", err)
	}
}

func TestClient_Ping_rejects_success_with_error_payload(t *testing.T) {
	listener, path := listenSupervisor(t)
	defer listener.Close()
	go func() {
		conn, err := listener.AcceptUnix()
		if err != nil {
			return
		}
		defer conn.Close()
		req, err := readRequest(conn)
		if err == nil {
			err = writeResponse(conn, privproto.Response{ID: req.ID, OK: true, Error: &privproto.Error{
				Code: privproto.CodeFailed, Message: "misleading success",
			}})
		}
		if err != nil {
			t.Errorf("fake supervisor: %v", err)
		}
	}()

	client := NewClient(path)
	defer client.Close()
	if err := client.Ping(context.Background()); !errors.Is(err, ErrMalformed) {
		t.Fatalf("Ping() error = %v, want ErrMalformed", err)
	}
}

func TestClient_Ping_honors_socket_permissions(t *testing.T) {
	listener, path := listenSupervisor(t)
	defer listener.Close()
	if os.Geteuid() == 0 {
		served := make(chan error, 1)
		go func() {
			conn, err := listener.AcceptUnix()
			if err != nil {
				served <- err
				return
			}
			defer conn.Close()
			req, err := readRequest(conn)
			if err == nil {
				err = writeResponse(conn, privproto.Response{ID: req.ID, OK: true, Result: json.RawMessage(`{"pong":true}`)})
			}
			served <- err
		}()
		client := NewClient(path)
		defer client.Close()
		if err := client.Ping(context.Background()); err != nil {
			t.Fatalf("root Ping() error = %v", err)
		}
		if err := <-served; err != nil {
			t.Fatal(err)
		}
		return
	}
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	client := NewClient(path)
	defer client.Close()
	err := client.Ping(context.Background())
	if !errors.Is(err, ErrUnavailable) || !errors.Is(err, os.ErrPermission) {
		t.Fatalf("Ping() error = %v, want unavailable permission error", err)
	}
}

func TestClient_Ping_recovers_on_next_call_after_connection_interruption(t *testing.T) {
	listener, path := listenSupervisor(t)
	defer listener.Close()
	go func() {
		first, err := listener.AcceptUnix()
		if err != nil {
			return
		}
		if _, err := readRequest(first); err != nil {
			_ = first.Close()
			return
		}
		_ = first.Close()
		second, err := listener.AcceptUnix()
		if err != nil {
			return
		}
		defer second.Close()
		req, err := readRequest(second)
		if err == nil {
			err = writeResponse(second, privproto.Response{ID: req.ID, OK: true, Result: json.RawMessage(`{"pong":true}`)})
		}
		if err != nil {
			t.Errorf("fake supervisor: %v", err)
		}
	}()

	client := NewClient(path)
	defer client.Close()
	if err := client.Ping(context.Background()); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("interrupted Ping() error = %v, want ErrUnavailable", err)
	}
	if err := client.Ping(context.Background()); err != nil {
		t.Fatalf("Ping() after reconnect error = %v", err)
	}
}

func TestClient_Ping_correlates_concurrent_responses_by_id(t *testing.T) {
	const calls = 12
	listener, path := listenSupervisor(t)
	defer listener.Close()
	serverErr := make(chan error, calls)
	for range calls {
		go func() {
			conn, err := listener.AcceptUnix()
			if err != nil {
				serverErr <- err
				return
			}
			defer conn.Close()
			req, err := readRequest(conn)
			if err == nil {
				err = writeResponse(conn, privproto.Response{ID: req.ID, OK: true, Result: json.RawMessage(`{"pong":true}`)})
			}
			serverErr <- err
		}()
	}

	client := NewClient(path)
	defer client.Close()
	var callsDone sync.WaitGroup
	errorsByCall := make(chan error, calls)
	for range calls {
		callsDone.Add(1)
		go func() {
			defer callsDone.Done()
			errorsByCall <- client.Ping(context.Background())
		}()
	}
	callsDone.Wait()
	close(errorsByCall)
	for err := range errorsByCall {
		if err != nil {
			t.Errorf("Ping() error = %v", err)
		}
	}
	for range calls {
		if err := <-serverErr; err != nil {
			t.Fatal(fmt.Errorf("fake supervisor: %w", err))
		}
	}
}
