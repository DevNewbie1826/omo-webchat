package accounts

import (
	"context"
	"fmt"

	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

func (m *Manager) Startup(ctx context.Context) error {
	for _, path := range []string{m.stateDir, m.homesDir, m.rootDir} {
		result, err := m.supervisor.ProbeACL(ctx, privproto.ProbeACLArgs{Path: path})
		if err != nil {
			return fmt.Errorf("%w: probe %s: %w", ErrACLUnsupported, path, err)
		}
		if !result.Supported {
			return fmt.Errorf("%w: filesystem at %s: %s", ErrACLUnsupported, path, result.Detail)
		}
	}
	for _, group := range m.identities.AccountGroups() {
		if err := m.validateGroupRange(group); err != nil {
			return err
		}
		if err := m.supervisor.EnsureGroup(ctx, privproto.EnsureGroupArgs{Name: group.Name, GID: group.GID}); err != nil {
			return provisioningError("rematerialize group "+group.Name, err)
		}
	}
	for _, account := range m.identities.Accounts() {
		if err := m.validateAccountRange(account); err != nil {
			return err
		}
		user, ok := m.identities.User(account.UserID)
		if !ok {
			return fmt.Errorf("%w: persisted account %q references a missing user", ErrConfig, account.UserID)
		}
		if user.Disabled && !account.Locked {
			updated, err := m.identities.SetAccountLocked(account.UserID, true)
			if err != nil {
				return err
			}
			account = updated
		}
		if err := m.materialize(ctx, account, !account.Provisioned); err != nil {
			return provisioningError("rematerialize account "+account.UserID, err)
		}
		if !account.Provisioned && !account.Locked {
			if _, err := m.identities.MarkAccountProvisioned(account); err != nil {
				return provisioningError("persist rematerialized account "+account.UserID, err)
			}
		}
		if account.Locked {
			if err := m.supervisor.LockUser(ctx, privproto.UserArgs{Username: account.Username}); err != nil {
				return provisioningError("re-lock user "+account.UserID, err)
			}
		}
	}
	return m.ensureResourceRoots(ctx)
}
