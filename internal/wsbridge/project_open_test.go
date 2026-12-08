package wsbridge

import (
	"context"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/auth"
)

func TestPrepareProjectOpen_passesTheAuthenticatedOpener(t *testing.T) {
	var got ProjectOpenRequest
	bridge := &Handler{cfg: Config{
		PrepareProjectOpen: func(_ context.Context, request ProjectOpenRequest) error {
			got = request
			return nil
		},
	}}
	connection := &connection{bridge: bridge, principal: auth.Principal{UserID: "opener"}}

	if !connection.prepareProjectOpen(t.Context(), "ws-project", "chat-owned") {
		t.Fatal("project open preflight rejected a ready project")
	}
	if got != (ProjectOpenRequest{ProjectID: "ws-project", ChatID: "chat-owned", UserID: "opener"}) {
		t.Fatalf("project open request = %+v", got)
	}
}
