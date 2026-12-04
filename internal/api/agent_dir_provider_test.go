package api

import (
	"encoding/json"
	"net/http"
	"os"
	"testing"
)

func TestProvidersUseAuthenticatedUsersAgentDirectory(t *testing.T) {
	fixture := newAuthzFixture(t)
	fixture.server.cfg.MultiUser = true
	agentDir := provisionAgentHome(t, fixture.identities, "follower", t.TempDir())
	fallbackDir := t.TempDir()
	t.Setenv("OMO_CODING_AGENT_DIR", fallbackDir)
	if err := os.Rename(agentDir, agentDir+".unavailable"); err != nil {
		t.Fatal(err)
	}

	response := adminRequest(fixture.server.Handler(), fixture.tokens["follower"], http.MethodGet, "/api/providers", "")
	if response.Code != http.StatusOK {
		t.Fatalf("provider list = %d %s, want 200", response.Code, response.Body.String())
	}
	var providers []providerStatus
	if err := json.Unmarshal(response.Body.Bytes(), &providers); err != nil {
		t.Fatal(err)
	}
	if len(providers) != 1 || providers[0].ID != "omo" || providers[0].Available {
		t.Fatalf("provider availability = %+v, want Omo unavailable from the caller's missing agent directory", providers)
	}
}
