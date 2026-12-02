package identity

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func inviteStore(t *testing.T) (*Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "identity-v1.json")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.PutUser(User{ID: "owner"}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutGrant(Grant{ProjectID: "ws", Principal: "user:owner", Role: RoleOwner}); err != nil {
		t.Fatal(err)
	}
	return store, path
}

func Test_CreateInviteStoresOnlyHashAndDefaultsExpiry(t *testing.T) {
	store, path := inviteStore(t)
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	invite, token, err := store.CreateInvite(InviteRequest{
		TargetKind: "project", TargetID: "ws", InvitedBy: "owner", Role: RoleFollower, Link: true,
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) != 32 {
		t.Fatalf("invite token decodes to %d bytes, error %v; want 32", len(raw), err)
	}
	wantHash := sha256.Sum256(raw)
	if invite.TokenHash != wantHash {
		t.Fatal("stored invite token hash is not SHA-256 of the 32-byte token")
	}
	if invite.ExpiresAt != now.Add(7*24*time.Hour) {
		t.Fatalf("default expiry = %s, want %s", invite.ExpiresAt, now.Add(7*24*time.Hour))
	}
	persisted, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(persisted, []byte(token)) {
		t.Fatal("persisted identity state contains the plaintext invite token")
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	got := reopened.InvitesForTarget("project", "ws", now)
	if len(got) != 1 || got[0].TokenHash != wantHash {
		t.Fatalf("reopened project invites = %+v, want the persisted token hash", got)
	}
}

func Test_CreateInviteEnforcesExpiryAndPendingTargetCap(t *testing.T) {
	store, _ := inviteStore(t)
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	request := InviteRequest{TargetKind: "project", TargetID: "ws", InvitedBy: "owner", Role: RoleFollower}
	ownerRole := request
	ownerRole.Role = RoleOwner
	ownerRole.Email = "owner-role@example.com"
	if _, _, err := store.CreateInvite(ownerRole, now); !errors.Is(err, ErrInvalid) {
		t.Fatalf("owner-role invite error = %v, want ErrInvalid", err)
	}
	tooLong := request
	tooLong.Email = "long@example.com"
	tooLong.ExpiresInDays = 31
	if _, _, err := store.CreateInvite(tooLong, now); !errors.Is(err, ErrInvalid) {
		t.Fatalf("31-day invite error = %v, want ErrInvalid", err)
	}
	maximum := request
	maximum.Email = "max@example.com"
	maximum.ExpiresInDays = 30
	invite, _, err := store.CreateInvite(maximum, now)
	if err != nil {
		t.Fatal(err)
	}
	if invite.ExpiresAt != now.Add(30*24*time.Hour) {
		t.Fatalf("maximum expiry = %s, want %s", invite.ExpiresAt, now.Add(30*24*time.Hour))
	}
	for index := 0; index < 99; index++ {
		item := request
		item.Email = "member" + string(rune('a'+index%26)) + string(rune('A'+index/26)) + "@example.com"
		if _, _, err := store.CreateInvite(item, now); err != nil {
			t.Fatalf("create pending invite %d: %v", index+2, err)
		}
	}
	if _, _, err := store.CreateInvite(InviteRequest{
		TargetKind: "project", TargetID: "ws", InvitedBy: "owner", Role: RoleFollower, Email: "overflow@example.com",
	}, now); !errors.Is(err, ErrInviteLimit) {
		t.Fatalf("101st pending invite error = %v, want ErrInviteLimit", err)
	}
}

func Test_ClaimInvite_forbids_claim_after_inviter_loses_owner_when_claimed_by_ID_or_token(t *testing.T) {
	tests := []struct {
		name        string
		revokeOwner ProjectMutationKind
		claimByID   bool
	}{
		{"owner removed before email claim", RemoveProjectMember, true},
		{"owner demoted before email claim", SetProjectMemberRole, true},
		{"owner removed before link claim", RemoveProjectMember, false},
		{"owner demoted before link claim", SetProjectMemberRole, false},
	}
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			store, _ := inviteStore(t)
			if err := store.PutUser(User{ID: "owner-b"}); err != nil {
				t.Fatal(err)
			}
			if err := store.PutGrant(Grant{ProjectID: "ws", Principal: "user:owner-b", Role: RoleOwner}); err != nil {
				t.Fatal(err)
			}
			if err := store.PutUser(User{ID: "recipient", Email: "recipient@example.com", EmailVerified: true}); err != nil {
				t.Fatal(err)
			}

			invite, token, err := store.CreateInvite(InviteRequest{
				TargetKind: InviteKindProject, TargetID: "ws", InvitedBy: "owner", Role: RoleFollower,
				Email: "recipient@example.com", Link: !test.claimByID,
			}, now)
			if err != nil {
				t.Fatal(err)
			}
			principal := "user:owner"
			mutation := ProjectMutation{
				Kind: test.revokeOwner, ActorID: "owner-b", ProjectID: "ws",
				Principal: principal, Role: RoleEditor,
			}
			if _, err := store.MutateProject(mutation); err != nil {
				t.Fatalf("owner-b revokes owner: %v", err)
			}

			claim := InviteClaim{UserID: "recipient"}
			if test.claimByID {
				claim.ID = invite.ID
			} else {
				claim.Token = token
			}
			if _, err := store.ClaimInvite(claim, now); !errors.Is(err, ErrForbidden) {
				t.Fatalf("claim error = %v, want ErrForbidden", err)
			}
			if _, ok := store.Grant("ws", "user:recipient"); ok {
				t.Fatal("rejected claim granted project access")
			}
			pending := store.InvitesForTarget(InviteKindProject, "ws", now)
			if len(pending) != 1 || pending[0].ID != invite.ID || pending[0].Status != InvitePending {
				t.Fatalf("pending invites after rejected claim = %+v, want original invite unchanged", pending)
			}
		})
	}
}

func Test_ClaimInvite_forbids_claim_when_inviter_is_disabled_by_ID_or_token(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	for _, claimByID := range []bool{true, false} {
		name := "link token"
		if claimByID {
			name = "email invite ID"
		}
		t.Run(name, func(t *testing.T) {
			store, _ := inviteStore(t)
			if err := store.PutUser(User{ID: "owner-b"}); err != nil {
				t.Fatal(err)
			}
			if err := store.PutGrant(Grant{ProjectID: "ws", Principal: "user:owner-b", Role: RoleOwner}); err != nil {
				t.Fatal(err)
			}
			if err := store.PutUser(User{ID: "recipient", Email: "recipient@example.com", EmailVerified: true}); err != nil {
				t.Fatal(err)
			}
			invite, token, err := store.CreateInvite(InviteRequest{
				TargetKind: InviteKindProject, TargetID: "ws", InvitedBy: "owner", Role: RoleFollower,
				Email: "recipient@example.com", Link: !claimByID,
			}, now)
			if err != nil {
				t.Fatal(err)
			}
			owner, ok := store.User("owner")
			if !ok {
				t.Fatal("invite creator disappeared before disable")
			}
			owner.Disabled = true
			if err := store.PutUser(owner); err != nil {
				t.Fatal(err)
			}

			claim := InviteClaim{UserID: "recipient"}
			if claimByID {
				claim.ID = invite.ID
			} else {
				claim.Token = token
			}
			if _, err := store.ClaimInvite(claim, now); !errors.Is(err, ErrForbidden) {
				t.Fatalf("claim error = %v, want ErrForbidden", err)
			}
			if _, ok := store.Grant("ws", "user:recipient"); ok {
				t.Fatal("rejected claim granted project access")
			}
			pending := store.InvitesForTarget(InviteKindProject, "ws", now)
			if len(pending) != 1 || pending[0].ID != invite.ID || pending[0].Status != InvitePending {
				t.Fatalf("pending invites after rejected claim = %+v, want original invite unchanged", pending)
			}
		})
	}
}
