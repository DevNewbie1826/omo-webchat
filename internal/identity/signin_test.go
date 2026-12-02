package identity

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestSignInLinksByIssuerAndSubject(t *testing.T) {
	path := filepath.Join(t.TempDir(), "identity-v1.json")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	first := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	in := SignIn{Issuer: "https://idp.example", Subject: "alice-sub", Email: "alice@example.com", EmailVerified: true, DisplayName: "Alice", Admit: true, Now: first}

	created, err := store.SignIn(in)
	if err != nil {
		t.Fatalf("first SignIn: %v", err)
	}
	if created.ID == "" || created.Email != "alice@example.com" || !created.EmailVerified || created.DisplayName != "Alice" ||
		created.Admin || !created.CreatedAt.Equal(first) || !created.LastLoginAt.Equal(first) {
		t.Fatalf("created user = %+v", created)
	}

	later := first.Add(time.Hour)
	in.Email, in.DisplayName, in.Admit, in.Admin, in.Now = "alice@new.example", "Alice B", false, true, later
	again, err := store.SignIn(in)
	if err != nil {
		t.Fatalf("returning SignIn without admission: %v", err)
	}
	if again.ID != created.ID || again.Email != "alice@new.example" || again.DisplayName != "Alice B" || !again.Admin ||
		!again.CreatedAt.Equal(first) || !again.LastLoginAt.Equal(later) {
		t.Fatalf("returning user = %+v, want same ID with refreshed profile and admin promotion", again)
	}
	in.Admin = false
	if kept, err := store.SignIn(in); err != nil || !kept.Admin {
		t.Fatalf("SignIn without the admin email = (%+v, %v), want admin kept", kept, err)
	}

	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	link, ok := reopened.Identity("https://idp.example", "alice-sub")
	if !ok || link.UserID != created.ID {
		t.Fatalf("persisted identity = (%+v, %v), want link to %s", link, ok, created.ID)
	}
	if user, ok := reopened.User(created.ID); !ok || user.Email != "alice@new.example" {
		t.Fatalf("persisted user = (%+v, %v)", user, ok)
	}
}

func TestSignInRejectionsWriteNothing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "identity-v1.json")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	if err := store.PutUser(User{ID: "u-disabled", Disabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutIdentity(Identity{Issuer: "https://idp.example", Subject: "disabled-sub", UserID: "u-disabled"}); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := store.SignIn(SignIn{Issuer: "https://idp.example", Subject: "stranger", Now: now}); !errors.Is(err, ErrNotInvited) {
		t.Fatalf("SignIn of an unknown subject without admission error = %v, want ErrNotInvited", err)
	}
	if _, err := store.SignIn(SignIn{Issuer: "https://idp.example", Subject: "disabled-sub", Admit: true, Now: now}); !errors.Is(err, ErrUserDisabled) {
		t.Fatalf("SignIn of a disabled user error = %v, want ErrUserDisabled", err)
	}
	if _, err := store.SignIn(SignIn{Issuer: "https://idp.example", Subject: "", Admit: true, Now: now}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("SignIn with an empty subject error = %v, want ErrInvalid", err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("rejected sign-ins rewrote the identity file")
	}
}

func TestConcurrentFirstSignInsCreateOneUser(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "identity-v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	const callers = 8
	ids := make([]string, callers)
	var wg sync.WaitGroup
	for i := range callers {
		wg.Go(func() {
			user, err := store.SignIn(SignIn{Issuer: "https://idp.example", Subject: "racer", Admit: true, Now: time.Unix(0, 0).UTC()})
			if err != nil {
				t.Errorf("concurrent SignIn: %v", err)
				return
			}
			ids[i] = user.ID
		})
	}
	wg.Wait()
	for _, id := range ids[1:] {
		if id != ids[0] {
			t.Fatalf("concurrent first sign-ins produced users %v, want one shared ID", ids)
		}
	}
	if users := len(store.snapshot().Users); users != 1 {
		t.Fatalf("store holds %d users after concurrent first sign-ins, want 1", users)
	}
}
