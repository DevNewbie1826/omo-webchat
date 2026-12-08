package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/identity"
)

func TestConcurrentInviteLinkRedemptionsHaveExactlyOneWinner(t *testing.T) {
	fixture := newAuthzFixture(t)
	firstUser := inviteUser(t, fixture, identity.User{ID: "first", Email: "first@example.com", EmailVerified: true})
	secondUser := inviteUser(t, fixture, identity.User{ID: "second", Email: "second@example.com", EmailVerified: true})
	invite := createProjectInvite(t, fixture, projectInviteInput{Link: true})
	handler := fixture.server.Handler()
	start := make(chan struct{})
	statuses := make(chan int, 2)
	var group sync.WaitGroup

	for _, userToken := range []string{firstUser, secondUser} {
		group.Add(1)
		go func() {
			defer group.Done()
			<-start
			body, err := json.Marshal(redeemInviteBody{Token: invite.Token})
			if err != nil {
				statuses <- http.StatusInternalServerError
				return
			}
			request := httptest.NewRequest(http.MethodPost, "/api/invites/redeem", bytes.NewReader(body))
			response := serveAs(handler, userToken, request)
			statuses <- response.Code
		}()
	}
	close(start)
	group.Wait()
	close(statuses)

	successes, gone := 0, 0
	for status := range statuses {
		switch status {
		case http.StatusOK:
			successes++
		case http.StatusGone:
			gone++
		default:
			t.Errorf("concurrent invite redemption status = %d, want 200 or 410", status)
		}
	}
	if successes != 1 || gone != 1 {
		t.Fatalf("concurrent link redemptions returned %d successes and %d gone, want one each", successes, gone)
	}
}
