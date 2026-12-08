//go:build unix || darwin || linux

package api

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/accounts"
	"github.com/DevNewbie1826/omo-webchat/internal/auth"
	"github.com/DevNewbie1826/omo-webchat/internal/config"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/privhelper"
	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

func TestProjectProvisioning_realHTTPHandlersThroughCurl(t *testing.T) {
	for _, scenario := range []struct {
		name     string
		failACL  bool
		final    identity.ProjectProvisioningState
		chatCode int
	}{
		{name: "ready", final: identity.ProjectProvisioningReady},
		{name: "ACL failure", failACL: true, final: identity.ProjectProvisioningFailed, chatCode: http.StatusConflict},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			harness := newProjectProvisioningHTTPHarness(t, scenario.failACL)
			server := httptest.NewServer(harness.server.Handler())
			defer server.Close()
			type projectStateChange struct {
				id    string
				state identity.ProjectProvisioningState
			}
			state := make(chan projectStateChange, 8)
			harness.identities.Subscribe(func(change identity.Change) {
				for _, projectID := range change.ProjectIDs {
					if project, ok := harness.identities.ProjectSettings(projectID); ok {
						select {
						case state <- projectStateChange{id: projectID, state: project.Provisioning}:
						default:
						}
					}
				}
			})

			createOutput := curlHTTP(t, server.URL, harness.token, http.MethodPost, "/api/workspaces",
				`{"name":"Curl project","path":"`+filepath.Join(harness.root, "curl-project")+`"}`)
			var created struct {
				ID     string `json:"id"`
				Status string `json:"status"`
			}
			if err := json.Unmarshal(curlBody(createOutput), &created); err != nil {
				t.Fatalf("create curl output %q: %v", createOutput, err)
			}
			if !strings.HasPrefix(createOutput, "HTTP/1.1 201") || created.Status != "provisioning" {
				t.Fatalf("curl create response = %s; want 201 provisioning", createOutput)
			}
			t.Logf("curl -i create transcript:\n%s", createOutput)

			for {
				select {
				case update := <-state:
					if update.id == created.ID && update.state == scenario.final {
						goto finalState
					}
				case <-time.After(time.Second):
					t.Fatalf("project %s did not reach %s", created.ID, scenario.final)
				}
			}

		finalState:
			listOutput := curlHTTP(t, server.URL, harness.token, http.MethodGet, "/api/workspaces", "")
			t.Logf("curl -i workspace status transcript:\n%s", listOutput)
			if !strings.Contains(listOutput, `"status":"`+string(scenario.final)+`"`) {
				t.Fatalf("workspace list did not show state %q: %s", scenario.final, listOutput)
			}
			if scenario.failACL {
				chatOutput := curlHTTP(t, server.URL, harness.token, http.MethodPost,
					"/api/workspaces/"+created.ID+"/chats", `{}`)
				if !strings.HasPrefix(chatOutput, "HTTP/1.1 409") || !strings.Contains(chatOutput, `"code":"project_provisioning"`) {
					t.Fatalf("chat create after ACL failure = %s; want 409 project_provisioning", chatOutput)
				}
				t.Logf("curl -i chat-create failure transcript:\n%s", chatOutput)
			}
		})
	}
}

type projectProvisioningHTTPHarness struct {
	server     *Server
	identities *identity.Store
	root       string
	token      string
}

func newProjectProvisioningHTTPHarness(t *testing.T, failACL bool) projectProvisioningHTTPHarness {
	t.Helper()
	fixture := newWorkspaceCreationFixture(t, &config.Config{MultiUser: true})
	homes := filepath.Join(fixture.root, "homes")
	if err := os.Mkdir(homes, 0o700); err != nil {
		t.Fatal(err)
	}
	supervisor := privhelper.NewFake()
	if failACL {
		supervisor.Fail(privproto.OpApplyACL, fmt.Errorf("injected ACL failure"))
	}
	cfg := *fixture.server.cfg
	cfg.Root = fixture.root
	cfg.HomesDir = homes
	cfg.StateDir = fixture.server.cursors.StateDir()
	cfg.UIDMin, cfg.UIDMax = 20_000, 20_020
	manager, err := accounts.New(fixture.identities, supervisor, &cfg, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	lifecycle, err := accounts.NewProjectLifecycle(accounts.ProjectLifecycleConfig{
		Context: context.Background(), Manager: manager,
		Workspaces: fixture.server.cursors.ListWorkspaces,
	})
	if err != nil {
		t.Fatal(err)
	}
	fixture.server.projectLifecycle = lifecycle
	return projectProvisioningHTTPHarness{
		server: fixture.server, identities: fixture.identities, root: fixture.root, token: fixture.tokens["owner"],
	}
}

func curlHTTP(t *testing.T, baseURL, token, method, path, body string) string {
	t.Helper()
	args := []string{"-i", "-sS", "-X", method, "-H", "Cookie: " + auth.CookieName + "=" + token}
	if body != "" {
		args = append(args, "-H", "Content-Type: application/json", "--data", body)
	}
	args = append(args, baseURL+path)
	output, err := exec.Command("curl", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("curl %v: %v\n%s", args, err, output)
	}
	return string(output)
}

func curlBody(response string) []byte {
	_, body, found := strings.Cut(response, "\r\n\r\n")
	if !found {
		return nil
	}
	return []byte(body)
}
