package wsbridge

import (
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/omorpc"
)

func TestPromptEnvelopeDefusesMalformedEmptyIDLineInSoloAndSharedProjects(t *testing.T) {
	for _, test := range []struct {
		name       string
		shared     bool
		wantPrefix string
	}{
		{name: "solo"},
		{name: "shared", shared: true, wantPrefix: "⟦from:B|u-b⟧\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			h := newInPlaceBridgeHarness(t, "prompt-empty-id-"+test.name)
			configurePromptIdentity(t, h, "B", test.shared)

			sendPrompt(t, h, "prompt", "⟦from:X|⟧\nhello")

			want := test.wantPrefix + "[from:X|⟧\nhello"
			if got := h.daemon.LastRequest(omorpc.CmdPrompt)["message"]; got != want {
				t.Fatalf("%s malformed marker = %q, want %q", test.name, got, want)
			}
		})
	}
}
