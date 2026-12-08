package api

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/auth"
	"github.com/DevNewbie1826/omo-webchat/internal/omorpc"
	"github.com/DevNewbie1826/omo-webchat/internal/omorpc/omorpctest"
)

func TestProviderListWorksWithAndWithoutLiveSessions(t *testing.T) {
	for _, existing := range []bool{false, true} {
		name := "without a live session"
		if existing {
			name = "with a live session"
		}
		t.Run(name, func(t *testing.T) {
			// Given an attachment-scoped engine with the selected initial session state.
			dir, err := os.MkdirTemp("", "pl-")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.RemoveAll(dir) })
			daemon := omorpctest.New(dir)
			daemon.EnableAttachmentScope()
			if err := daemon.Start(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(daemon.Stop)
			home := filepath.Join(dir, "home")
			if err := os.Mkdir(home, 0o700); err != nil {
				t.Fatal(err)
			}
			base := dialProviderTestClient(t, daemon)
			var owner *omorpc.Client
			if existing {
				owner = dialProviderTestClient(t, daemon)
				response, err := owner.Call(t.Context(), omorpc.OpenSession{CWD: home})
				if err != nil || response == nil || !response.Success {
					t.Fatalf("open owner session = %#v, %v", response, err)
				}
			}
			manager := newProviderSessionTestManager(base, daemon, home)

			// When the signed-in user lists providers.
			got, err := manager.List(t.Context(), auth.Principal{UserID: "alice"})

			// Then the provider data is returned and only manager-created sessions close.
			var providers map[string]json.RawMessage
			if err != nil || json.Unmarshal(got, &providers) != nil || len(providers["providers"]) == 0 {
				t.Fatalf("provider list = %s, %v", got, err)
			}
			sessions := daemon.SessionSnapshots()
			if existing {
				if len(sessions) != 1 || !sessions[0].Live || daemon.Attachments(sessions[0].Path) != 1 {
					t.Fatalf("existing session after list = %+v, attachments=%d", sessions, daemon.Attachments(sessions[0].Path))
				}
			} else if len(sessions) != 1 || sessions[0].Live || daemon.Attachments(sessions[0].Path) != 0 {
				t.Fatalf("temporary listing session remained live: %+v", sessions)
			}
		})
	}
}

func TestProviderCredentialWritesAttachAndReleaseTheSelectedSession(t *testing.T) {
	for _, existing := range []bool{false, true} {
		name := "opens and closes a temporary session"
		if existing {
			name = "attaches to and releases the existing session"
		}
		t.Run(name, func(t *testing.T) {
			// Given an attachment-scoped user engine and an optional pre-existing session.
			dir, err := os.MkdirTemp("", "pl-")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.RemoveAll(dir) })
			daemon := omorpctest.New(dir)
			daemon.EnableAttachmentScope()
			if err := daemon.Start(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(daemon.Stop)
			home := filepath.Join(dir, "home")
			if err := os.Mkdir(home, 0o700); err != nil {
				t.Fatal(err)
			}
			base := dialProviderTestClient(t, daemon)
			var owner *omorpc.Client
			var ownerSession omorpc.OpenSessionData
			if existing {
				owner = dialProviderTestClient(t, daemon)
				response, err := owner.Call(t.Context(), omorpc.OpenSession{CWD: home})
				if err != nil || response == nil || !response.Success ||
					json.Unmarshal(response.Data, &ownerSession) != nil {
					t.Fatalf("open owner session = %#v, %v", response, err)
				}
			}
			manager := newProviderSessionTestManager(base, daemon, home)

			// When the user saves an API key and then logs out.
			principal := auth.Principal{UserID: "alice"}
			if err := manager.LoginAPIKey(t.Context(), principal, ProviderAPIKeyLogin{
				Provider: "openai", Key: "fake-provider-key",
			}); err != nil {
				t.Fatalf("API-key login: %v", err)
			}
			if err := manager.Logout(t.Context(), principal, ProviderLogoutRequest{Provider: "openai"}); err != nil {
				t.Fatalf("provider logout: %v", err)
			}

			// Then both writes were routed to attached sessions, with no manager hold left behind.
			for _, command := range []string{omorpc.CmdLoginAPIKey, omorpc.CmdLogout} {
				request := daemon.LastRequest(command)
				sessionID, _ := request["sessionId"].(string)
				if sessionID == "" {
					t.Fatalf("%s omitted sessionId: %#v", command, request)
				}
				if existing && sessionID != ownerSession.SessionID {
					t.Fatalf("%s sessionId = %q, want %q", command, sessionID, ownerSession.SessionID)
				}
			}
			sessions := daemon.SessionSnapshots()
			if existing {
				if len(sessions) != 1 || !sessions[0].Live ||
					daemon.Attachments(sessions[0].Path) != 1 {
					t.Fatalf("existing session after provider writes = %+v", sessions)
				}
			} else if len(sessions) != 2 || sessions[0].Live || sessions[1].Live {
				t.Fatalf("provider-created sessions remained live: %+v", sessions)
			}
		})
	}
}

func dialProviderTestClient(t *testing.T, daemon *omorpctest.Daemon) *omorpc.Client {
	t.Helper()
	client, err := omorpc.DialWithConfig(t.Context(), daemon.SocketPath(), omorpc.Config{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func newProviderSessionTestManager(base *omorpc.Client, daemon *omorpctest.Daemon, home string) *ProviderLoginManager {
	return NewProviderLoginManager(context.Background(), ProviderLoginManagerConfig{
		Acquire: func(context.Context, string) (ProviderLoginEngine, func(), error) {
			return ProviderLoginEngine{
				Client: base,
				DialAttach: func(ctx context.Context) (ProviderRPCClient, error) {
					client, err := omorpc.DialWithConfig(ctx, daemon.SocketPath(), omorpc.Config{NoReconnect: true})
					return client, err
				},
				Home: home,
			}, func() {}, nil
		},
	})
}
