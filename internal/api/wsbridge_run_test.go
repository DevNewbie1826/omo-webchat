package api

import (
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/identity"
)

func TestRunWebSocketBridgeWiresPrincipalAndProjectAuthorization(t *testing.T) {
	f := newWSAuthzFixture(t)
	if got := f.server.wsRole("admin", ""); got != identity.RoleOwner {
		t.Fatalf("admin role on an unassigned live session = %v, want owner", got)
	}
	if got := f.server.wsRole("outsider", ""); got != identity.RoleNone {
		t.Fatalf("outsider role on an unassigned live session = %v, want none", got)
	}

	owner, ownerFrames := f.connect(t, "owner")
	if got := f.create(t, owner, ownerFrames, "chat-owned"); got != wsReady {
		t.Fatalf("owner create = %s, want %s", got, wsReady)
	}

	outsider, outsiderFrames := f.connect(t, "outsider")
	if got := f.create(t, outsider, outsiderFrames, "chat-owned"); got != wsHidden {
		t.Fatalf("outsider create = %s, want %s", got, wsHidden)
	}
}
