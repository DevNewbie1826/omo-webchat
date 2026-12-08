package identity

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
	"time"
)

func TestPersistenceRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "identity-v1.json")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}

	user := User{
		ID:            "u-alice",
		DisplayName:   "Alice",
		Email:         "alice@example.com",
		EmailVerified: true,
		CreatedAt:     time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		LastLoginAt:   time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC),
	}
	identity := Identity{Issuer: "https://id.example", Subject: "subject-a", UserID: user.ID}
	team := Team{ID: "t-engineering", Name: "Engineering", OwnerID: user.ID, Members: map[string]TeamRole{user.ID: TeamManager}}
	grant := Grant{ProjectID: "project-a", Principal: "team:t-engineering", Role: RoleOwner}
	settings := ProjectSettings{ProjectID: "project-a", FollowersCanReadFiles: true}
	layout := json.RawMessage(`{"panes":["chat-a"]}`)

	for _, put := range []func() error{
		func() error { return store.PutUser(user) },
		func() error { return store.PutIdentity(identity) },
		func() error { return store.PutTeam(team) },
		func() error { return store.PutGrant(grant) },
		func() error { return store.PutProjectSettings(settings) },
		func() error { return store.SetLayout(user.ID, layout) },
	} {
		if err := put(); err != nil {
			t.Fatal(err)
		}
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); runtime.GOOS != "windows" && got != 0o600 {
		t.Fatalf("identity file mode = %04o, want 0600", got)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"version", "users", "identities", "teams", "grants", "invites", "projects", "layouts", "accounts"} {
		if _, ok := fields[key]; !ok {
			t.Fatalf("persisted state is missing top-level field %q", key)
		}
	}
	if len(fields) != 9 {
		t.Fatalf("persisted state has %d top-level fields, want 9", len(fields))
	}

	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	gotUser, ok := reopened.User(user.ID)
	if !ok || !reflect.DeepEqual(gotUser, user) {
		t.Fatalf("user round trip = %#v, %v; want %#v", gotUser, ok, user)
	}
	gotIdentity, ok := reopened.Identity(identity.Issuer, identity.Subject)
	if !ok || gotIdentity != identity {
		t.Fatalf("identity round trip = %#v, %v; want %#v", gotIdentity, ok, identity)
	}
	gotTeam, ok := reopened.Team(team.ID)
	if !ok || !reflect.DeepEqual(gotTeam, team) {
		t.Fatalf("team round trip = %#v, %v; want %#v", gotTeam, ok, team)
	}
	gotGrant, ok := reopened.Grant(grant.ProjectID, grant.Principal)
	if !ok || gotGrant != grant {
		t.Fatalf("grant round trip = %#v, %v; want %#v", gotGrant, ok, grant)
	}
	gotSettings, ok := reopened.ProjectSettings(settings.ProjectID)
	if !ok || gotSettings != settings {
		t.Fatalf("project settings round trip = %#v, %v; want %#v", gotSettings, ok, settings)
	}
	if got := reopened.Layout(user.ID); !jsonEqual(got, layout) {
		t.Fatalf("layout round trip = %s, want %s", got, layout)
	}
}

func jsonEqual(got, want json.RawMessage) bool {
	var gotValue, wantValue any
	return json.Unmarshal(got, &gotValue) == nil &&
		json.Unmarshal(want, &wantValue) == nil &&
		reflect.DeepEqual(gotValue, wantValue)
}
