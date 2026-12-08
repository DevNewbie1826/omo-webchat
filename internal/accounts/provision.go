package accounts

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"

	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

func (m *Manager) Provision(ctx context.Context, userID string) (identity.Account, error) {
	if userID == "local" {
		return identity.Account{}, ErrLocalUser
	}
	if err := ctx.Err(); err != nil {
		return identity.Account{}, err
	}
	user, ok := m.identities.User(userID)
	if !ok {
		return identity.Account{}, fmt.Errorf("%w: user %q does not exist", ErrProvisioning, userID)
	}
	if user.Disabled {
		return identity.Account{}, ErrDisabled
	}
	username := "omo-u-" + nameHash(userID)
	account, err := m.identities.ReserveAccount(identity.AccountAllocation{
		UserID: userID, Username: username, Home: filepath.Join(m.homesDir, username),
	}, m.uidRange)
	if err != nil {
		if errors.Is(err, identity.ErrAccountRange) {
			m.logger.WarnContext(ctx, "account provisioning capacity exhausted",
				slog.String("user_id", userID),
				slog.Int("uid_min", m.uidRange.Min()),
				slog.Int("uid_max", m.uidRange.Max()),
			)
		}
		return identity.Account{}, allocationError(err)
	}
	if err := m.validateAccountRange(account); err != nil {
		return identity.Account{}, err
	}
	if account.Locked {
		return identity.Account{}, ErrDisabled
	}
	if account.Provisioned {
		if err := m.refreshGlobalResourceACL(ctx); err != nil {
			return identity.Account{}, err
		}
		if err := m.ComposeSettings(ctx, userID); err != nil {
			return identity.Account{}, err
		}
		return account, nil
	}
	if err := m.materialize(ctx, account, true); err != nil {
		return identity.Account{}, provisioningError("provision user "+userID, err)
	}
	provisioned, err := m.identities.MarkAccountProvisioned(account)
	if errors.Is(err, identity.ErrAccountDisabled) {
		if lockErr := m.supervisor.LockUser(ctx, privproto.UserArgs{Username: account.Username}); lockErr != nil {
			return identity.Account{}, provisioningError("lock disabled user "+userID, lockErr)
		}
		if _, killErr := m.supervisor.KillUserProcesses(ctx, privproto.UserArgs{Username: account.Username}); killErr != nil {
			return identity.Account{}, provisioningError("kill processes for disabled user "+userID, killErr)
		}
		return identity.Account{}, ErrDisabled
	}
	if err != nil {
		return identity.Account{}, provisioningError("persist provisioned user "+userID, err)
	}
	if err := m.refreshGlobalResourceACL(ctx); err != nil {
		return identity.Account{}, err
	}
	if err := m.ComposeSettings(ctx, userID); err != nil {
		return identity.Account{}, err
	}
	return provisioned, nil
}
