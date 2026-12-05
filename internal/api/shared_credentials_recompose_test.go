package api

import (
	"context"
	"net/http"
	"testing"
)

type sharedCredentialRecomposeController struct {
	ResourceController
	users []string
	calls int
}

func (r *sharedCredentialRecomposeController) RecomposeAll(context.Context) ([]string, error) {
	r.calls++
	return append([]string(nil), r.users...), nil
}

type sharedCredentialRestartRecorder struct {
	users []string
}

func (r *sharedCredentialRestartRecorder) RequestRestart(_ context.Context, userID string) (bool, bool, error) {
	r.users = append(r.users, userID)
	return false, false, nil
}

func TestSharedCredentialChangesRecomposeAndRestartProvisionedUsers(t *testing.T) {
	fixture := newSharedCredentialFixture(t)
	resources := &sharedCredentialRecomposeController{users: []string{"alice", "bob"}}
	restarter := &sharedCredentialRestartRecorder{}
	fixture.server.resources = resources
	fixture.server.resourceRestarter = restarter
	handler := fixture.server.Handler()

	put := adminRequest(handler, fixture.tokens["admin"], http.MethodPut,
		"/api/admin/shared-credentials/openai",
		`{"apiKey":"shared-key","baseUrl":"https://api.example.test/v1","audience":"all"}`)
	if put.Code != http.StatusOK {
		t.Fatalf("PUT = %d %s, want 200", put.Code, put.Body.String())
	}
	if resources.calls != 1 || len(restarter.users) != 2 ||
		restarter.users[0] != "alice" || restarter.users[1] != "bob" {
		t.Fatalf("after PUT: recompose calls=%d restart users=%v", resources.calls, restarter.users)
	}

	get := adminRequest(handler, fixture.tokens["admin"], http.MethodGet,
		"/api/admin/shared-credentials/openai", "")
	if get.Code != http.StatusOK || resources.calls != 1 || len(restarter.users) != 2 {
		t.Fatalf("GET = %d; recompose calls=%d restart users=%v", get.Code, resources.calls, restarter.users)
	}

	deleted := adminRequest(handler, fixture.tokens["admin"], http.MethodDelete,
		"/api/admin/shared-credentials/openai", "")
	if deleted.Code != http.StatusNoContent {
		t.Fatalf("DELETE = %d %s, want 204", deleted.Code, deleted.Body.String())
	}
	if resources.calls != 2 || len(restarter.users) != 4 ||
		restarter.users[2] != "alice" || restarter.users[3] != "bob" {
		t.Fatalf("after DELETE: recompose calls=%d restart users=%v", resources.calls, restarter.users)
	}
}
