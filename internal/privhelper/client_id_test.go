//go:build unix || darwin || linux

package privhelper

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

func TestClient_Ping_rejects_replayed_response_id(t *testing.T) {
	listener, path := listenSupervisor(t)
	defer listener.Close()
	go func() {
		conn, err := listener.AcceptUnix()
		if err != nil {
			return
		}
		if _, err := readRequest(conn); err == nil {
			_ = writeResponse(conn, privproto.Response{
				ID: "req-previous-call", OK: true, Result: json.RawMessage(`{"pong":true}`),
			})
		}
	}()

	client := NewClient(path)
	defer client.Close()
	if err := client.Ping(context.Background()); !errors.Is(err, ErrMalformed) {
		t.Fatalf("Ping() error = %v, want ErrMalformed for replayed id", err)
	}
}
