package identity

import (
	"errors"
	"fmt"
)

func validateAccountState(state *diskState) error {
	if state.NextID < 0 {
		return errors.New("invalid account allocator state")
	}
	usedIDs := make(map[int]string, len(state.Accounts)+len(state.Groups))
	maxUsedID := 0
	for key, account := range state.Accounts {
		if key == "" || account.UserID != key || account.Username == "" || account.Home == "" ||
			account.UID <= 0 || account.GID <= 0 || account.UID != account.GID {
			return errors.New("invalid account record")
		}
		if !account.Deleted {
			if _, ok := state.Users[account.UserID]; !ok {
				return errors.New("account references missing user")
			}
		}
		if previous, exists := usedIDs[account.UID]; exists {
			return fmt.Errorf("account ID %d is shared by %s and user %s", account.UID, previous, account.UserID)
		}
		usedIDs[account.UID] = "user " + account.UserID
		maxUsedID = max(maxUsedID, account.UID)
	}
	for key, group := range state.Groups {
		if key != accountGroupKey(group.Kind, group.ResourceID) ||
			(group.Kind != ProjectAccountGroup && group.Kind != TeamAccountGroup) || group.ResourceID == "" ||
			group.Name == "" || group.GID <= 0 {
			return errors.New("invalid account group record")
		}
		if previous, exists := usedIDs[group.GID]; exists {
			return fmt.Errorf("account group ID %d is shared by %s and group %s", group.GID, previous, group.Name)
		}
		usedIDs[group.GID] = "group " + group.Name
		maxUsedID = max(maxUsedID, group.GID)
	}
	if state.NextID != 0 && state.NextID <= maxUsedID {
		return errors.New("account allocator would reuse a persisted UID/GID")
	}
	if state.NextID == 0 && maxUsedID != 0 {
		return errors.New("account allocator is missing a persisted UID/GID")
	}
	return nil
}
