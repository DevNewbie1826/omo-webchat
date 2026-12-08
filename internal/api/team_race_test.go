package api

import (
	"net/http"
	"sync"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/identity"
)

func TestConcurrentTeamManagerDemotionAndRemovalAreSerialized(t *testing.T) {
	f := newAuthzFixture(t)
	for _, id := range []string{"manager-a", "manager-b"} {
		if err := f.identities.PutUser(identity.User{ID: id}); err != nil {
			t.Fatal(err)
		}
	}
	managerA, err := f.server.sessions.Create(t.Context(), "manager-a")
	if err != nil {
		t.Fatal(err)
	}
	managerB, err := f.server.sessions.Create(t.Context(), "manager-b")
	if err != nil {
		t.Fatal(err)
	}
	handler := f.server.Handler()
	created := teamCall(handler, teamCallInput{token: f.tokens["owner"], method: http.MethodPost, path: "/api/teams", body: `{"name":"Platform"}`})
	if created.Code != http.StatusCreated {
		t.Fatalf("create team = %d %s, want 201", created.Code, created.Body.String())
	}
	team := teamID(t, created)
	for _, id := range []string{"manager-a", "manager-b"} {
		if added := teamCall(handler, teamCallInput{token: f.tokens["owner"], method: http.MethodPost, path: "/api/teams/" + team + "/members/" + id, body: `{"role":"manager"}`}); added.Code != http.StatusCreated {
			t.Fatalf("add manager %s = %d %s, want 201", id, added.Code, added.Body.String())
		}
	}
	start := make(chan struct{})
	statuses := make(chan int, 2)
	var group sync.WaitGroup
	for _, attempt := range []teamCallInput{
		{token: managerA, method: http.MethodPatch, path: "/api/teams/" + team + "/members/manager-b", body: `{"role":"member"}`},
		{token: managerB, method: http.MethodDelete, path: "/api/teams/" + team + "/members/manager-a"},
	} {
		group.Add(1)
		go func() {
			defer group.Done()
			<-start
			statuses <- teamCall(handler, attempt).Code
		}()
	}
	close(start)
	group.Wait()
	close(statuses)
	successes := 0
	for status := range statuses {
		if status == http.StatusOK || status == http.StatusNoContent {
			successes++
		} else if status != http.StatusForbidden {
			t.Errorf("manager race status = %d, want success or 403", status)
		}
	}
	if successes != 1 {
		t.Fatalf("concurrent manager changes succeeded %d times, want exactly one", successes)
	}
}
