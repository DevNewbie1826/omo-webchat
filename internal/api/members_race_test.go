package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/identity"
)

func TestProjectMembersConcurrentDemotionsRecheckRoleUnderLock(t *testing.T) {
	f := newAuthzFixture(t)
	for _, userID := range []string{"second-owner", "steady-owner"} {
		if err := f.identities.PutUser(identity.User{ID: userID}); err != nil {
			t.Fatal(err)
		}
		if err := f.identities.PutGrant(identity.Grant{ProjectID: "ws-matrix", Principal: "user:" + userID, Role: identity.RoleOwner}); err != nil {
			t.Fatal(err)
		}
	}
	token, err := f.server.sessions.Create(t.Context(), "second-owner")
	if err != nil {
		t.Fatal(err)
	}
	handler := f.server.Handler()
	start := make(chan struct{})
	statuses := make(chan int, 2)
	var group sync.WaitGroup
	for _, attempt := range []struct{ token, target string }{
		{f.tokens["owner"], "/api/workspaces/ws-matrix/members/user%3Asecond-owner"},
		{token, "/api/workspaces/ws-matrix/members/user%3Aowner"},
	} {
		group.Add(1)
		go func() {
			defer group.Done()
			<-start
			request := httptest.NewRequest(http.MethodPatch, attempt.target, strings.NewReader(`{"role":"editor"}`))
			statuses <- memberRequest(handler, attempt.token, request).Code
		}()
	}
	close(start)
	group.Wait()
	close(statuses)
	successes := 0
	for status := range statuses {
		if status == http.StatusOK {
			successes++
		} else if status != http.StatusForbidden {
			t.Errorf("demotion status = %d, want 200 or 403", status)
		}
	}
	if successes != 1 {
		t.Fatalf("concurrent owner demotions succeeded %d times, want exactly once", successes)
	}
}
