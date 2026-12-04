package api

import (
	"context"

	"github.com/DevNewbie1826/omo-webchat/internal/accounts"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
)

// accountManagerHook adapts the multi-user account manager. Engines stop
// through the engine lifecycle's identity subscription, so no engine ID is
// passed here.
type accountManagerHook struct {
	manager    *accounts.Manager
	identities *identity.Store
}

func (h accountManagerHook) DisableUser(ctx context.Context, userID string) error {
	return h.manager.Disable(ctx, userID, "")
}

// EnableUser unlocks a materialized account through the supervisor. A locked
// but never-provisioned account has no OS user to unlock, so only its identity
// flag is cleared.
func (h accountManagerHook) EnableUser(ctx context.Context, userID string) error {
	account, ok := h.identities.Account(userID)
	if !ok {
		return nil
	}
	if !account.Provisioned {
		_, err := h.identities.SetAccountLocked(userID, false)
		return err
	}
	return h.manager.Enable(ctx, userID)
}

func (h accountManagerHook) DeleteUser(ctx context.Context, userID string) error {
	return h.manager.Delete(ctx, userID, "")
}
