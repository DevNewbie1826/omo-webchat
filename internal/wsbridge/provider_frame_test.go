package wsbridge

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/auth"
	"github.com/DevNewbie1826/omo-webchat/internal/cursorstore"
	"github.com/DevNewbie1826/omo-webchat/internal/omorpc"
	"github.com/DevNewbie1826/omo-webchat/internal/omorpc/omorpctest"
	"github.com/DevNewbie1826/omo-webchat/internal/session"
	"github.com/DevNewbie1826/omo-webchat/internal/wscontract"
	"github.com/lxzan/gws"
)

func TestProviderAnswerRoutesWithoutBoundChat(t *testing.T) {
	principal := auth.Principal{UserID: "user-a"}
	var gotPrincipal auth.Principal
	var gotRequestID, gotValue string
	h := New(Config{
		ProviderAnswer: func(_ context.Context, answer ProviderPromptAnswer) error {
			gotPrincipal, gotRequestID, gotValue = answer.Principal, answer.RequestID, answer.Value
			return nil
		},
	})
	conn := &connection{
		bridge:    h,
		principal: principal,
		ctx:       context.Background(),
		hello:     true,
	}

	conn.route([]byte(`{"type":"provider.answer","requestId":"pending-1","value":"answer"}`))

	if gotPrincipal != principal || gotRequestID != "pending-1" || gotValue != "answer" {
		t.Fatalf("provider answer callback got principal=%#v requestId=%q value=%q", gotPrincipal, gotRequestID, gotValue)
	}
}

func TestBroadcastProviderFrameTargetsOnlyUserSockets(t *testing.T) {
	dir, err := os.MkdirTemp("", "ws-provider-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	daemon := omorpctest.New(dir)
	if err := daemon.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(daemon.Stop)
	client, err := omorpc.Dial(t.Context(), daemon.SocketPath())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	store, err := cursorstore.Open(filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	manager := session.NewManager(session.Config{Client: client, Store: (*CursorStore)(store)})
	t.Cleanup(func() { _ = manager.CloseAll(context.Background()) })
	h := New(Config{
		Manager: manager,
		Store:   store,
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		Principal: func(r *http.Request) (auth.Principal, bool) {
			userID := r.Header.Get("X-Test-User")
			return auth.Principal{UserID: userID}, userID != ""
		},
	})
	server := httptest.NewServer(h)
	t.Cleanup(server.Close)

	connect := func(userID string) (*gws.Conn, *collector) {
		frames := &collector{notify: make(chan struct{}, 8)}
		conn, _, err := gws.NewClient(frames, &gws.ClientOption{
			Addr:          "ws" + strings.TrimPrefix(server.URL, "http"),
			RequestHeader: http.Header{"X-Test-User": []string{userID}},
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.WriteClose(1000, nil) })
		go conn.ReadLoop()
		frames.next(t, "hello")
		writeClient(t, conn, map[string]any{"type": "hello", "version": 4})
		return conn, frames
	}

	_, target := connect("user-a")
	_, other := connect("user-b")
	h.BroadcastProviderFrame("user-a", wscontract.ProviderPromptFrame{
		Type: "provider.prompt", Provider: "openai", RequestID: "pending-1",
		Kind: "secret", Message: "API key", Options: nil,
	})

	if got := target.next(t, "provider.prompt"); got["requestId"] != "pending-1" {
		t.Fatalf("target frame = %v", got)
	}
	deadline := time.NewTimer(100 * time.Millisecond)
	defer deadline.Stop()
	for {
		other.mu.Lock()
		for _, frame := range other.decoded {
			if frame.typ == "provider.prompt" {
				other.mu.Unlock()
				t.Fatalf("other user's socket received provider frame: %+v", frame)
			}
		}
		notify := other.notify
		other.mu.Unlock()
		select {
		case <-notify:
		case <-deadline.C:
			return
		}
	}
}
