package wsbridge

import (
	"context"
	"fmt"
	"net/http/httptest"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/engines"
	"github.com/DevNewbie1826/omo-webchat/internal/omorpc"
	"github.com/DevNewbie1826/omo-webchat/internal/session"
)

func TestEngineCapacityAndOwnerFailuresUseStableErrorCodes(t *testing.T) {
	for _, test := range []struct {
		err            error
		projectOpenErr error
		code           string
	}{
		{err: engines.ErrCapacity, code: "engine_capacity"},
		{err: engines.ErrOwnerRequired, code: "engine_owner_required"},
		{err: fmt.Errorf("%w: locked", engines.ErrOwnerDisabled), code: "engine_owner_disabled"},
		{err: fmt.Errorf("%w: ensure user", engines.ErrProvisioning), code: "provisioning_failed"},
		{projectOpenErr: ErrEngineRestartRequired, code: "engine_restart_required"},
		{projectOpenErr: ErrProjectProvisioning, code: "start_failed"},
	} {
		t.Run(test.code, func(t *testing.T) {
			chatID := "engine-error-" + test.code
			h := newInPlaceBridgeHarness(t, chatID)
			client, err := omorpc.Dial(t.Context(), h.daemon.SocketPath())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = client.Close() })
			manager := session.NewManager(session.Config{
				Client: client, Store: (*CursorStore)(h.store),
				EngineFor: func(context.Context, string) (session.Engine, error) { return session.Engine{}, test.err },
			})
			t.Cleanup(func() { _ = manager.CloseAll(context.Background()) })
			server := httptest.NewServer(New(Config{
				Manager: manager, Store: h.store, Principal: LocalAdminForTests, Authorize: AllowAllForTests,
				PrepareChatVersion: func(context.Context, string, string) (uint64, error) {
					return 0, nil
				},
				PrepareProjectOpen: func(context.Context, ProjectOpenRequest) error {
					return test.projectOpenErr
				},
				ChatVersion: func(string) uint64 { return 0 },
			}))
			t.Cleanup(server.Close)

			conn, frames := (&inPlaceBridgeHarness{server: server}).connect(t)
			writeClient(t, conn, map[string]any{"type": "chat.create", "wsId": "ws-1", "chatId": chatID})
			if got := frames.next(t, "error"); got["code"] != test.code {
				t.Fatalf("chat.create error = %#v, want code %s", got, test.code)
			}
			if opens := h.daemon.OpenCount(); opens != 0 {
				t.Fatalf("opens = %d after the engine could not be resolved", opens)
			}
		})
	}
}
