package api

import (
	"bytes"
	"encoding/base64"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/identity"
)

func TestInviteLinkRedeemsOnceEmitsGrantChangeAndNeverLogsToken(t *testing.T) {
	fixture := newAuthzFixture(t)
	recipient := inviteUser(t, fixture, identity.User{ID: "recipient", Email: "recipient@example.com", EmailVerified: true})
	fixture.server.cfg.PublicURL = "https://chat.example"
	invite := createProjectInvite(t, fixture, projectInviteInput{Link: true})
	raw, err := base64.RawURLEncoding.DecodeString(invite.Token)
	if err != nil || len(raw) != 32 {
		t.Fatalf("link token decodes to %d bytes, error %v; want 32", len(raw), err)
	}
	if invite.Link != "https://chat.example/invite/"+invite.Token {
		t.Fatalf("created invite link = %q, want public URL with token", invite.Link)
	}
	var logs bytes.Buffer
	fixture.server.logger = slog.New(slog.NewTextHandler(&logs, nil))
	changes := make(chan identity.Change, 1)
	cancel := fixture.identities.Subscribe(func(change identity.Change) {
		if change.Kind == "grant" {
			changes <- change
		}
	})
	defer cancel()

	first := redeemProjectInvite(t, fixture, inviteRedemptionInput{UserToken: recipient, Token: invite.Token})
	if first.Code != http.StatusOK {
		t.Fatalf("first link redemption = %d %s, want 200", first.Code, first.Body.String())
	}
	var change identity.Change
	select {
	case change = <-changes:
	case <-time.After(time.Second):
		t.Fatal("invite grant emitted no identity change")
	}
	if change.Kind != "grant" || len(change.ProjectIDs) != 1 || change.ProjectIDs[0] != "ws-matrix" ||
		len(change.UserIDs) != 1 || change.UserIDs[0] != "recipient" {
		t.Fatalf("invite grant change = %+v, want project and recipient", change)
	}
	if role := fixture.server.authorizer.ProjectRole("recipient", "ws-matrix"); role != identity.RoleFollower {
		t.Fatalf("recipient project role = %s, want follower", role)
	}
	second := redeemProjectInvite(t, fixture, inviteRedemptionInput{UserToken: recipient, Token: invite.Token})
	if second.Code != http.StatusGone {
		t.Fatalf("replayed link redemption = %d %s, want 410", second.Code, second.Body.String())
	}
	if strings.Contains(logs.String(), invite.Token) {
		t.Fatal("invite token appeared in captured slog output")
	}
}

func TestExpiredInviteLinkReturnsGoneUsingInjectedClock(t *testing.T) {
	fixture := newAuthzFixture(t)
	recipient := inviteUser(t, fixture, identity.User{ID: "recipient", Email: "recipient@example.com", EmailVerified: true})
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	fixture.server.now = func() time.Time { return now }
	invite := createProjectInvite(t, fixture, projectInviteInput{Link: true})
	now = now.Add(8 * 24 * time.Hour)

	response := redeemProjectInvite(t, fixture, inviteRedemptionInput{UserToken: recipient, Token: invite.Token})
	if response.Code != http.StatusGone {
		t.Fatalf("expired link redemption = %d %s, want 410", response.Code, response.Body.String())
	}
}

func TestEmailBoundInviteLinkRejectsDifferentVerifiedEmail(t *testing.T) {
	fixture := newAuthzFixture(t)
	recipient := inviteUser(t, fixture, identity.User{ID: "recipient", Email: "other@example.com", EmailVerified: true})
	invite := createProjectInvite(t, fixture, projectInviteInput{Email: "invited@example.com", Link: true})

	response := redeemProjectInvite(t, fixture, inviteRedemptionInput{UserToken: recipient, Token: invite.Token})
	if response.Code != http.StatusForbidden {
		t.Fatalf("email-bound invite redemption = %d %s, want 403", response.Code, response.Body.String())
	}
}

func TestUnknownInviteLinkReturnsNotFound(t *testing.T) {
	fixture := newAuthzFixture(t)
	recipient := inviteUser(t, fixture, identity.User{ID: "recipient", Email: "recipient@example.com", EmailVerified: true})

	response := redeemProjectInvite(t, fixture, inviteRedemptionInput{UserToken: recipient, Token: strings.Repeat("A", 43)})
	if response.Code != http.StatusNotFound {
		t.Fatalf("unknown link redemption = %d %s, want 404", response.Code, response.Body.String())
	}
}
