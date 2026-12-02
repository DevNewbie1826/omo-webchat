package identity

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestOpenMissingFileStartsEmpty(t *testing.T) {
	path := filepath.Join(t.TempDir(), "identity-v1.json")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := store.User("u-missing"); ok {
		t.Fatal("new store unexpectedly contains a user")
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Open created the missing identity file: stat error = %v", err)
	}
}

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
	if got := info.Mode().Perm(); got != 0o600 {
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

func TestIdentitySubjectIsUnique(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "identity-v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"u-first", "u-second"} {
		if err := store.PutUser(User{ID: id}); err != nil {
			t.Fatal(err)
		}
	}
	for _, identity := range []Identity{
		{Issuer: "https://id.example", Subject: "same-subject", UserID: "u-first"},
		{Issuer: "https://id.example", Subject: "same-subject", UserID: "u-second"},
	} {
		err := store.PutIdentity(identity)
		if identity.UserID == "u-first" && err != nil {
			t.Fatal(err)
		}
		if identity.UserID == "u-second" && !errors.Is(err, ErrIdentityConflict) {
			t.Fatalf("duplicate issuer and subject error = %v, want ErrIdentityConflict", err)
		}
	}
}

func TestSubscribeEmitsAfterSuccessfulFlushOutsideStoreLock(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "identity-v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	changes := make(chan Change, 1)
	cancel := store.Subscribe(func(change Change) {
		userVisible := make(chan bool, 1)
		go func() {
			_, ok := store.User("u-alice")
			userVisible <- ok
		}()
		select {
		case ok := <-userVisible:
			if !ok {
				t.Error("change callback ran before the successful write became visible")
			}
		case <-time.After(time.Second):
			t.Error("change callback ran while the store lock was held")
		}
		changes <- change
	})
	defer cancel()

	if err := store.PutUser(User{ID: "u-alice"}); err != nil {
		t.Fatal(err)
	}
	select {
	case change := <-changes:
		if !reflect.DeepEqual(change.UserIDs, []string{"u-alice"}) {
			t.Fatalf("change user IDs = %v, want [u-alice]", change.UserIDs)
		}
	case <-time.After(time.Second):
		t.Fatal("successful mutation emitted no change")
	}
}

func TestFailedFlushLeavesMemoryAndChangeFeedUnchanged(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "identity-v1.json")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.PutUser(User{ID: "u-existing", DisplayName: "Original"}); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	changes := 0
	cancel := store.Subscribe(func(Change) { changes++ })
	defer cancel()
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(dir, info.Mode().Perm()); err != nil {
			t.Errorf("restore state directory permissions: %v", err)
		}
	})

	if err := store.PutUser(User{ID: "u-alice"}); err == nil {
		t.Fatal("PutUser succeeded after its state directory became read-only")
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read prior identity file after failed flush: %v", err)
	}
	if string(got) != string(before) {
		t.Fatalf("failed flush changed identity file from %s to %s", before, got)
	}
	if user, ok := store.User("u-existing"); !ok || user.DisplayName != "Original" {
		t.Fatalf("failed flush changed existing in-memory user: %#v, %v", user, ok)
	}
	if _, ok := store.User("u-alice"); ok {
		t.Fatal("failed flush changed in-memory users")
	}
	if changes != 0 {
		t.Fatalf("failed flush emitted %d changes, want 0", changes)
	}
}

func TestDeleteGrantRevokesRolePersistsAndNotifies(t *testing.T) {
	path := filepath.Join(t.TempDir(), "identity-v1.json")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.PutUser(User{ID: "u-bob"}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutGrant(Grant{ProjectID: "p", Principal: "user:u-bob", Role: RoleEditor}); err != nil {
		t.Fatal(err)
	}
	changes := make(chan Change, 1)
	cancel := store.Subscribe(func(change Change) { changes <- change })
	defer cancel()

	if err := store.DeleteGrant("p", "user:u-bob"); err != nil {
		t.Fatal(err)
	}
	if role := NewAuthorizer(store, func(string) bool { return true }).ProjectRole("u-bob", "p"); role != RoleNone {
		t.Fatalf("role after DeleteGrant = %d, want none", role)
	}
	select {
	case change := <-changes:
		if !reflect.DeepEqual(change, Change{ProjectIDs: []string{"p"}, UserIDs: []string{"u-bob"}, Kind: "grant"}) {
			t.Fatalf("DeleteGrant change = %+v", change)
		}
	case <-time.After(time.Second):
		t.Fatal("DeleteGrant emitted no change")
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := reopened.Grant("p", "user:u-bob"); ok {
		t.Fatal("deleted grant survived a reopen")
	}
}

func jsonEqual(got, want json.RawMessage) bool {
	var gotValue, wantValue any
	return json.Unmarshal(got, &gotValue) == nil &&
		json.Unmarshal(want, &wantValue) == nil &&
		reflect.DeepEqual(gotValue, wantValue)
}
