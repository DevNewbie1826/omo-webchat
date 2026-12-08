//go:build unix || darwin || linux

package privhelper

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

func TestClient_Ping_returns_success_from_supervisor(t *testing.T) {
	listener, path := listenSupervisor(t)
	defer listener.Close()
	served := make(chan error, 1)
	go func() {
		conn, err := listener.AcceptUnix()
		if err != nil {
			served <- err
			return
		}
		defer conn.Close()
		req, err := readRequest(conn)
		if err == nil && req.Op != privproto.OpPing {
			err = fmt.Errorf("request op = %q, want %q", req.Op, privproto.OpPing)
		}
		if err == nil {
			err = writeResponse(conn, privproto.Response{ID: req.ID, OK: true, Result: json.RawMessage(`{"pong":true}`)})
		}
		served <- err
	}()

	client := NewClient(path)
	defer client.Close()
	if err := client.Ping(context.Background()); err != nil {
		t.Fatalf("Ping() error = %v", err)
	}
	if err := <-served; err != nil {
		t.Fatal(err)
	}
}

func TestClient_Ping_returns_typed_rejection(t *testing.T) {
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
			err = writeResponse(conn, privproto.Response{ID: req.ID, Error: &privproto.Error{
				Code: privproto.CodeRejected, Message: "request denied",
			}})
		}
		if err != nil {
			t.Errorf("fake supervisor: %v", err)
		}
	}()

	client := NewClient(path)
	defer client.Close()
	err := client.Ping(context.Background())
	if !errors.Is(err, ErrRejected) {
		t.Fatalf("Ping() error = %v, want ErrRejected", err)
	}
}

func TestClient_Ping_stops_when_context_is_cancelled(t *testing.T) {
	listener, path := listenSupervisor(t)
	defer listener.Close()
	received := make(chan struct{})
	release := make(chan struct{})
	go func() {
		conn, err := listener.AcceptUnix()
		if err != nil {
			return
		}
		defer conn.Close()
		if _, err := readRequest(conn); err == nil {
			close(received)
			<-release
		}
	}()

	ctx, cancel := context.WithCancel(context.Background())
	client := NewClient(path)
	defer client.Close()
	result := make(chan error, 1)
	go func() { result <- client.Ping(ctx) }()
	select {
	case <-received:
	case <-time.After(time.Second):
		t.Fatal("supervisor did not receive the ping request")
	}
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Ping() error = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Ping() remained blocked after context cancellation")
	}
	close(release)
}

func TestClient_Ping_rejects_malformed_response(t *testing.T) {
	listener, path := listenSupervisor(t)
	defer listener.Close()
	go func() {
		conn, err := listener.AcceptUnix()
		if err != nil {
			return
		}
		defer conn.Close()
		if _, err := readRequest(conn); err == nil {
			_, _ = conn.Write([]byte("{malformed}\n"))
		}
	}()

	client := NewClient(path)
	defer client.Close()
	if err := client.Ping(context.Background()); !errors.Is(err, ErrMalformed) {
		t.Fatalf("Ping() error = %v, want ErrMalformed", err)
	}
}

func TestClient_Ping_reports_missing_socket_path(t *testing.T) {
	path := filepath.Join(shortTempDir(t), "missing.sock")
	client := NewClient(path)
	defer client.Close()

	err := client.Ping(context.Background())
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("Ping() error = %v, want ErrUnavailable", err)
	}
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Ping() error = %v, want os.ErrNotExist", err)
	}
	if !strings.Contains(err.Error(), path) {
		t.Fatalf("Ping() error %q does not name socket path %q", err, path)
	}
}

func TestClient_Events_resubscribes_after_supervisor_reconnect(t *testing.T) {
	listener, path := listenSupervisor(t)
	defer listener.Close()
	accepted := make(chan *net.UnixConn, 2)
	go func() {
		for range 2 {
			conn, err := listener.AcceptUnix()
			if err != nil {
				return
			}
			accepted <- conn
		}
	}()

	client := NewClient(path)
	defer client.Close()
	events := client.Events()
	first := receiveConn(t, accepted)
	assertSubscribe(t, first)
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	second := receiveConn(t, accepted)
	defer second.Close()
	assertSubscribe(t, second)
	event := privproto.Event{Event: privproto.EventEngineExited, Data: json.RawMessage(`{"engineId":"0123456789abcdef0123456789abcdef"}`)}
	if err := writeResponse(second, event); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-events:
		if got.Event != privproto.EventEngineExited {
			t.Fatalf("event = %q, want %q", got.Event, privproto.EventEngineExited)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("event stream did not resume after resubscription")
	}
}

func listenSupervisor(t *testing.T) (*net.UnixListener, string) {
	t.Helper()
	path := filepath.Join(shortTempDir(t), "supervisor.sock")
	addr := &net.UnixAddr{Name: path, Net: "unix"}
	listener, err := net.ListenUnix("unix", addr)
	if err != nil {
		t.Fatal(err)
	}
	return listener, path
}

func shortTempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "ph-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Errorf("remove temporary socket directory: %v", err)
		}
	})
	return dir
}

func readRequest(conn *net.UnixConn) (privproto.Request, error) {
	var req privproto.Request
	err := json.NewDecoder(bufio.NewReader(conn)).Decode(&req)
	return req, err
}

func writeResponse(conn *net.UnixConn, response any) error {
	line, err := json.Marshal(response)
	if err != nil {
		return err
	}
	line = append(line, '\n')
	_, err = conn.Write(line)
	return err
}

func receiveConn(t *testing.T, accepted <-chan *net.UnixConn) *net.UnixConn {
	t.Helper()
	select {
	case conn := <-accepted:
		return conn
	case <-time.After(2 * time.Second):
		t.Fatal("supervisor did not reconnect")
		return nil
	}
}

func assertSubscribe(t *testing.T, conn *net.UnixConn) {
	t.Helper()
	req, err := readRequest(conn)
	if err != nil {
		t.Fatal(err)
	}
	if req.Op != privproto.OpSubscribe {
		t.Fatalf("request op = %q, want %q", req.Op, privproto.OpSubscribe)
	}
	if err := writeResponse(conn, privproto.Response{ID: req.ID, OK: true, Result: json.RawMessage(`{}`)}); err != nil {
		t.Fatal(err)
	}
}
