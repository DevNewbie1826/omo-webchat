package identity

import (
	"encoding/json"
	"fmt"
	"time"
)

// BootstrapLocalAdmin atomically installs the legacy single-user principal,
// workspace ownership grants, and the existing layout into a new store.
func (s *Store) BootstrapLocalAdmin(projectIDs []string, layout []byte) error {
	if !validUTF8(projectIDs...) || len(layout) > 0 && !json.Valid(layout) {
		return fmt.Errorf("%w: invalid bootstrap data", ErrInvalid)
	}
	for _, projectID := range projectIDs {
		if projectID == "" {
			return fmt.Errorf("%w: empty bootstrap project ID", ErrInvalid)
		}
	}
	s.mu.Lock()
	candidate := cloneState(s.data)
	user := User{ID: "local", DisplayName: "Local admin", Admin: true, CreatedAt: time.Now().UTC()}
	candidate.Users[user.ID] = user
	localIdentity := Identity{Issuer: "local", Subject: "local", UserID: user.ID}
	candidate.Identities[identityKey(localIdentity.Issuer, localIdentity.Subject)] = localIdentity
	for _, projectID := range projectIDs {
		grant := Grant{ProjectID: projectID, Principal: "user:local", Role: RoleOwner}
		candidate.Grants[grantKey(grant.ProjectID, grant.Principal)] = grant
	}
	if len(layout) > 0 {
		candidate.Layouts[user.ID] = append(json.RawMessage(nil), layout...)
	}
	if err := writeState(s.path, candidate); err != nil {
		s.mu.Unlock()
		return fmt.Errorf("%w: %w", ErrPersistence, err)
	}
	s.data = candidate
	subscribers := make([]func(Change), 0, len(s.subscribers))
	for _, subscriber := range s.subscribers {
		subscribers = append(subscribers, subscriber)
	}
	s.mu.Unlock()
	change := Change{ProjectIDs: append([]string(nil), projectIDs...), UserIDs: []string{"local"}, Kind: "bootstrap"}
	for _, subscriber := range subscribers {
		subscriber(cloneChange(change))
	}
	return nil
}
