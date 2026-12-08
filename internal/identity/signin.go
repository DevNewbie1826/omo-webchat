package identity

import (
	"errors"
	"fmt"
	"time"
)

var (
	ErrNotInvited   = errors.New("identity: sign-in requires an invitation")
	ErrUserDisabled = errors.New("identity: user is disabled")
)

// SignIn is one verified external sign-in. Admit allows creating a user for an
// unknown (Issuer, Subject); Admin promotes the user and is never revoked here.
type SignIn struct {
	Issuer        string
	Subject       string
	Email         string
	EmailVerified bool
	DisplayName   string
	Admin         bool
	Admit         bool
	Now           time.Time
}

// SignIn atomically loads or creates the user linked to (Issuer, Subject) and
// refreshes its profile, so concurrent first sign-ins link exactly one user.
func (s *Store) SignIn(in SignIn) (User, error) {
	if in.Issuer == "" || in.Subject == "" || !validUTF8(in.Issuer, in.Subject, in.Email, in.DisplayName) {
		return User{}, fmt.Errorf("%w: invalid sign-in", ErrInvalid)
	}
	key := identityKey(in.Issuer, in.Subject)
	var user User
	change := Change{Kind: "user"}
	err := s.put(&change, func(state *diskState) error {
		if link, ok := state.Identities[key]; ok {
			existing, ok := state.Users[link.UserID]
			if !ok {
				return fmt.Errorf("%w: identity links missing user %q", ErrCorrupt, link.UserID)
			}
			if existing.Disabled {
				return ErrUserDisabled
			}
			user = existing
		} else {
			if !in.Admit {
				return ErrNotInvited
			}
			id, err := NewUserID()
			if err != nil {
				return err
			}
			user = User{ID: id, CreatedAt: in.Now}
			state.Identities[key] = Identity{Issuer: in.Issuer, Subject: in.Subject, UserID: id}
		}
		user.DisplayName, user.Email, user.EmailVerified, user.LastLoginAt = in.DisplayName, normalizeEmail(in.Email), in.EmailVerified, in.Now
		user.Admin = user.Admin || in.Admin
		state.Users[user.ID] = user
		change.UserIDs = []string{user.ID}
		return nil
	})
	if err != nil {
		return User{}, err
	}
	return user, nil
}
