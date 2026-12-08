package identity

import (
	"fmt"
	"path/filepath"
	"sort"
)

func (s *Store) ReserveAccount(allocation AccountAllocation, idRange UIDRange) (Account, error) {
	if allocation.UserID == "" || allocation.Username == "" || !filepath.IsAbs(allocation.Home) || !idRange.valid() {
		return Account{}, fmt.Errorf("%w: invalid account allocation", ErrInvalid)
	}
	change := Change{UserIDs: []string{allocation.UserID}, Kind: "account"}
	var reserved Account
	err := s.put(&change, func(state *diskState) error {
		user, ok := state.Users[allocation.UserID]
		if !ok || allocation.UserID == "local" {
			return fmt.Errorf("%w: user %q cannot own an OS account", ErrInvalid, allocation.UserID)
		}
		if user.Disabled {
			return ErrAccountDisabled
		}
		if account, ok := state.Accounts[allocation.UserID]; ok {
			switch {
			case account.Deleted:
				return ErrAccountDeleted
			case account.Username != allocation.Username || account.Home != allocation.Home:
				return ErrAccountConflict
			default:
				reserved = account
				return nil
			}
		}
		if accountNameExists(*state, allocation.Username) {
			return fmt.Errorf("%w: username %s is already assigned", ErrAccountConflict, allocation.Username)
		}
		id, err := nextAccountID(state, idRange)
		if err != nil {
			return err
		}
		reserved = Account{
			UserID: allocation.UserID, Username: allocation.Username, UID: id, GID: id, Home: allocation.Home,
		}
		state.Accounts[allocation.UserID] = reserved
		return nil
	})
	if err != nil {
		return Account{}, err
	}
	return reserved, nil
}

func (s *Store) ReserveAccountGroup(allocation AccountGroupAllocation, idRange UIDRange) (AccountGroup, error) {
	if (allocation.Kind != ProjectAccountGroup && allocation.Kind != TeamAccountGroup) ||
		allocation.ResourceID == "" || allocation.Name == "" || !idRange.valid() {
		return AccountGroup{}, fmt.Errorf("%w: invalid account group allocation", ErrInvalid)
	}
	change := Change{Kind: "account_group"}
	var reserved AccountGroup
	err := s.put(&change, func(state *diskState) error {
		key := accountGroupKey(allocation.Kind, allocation.ResourceID)
		if group, ok := state.Groups[key]; ok {
			if group.Name != allocation.Name {
				return ErrAccountConflict
			}
			if group.Deleted {
				return ErrAccountDeleted
			}
			reserved = group
			return nil
		}
		if accountNameExists(*state, allocation.Name) {
			return fmt.Errorf("%w: group name %s is already assigned", ErrAccountConflict, allocation.Name)
		}
		id, err := nextAccountID(state, idRange)
		if err != nil {
			return err
		}
		reserved = AccountGroup{
			Kind: allocation.Kind, ResourceID: allocation.ResourceID, Name: allocation.Name, GID: id,
		}
		state.Groups[key] = reserved
		return nil
	})
	if err != nil {
		return AccountGroup{}, err
	}
	return reserved, nil
}

func (s *Store) MarkAccountGroupDeleted(kind AccountGroupKind, resourceID string) error {
	change := Change{Kind: "account_group"}
	return s.put(&change, func(state *diskState) error {
		key := accountGroupKey(kind, resourceID)
		group, ok := state.Groups[key]
		if !ok {
			return ErrAccountDeleted
		}
		group.Deleted = true
		state.Groups[key] = group
		return nil
	})
}

func (s *Store) MarkAccountProvisioned(expected Account) (Account, error) {
	change := Change{UserIDs: []string{expected.UserID}, Kind: "account"}
	var provisioned Account
	err := s.put(&change, func(state *diskState) error {
		account, ok := state.Accounts[expected.UserID]
		if !ok || account.Deleted {
			return ErrAccountDeleted
		}
		user, ok := state.Users[expected.UserID]
		if !ok || user.Disabled || account.Locked {
			return ErrAccountDisabled
		}
		if account.UserID != expected.UserID || account.Username != expected.Username ||
			account.UID != expected.UID || account.GID != expected.GID || account.Home != expected.Home {
			return ErrAccountConflict
		}
		if !account.Provisioned {
			account.Provisioned = true
			state.Accounts[expected.UserID] = account
		}
		provisioned = account
		return nil
	})
	return provisioned, err
}

func (s *Store) SetAccountLocked(userID string, locked bool) (Account, error) {
	change := Change{UserIDs: []string{userID}, Kind: "account"}
	var updated Account
	err := s.put(&change, func(state *diskState) error {
		account, ok := state.Accounts[userID]
		if !ok || account.Deleted {
			return ErrAccountDeleted
		}
		account.Locked = locked
		state.Accounts[userID] = account
		updated = account
		return nil
	})
	return updated, err
}

func (s *Store) MarkAccountDeleted(userID string) error {
	change := Change{UserIDs: []string{userID}, Kind: "account"}
	return s.put(&change, func(state *diskState) error {
		account, ok := state.Accounts[userID]
		if !ok {
			return ErrAccountDeleted
		}
		account.Locked = true
		account.Deleted = true
		state.Accounts[userID] = account
		return nil
	})
}

func (s *Store) Account(userID string) (Account, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	account, ok := s.data.Accounts[userID]
	return account, ok && !account.Deleted
}

func (s *Store) Accounts() []Account {
	s.mu.Lock()
	defer s.mu.Unlock()
	accounts := make([]Account, 0, len(s.data.Accounts))
	for _, account := range s.data.Accounts {
		if !account.Deleted {
			accounts = append(accounts, account)
		}
	}
	sort.Slice(accounts, func(i, j int) bool { return accounts[i].UserID < accounts[j].UserID })
	return accounts
}

func (s *Store) AccountGroups() []AccountGroup {
	s.mu.Lock()
	defer s.mu.Unlock()
	groups := make([]AccountGroup, 0, len(s.data.Groups))
	for _, group := range s.data.Groups {
		if !group.Deleted {
			groups = append(groups, group)
		}
	}
	sort.Slice(groups, func(i, j int) bool {
		if groups[i].Kind != groups[j].Kind {
			return groups[i].Kind < groups[j].Kind
		}
		return groups[i].ResourceID < groups[j].ResourceID
	})
	return groups
}

func (s *Store) DeletedAccountGroups() []AccountGroup {
	s.mu.Lock()
	defer s.mu.Unlock()
	groups := make([]AccountGroup, 0)
	for _, group := range s.data.Groups {
		if group.Deleted {
			groups = append(groups, group)
		}
	}
	sort.Slice(groups, func(i, j int) bool {
		if groups[i].Kind != groups[j].Kind {
			return groups[i].Kind < groups[j].Kind
		}
		return groups[i].ResourceID < groups[j].ResourceID
	})
	return groups
}

func (s *Store) AccountGroup(kind AccountGroupKind, resourceID string) (AccountGroup, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	group, ok := s.data.Groups[accountGroupKey(kind, resourceID)]
	return group, ok
}

func nextAccountID(state *diskState, idRange UIDRange) (int, error) {
	if state.NextID < idRange.min {
		state.NextID = idRange.min
	}
	if state.NextID > idRange.max {
		return 0, ErrAccountRange
	}
	id := state.NextID
	state.NextID++
	return id, nil
}

func accountNameExists(state diskState, name string) bool {
	for _, account := range state.Accounts {
		if account.Username == name {
			return true
		}
	}
	for _, group := range state.Groups {
		if group.Name == name {
			return true
		}
	}
	return false
}

func accountGroupKey(kind AccountGroupKind, resourceID string) string {
	return string(kind) + ":" + resourceID
}

func (r UIDRange) valid() bool {
	return r.min >= 1000 && r.min <= r.max && r.max <= 65535
}
