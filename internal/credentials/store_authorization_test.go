package credentials

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/identity"
)

func TestCredentialStoreIssuesDistinctPlaceholdersAndRevokesDisabledUsers(t *testing.T) {
	identities := credentialTestIdentities(t)
	store, err := Open(t.TempDir(), identities)
	if err != nil {
		t.Fatal(err)
	}
	credential := testCredential("key-value")
	if err := store.Set(context.Background(), credential); err != nil {
		t.Fatal(err)
	}

	aliceToken, err := store.IssuePlaceholder("alice", credential.Provider)
	if err != nil {
		t.Fatal(err)
	}
	bobToken, err := store.IssuePlaceholder("bob", credential.Provider)
	if err != nil {
		t.Fatal(err)
	}
	if aliceToken == bobToken {
		t.Fatal("different users received the same placeholder")
	}
	for _, token := range []PlaceholderToken{aliceToken, bobToken} {
		if !strings.HasPrefix(token.Value(), placeholderPrefix) ||
			len(token.Value()) != len(placeholderPrefix)+32 || token.String() != "[redacted]" {
			t.Fatalf("placeholder does not match supervisor contract: %q", token)
		}
	}
	view, err := store.PublicView("alice", credential.Provider)
	if err != nil {
		t.Fatal(err)
	}
	publicJSON, err := json.Marshal(view)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(publicJSON), aliceToken.Value()) {
		t.Fatalf("public provider view contains placeholder: %s", publicJSON)
	}
	if err := store.RevokePlaceholder("alice", credential.Provider); err != nil {
		t.Fatal(err)
	}

	request := authorizeRequest{Provider: credential.Provider, Token: aliceToken}
	if _, err := store.authorize(context.Background(), request); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("revoked placeholder error = %v, want unauthorized", err)
	}
	if err := identities.PutUser(identity.User{ID: "bob", Disabled: true}); err != nil {
		t.Fatal(err)
	}
	request = authorizeRequest{Provider: credential.Provider, Token: bobToken}
	if _, err := store.authorize(context.Background(), request); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("disabled user error = %v, want unauthorized", err)
	}
}

func TestCredentialAudienceAllowsAllAndCurrentTeamMembership(t *testing.T) {
	identities := credentialTestIdentities(t)
	store, err := Open(t.TempDir(), identities)
	if err != nil {
		t.Fatal(err)
	}

	all := testCredential("key-value")
	all.Audience = Audience{All: true}
	if err := store.Set(context.Background(), all); err != nil {
		t.Fatal(err)
	}
	for _, userID := range []string{"alice", "bob"} {
		if _, err := store.PublicView(userID, all.Provider); err != nil {
			t.Fatalf("all audience rejected %s: %v", userID, err)
		}
	}

	teamOnly := testCredential("key-value")
	teamOnly.Audience = Audience{TeamIDs: []string{"team-a"}}
	if err := store.Set(context.Background(), teamOnly); err != nil {
		t.Fatal(err)
	}
	if _, err := store.PublicView("alice", teamOnly.Provider); err != nil {
		t.Fatalf("team owner rejected: %v", err)
	}
	if _, err := store.PublicView("bob", teamOnly.Provider); err != nil {
		t.Fatalf("team member rejected: %v", err)
	}
	if err := identities.PutTeam(identity.Team{ID: "team-a", OwnerID: "alice", Members: map[string]identity.TeamRole{}}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.PublicView("bob", teamOnly.Provider); !errors.Is(err, ErrForbidden) {
		t.Fatalf("removed member error = %v, want forbidden", err)
	}
}

func TestCredentialErrorsDoNotRevealKeysOrPlaceholders(t *testing.T) {
	identities := credentialTestIdentities(t)
	store, err := Open(t.TempDir(), identities)
	if err != nil {
		t.Fatal(err)
	}
	credential := testCredential("private-key-marker")
	if err := store.Set(context.Background(), credential); err != nil {
		t.Fatal(err)
	}
	token, err := store.IssuePlaceholder("alice", credential.Provider)
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.authorize(context.Background(), authorizeRequest{
		Provider: credential.Provider, Token: PlaceholderToken{value: "invalid-" + token.Value()},
	})
	if err == nil {
		t.Fatal("invalid placeholder unexpectedly authorized")
	}
	if strings.Contains(err.Error(), credential.APIKey) || strings.Contains(err.Error(), token.Value()) {
		t.Fatalf("error exposed a secret: %v", err)
	}
}
