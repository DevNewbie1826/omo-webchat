package accounts

import (
	"context"
	"fmt"
	"sort"
)

func (m *Manager) RecomposeAll(ctx context.Context) ([]string, error) {
	users := m.identities.Accounts()
	sort.Slice(users, func(i, j int) bool { return users[i].UserID < users[j].UserID })
	recomposed := make([]string, 0, len(users))
	for _, account := range users {
		if !account.Provisioned || account.Deleted {
			continue
		}
		if err := m.ComposeSettings(ctx, account.UserID); err != nil {
			return recomposed, fmt.Errorf("recompose settings for %s: %w", account.UserID, err)
		}
		recomposed = append(recomposed, account.UserID)
	}
	return recomposed, nil
}
