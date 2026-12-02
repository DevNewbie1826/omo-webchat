package identity

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode/utf8"
)

type Store struct {
	path string

	mu          sync.Mutex
	data        diskState
	subscribers map[uint64]func(Change)
	nextSub     uint64
}

func Open(path string) (*Store, error) {
	if path == "" {
		return nil, fmt.Errorf("%w: identity file path is empty", ErrInvalid)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("identity: create state directory: %w", err)
	}
	store := &Store{path: path, data: emptyState(), subscribers: map[uint64]func(Change){}}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return store, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%w: reading %s: %w", ErrCorrupt, path, err)
	}
	if err := decodeState(raw, &store.data); err != nil {
		return nil, fmt.Errorf("%w: parsing %s: %w", ErrCorrupt, path, err)
	}
	return store, nil
}

func (s *Store) put(change *Change, update func(*diskState) error) error {
	s.mu.Lock()
	candidate := cloneState(s.data)
	if err := update(&candidate); err != nil {
		s.mu.Unlock()
		return err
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

	for _, subscriber := range subscribers {
		subscriber(cloneChange(*change))
	}
	return nil
}

func (s *Store) PutUser(user User) error {
	if user.ID == "" || !validUTF8(user.ID, user.DisplayName, user.Email) {
		return fmt.Errorf("%w: invalid user fields", ErrInvalid)
	}
	change := Change{UserIDs: []string{user.ID}, Kind: "user"}
	return s.put(&change, func(state *diskState) error {
		state.Users[user.ID] = user
		return nil
	})
}

func (s *Store) PutIdentity(identity Identity) error {
	if identity.Issuer == "" || identity.Subject == "" || identity.UserID == "" ||
		!validUTF8(identity.Issuer, identity.Subject, identity.UserID) {
		return fmt.Errorf("%w: invalid identity fields", ErrInvalid)
	}
	key := identityKey(identity.Issuer, identity.Subject)
	change := Change{UserIDs: []string{identity.UserID}, Kind: "identity"}
	return s.put(&change, func(state *diskState) error {
		if _, ok := state.Users[identity.UserID]; !ok {
			return fmt.Errorf("%w: identity user does not exist", ErrInvalid)
		}
		if current, ok := state.Identities[key]; ok && current.UserID != identity.UserID {
			return ErrIdentityConflict
		}
		state.Identities[key] = identity
		return nil
	})
}

func (s *Store) PutTeam(team Team) error {
	if team.ID == "" || team.OwnerID == "" || !validUTF8(team.ID, team.Name, team.OwnerID) {
		return fmt.Errorf("%w: invalid team fields", ErrInvalid)
	}
	copyTeam := cloneTeam(team)
	for userID := range copyTeam.Members {
		if !validUTF8(userID) {
			return fmt.Errorf("%w: invalid team member ID", ErrInvalid)
		}
	}
	change := Change{UserIDs: teamUserIDs(copyTeam), Kind: "team"}
	return s.put(&change, func(state *diskState) error {
		if _, ok := state.Users[team.OwnerID]; !ok {
			return fmt.Errorf("%w: team owner does not exist", ErrInvalid)
		}
		for userID, role := range team.Members {
			if role != TeamMember && role != TeamManager {
				return fmt.Errorf("%w: invalid team role for %q", ErrInvalid, userID)
			}
			if _, ok := state.Users[userID]; !ok {
				return fmt.Errorf("%w: team member %q does not exist", ErrInvalid, userID)
			}
		}
		state.Teams[team.ID] = copyTeam
		return nil
	})
}

func (s *Store) PutGrant(grant Grant) error {
	if grant.ProjectID == "" || !validUTF8(grant.ProjectID, grant.Principal) ||
		!validPrincipal(grant.Principal) || !validRole(grant.Role) || grant.Role == RoleNone {
		return fmt.Errorf("%w: invalid grant", ErrInvalid)
	}
	change := Change{
		ProjectIDs: []string{grant.ProjectID},
		UserIDs:    principalUserIDs(grant.Principal),
		Kind:       "grant",
	}
	return s.put(&change, func(state *diskState) error {
		kind, id, _ := strings.Cut(grant.Principal, ":")
		switch kind {
		case "user":
			if _, ok := state.Users[id]; !ok {
				return fmt.Errorf("%w: grant user does not exist", ErrInvalid)
			}
		case "team":
			team, ok := state.Teams[id]
			if !ok {
				return fmt.Errorf("%w: grant team does not exist", ErrInvalid)
			}
			change.UserIDs = teamUserIDs(team)
		}
		state.Grants[grantKey(grant.ProjectID, grant.Principal)] = grant
		return nil
	})
}

// DeleteGrant removes one project grant; removing an absent grant succeeds and
// still notifies, so subscribers always recompute from current state.
func (s *Store) DeleteGrant(projectID, principal string) error {
	if projectID == "" || !validPrincipal(principal) {
		return fmt.Errorf("%w: invalid grant", ErrInvalid)
	}
	change := Change{ProjectIDs: []string{projectID}, UserIDs: principalUserIDs(principal), Kind: "grant"}
	return s.put(&change, func(state *diskState) error {
		kind, id, _ := strings.Cut(principal, ":")
		if team, ok := state.Teams[id]; kind == "team" && ok {
			change.UserIDs = teamUserIDs(team)
		}
		delete(state.Grants, grantKey(projectID, principal))
		return nil
	})
}

func (s *Store) PutProjectSettings(project ProjectSettings) error {
	if project.ProjectID == "" || !validUTF8(project.ProjectID) {
		return fmt.Errorf("%w: invalid project ID", ErrInvalid)
	}
	change := Change{ProjectIDs: []string{project.ProjectID}, Kind: "project"}
	return s.put(&change, func(state *diskState) error {
		state.Projects[project.ProjectID] = project
		return nil
	})
}

func (s *Store) SetLayout(userID string, layout []byte) error {
	if userID == "" || !validUTF8(userID) || !json.Valid(layout) {
		return fmt.Errorf("%w: invalid layout", ErrInvalid)
	}
	raw := append(json.RawMessage(nil), layout...)
	change := Change{UserIDs: []string{userID}, Kind: "layout"}
	return s.put(&change, func(state *diskState) error {
		state.Layouts[userID] = raw
		return nil
	})
}

func validUTF8(values ...string) bool {
	for _, value := range values {
		if !utf8.ValidString(value) {
			return false
		}
	}
	return true
}

func (s *Store) User(id string) (User, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	user, ok := s.data.Users[id]
	return user, ok
}

func (s *Store) Identity(issuer, subject string) (Identity, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	identity, ok := s.data.Identities[identityKey(issuer, subject)]
	return identity, ok
}

func (s *Store) Team(id string) (Team, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	team, ok := s.data.Teams[id]
	return cloneTeam(team), ok
}

func (s *Store) Grant(projectID, principal string) (Grant, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	grant, ok := s.data.Grants[grantKey(projectID, principal)]
	return grant, ok
}

func (s *Store) ProjectSettings(projectID string) (ProjectSettings, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	project, ok := s.data.Projects[projectID]
	return project, ok
}

func (s *Store) Layout(userID string) json.RawMessage {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append(json.RawMessage(nil), s.data.Layouts[userID]...)
}

func (s *Store) Subscribe(callback func(Change)) (cancel func()) {
	s.mu.Lock()
	id := s.nextSub
	s.nextSub++
	s.subscribers[id] = callback
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		delete(s.subscribers, id)
		s.mu.Unlock()
	}
}

func (s *Store) snapshot() diskState {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneState(s.data)
}
