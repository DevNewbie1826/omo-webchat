package identity

import (
	"errors"
	"testing"
	"time"
)

func Test_ClaimTeamInvite_forbids_claim_when_manager_is_disabled_by_ID_or_token(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	for _, claimByID := range []bool{true, false} {
		name := "link token"
		if claimByID {
			name = "email invite ID"
		}
		t.Run(name, func(t *testing.T) {
			store, _ := inviteStore(t)
			for _, user := range []User{
				{ID: "manager"},
				{ID: "recipient", Email: "recipient@example.com", EmailVerified: true},
			} {
				if err := store.PutUser(user); err != nil {
					t.Fatal(err)
				}
			}
			if err := store.PutTeam(Team{
				ID: "team", OwnerID: "owner", Members: map[string]TeamRole{"manager": TeamManager},
			}); err != nil {
				t.Fatal(err)
			}
			invite, token, err := store.CreateInvite(InviteRequest{
				TargetKind: InviteKindTeam, TargetID: "team", InvitedBy: "manager", Role: RoleFollower,
				Email: "recipient@example.com", Link: !claimByID,
			}, now)
			if err != nil {
				t.Fatal(err)
			}
			manager, ok := store.User("manager")
			if !ok {
				t.Fatal("invite manager disappeared before disable")
			}
			manager.Disabled = true
			if err := store.PutUser(manager); err != nil {
				t.Fatal(err)
			}

			claim := InviteClaim{UserID: "recipient"}
			if claimByID {
				claim.ID = invite.ID
			} else {
				claim.Token = token
			}
			if _, err := store.ClaimInvite(claim, now); !errors.Is(err, ErrForbidden) {
				t.Fatalf("team invite claim error = %v, want ErrForbidden", err)
			}
			team, ok := store.Team("team")
			if !ok || team.Members["recipient"] != "" {
				t.Fatalf("team after rejected claim = %+v, want recipient absent", team)
			}
			pending := store.InvitesForTarget(InviteKindTeam, "team", now)
			if len(pending) != 1 || pending[0].ID != invite.ID || pending[0].Status != InvitePending {
				t.Fatalf("pending invites after rejected claim = %+v, want original invite unchanged", pending)
			}
		})
	}
}
