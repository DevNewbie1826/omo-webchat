package accounts

import (
	"context"
	"encoding/base64"
	"fmt"
	"path/filepath"

	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

type packageSetting struct {
	userID      string
	packageSpec string
	enabled     bool
}

func (m *Manager) setManagedPackage(ctx context.Context, setting packageSetting) error {
	account, ok := m.identities.Account(setting.userID)
	if !ok || !account.Provisioned || account.Deleted {
		return ErrProvisioning
	}
	agentDir := filepath.Join(account.Home, ".omo", "agent")
	listing, err := m.supervisor.ListDirAs(ctx, privproto.ListDirAsArgs{Username: account.Username, Path: agentDir})
	if err != nil {
		return fmt.Errorf("list package settings: %w", err)
	}
	settingsPath := filepath.Join(agentDir, "settings.json")
	current, err := m.readAgentFile(ctx, agentFileRead{
		username: account.Username, path: settingsPath, entries: listing.Entries,
	})
	if err != nil {
		return err
	}
	composed, err := composeManagedPackage(current, setting.packageSpec, setting.enabled)
	if err != nil {
		return fmt.Errorf("compose managed packages: %w", err)
	}
	return m.supervisor.WriteFileAs(ctx, privproto.WriteFileAsArgs{
		Username: account.Username, Path: settingsPath,
		ContentBase64: base64.StdEncoding.EncodeToString(composed), Mode: 0o600,
	})
}

func (m *Manager) managedPackages(ctx context.Context, userID string) ([]string, error) {
	account, ok := m.identities.Account(userID)
	if !ok || !account.Provisioned || account.Deleted {
		return nil, ErrProvisioning
	}
	agentDir := filepath.Join(account.Home, ".omo", "agent")
	listing, err := m.supervisor.ListDirAs(ctx, privproto.ListDirAsArgs{Username: account.Username, Path: agentDir})
	if err != nil {
		return nil, fmt.Errorf("list package settings: %w", err)
	}
	content, err := m.readAgentFile(ctx, agentFileRead{
		username: account.Username, path: filepath.Join(agentDir, "settings.json"), entries: listing.Entries,
	})
	if err != nil {
		return nil, err
	}
	top, err := rawObject(content)
	if err != nil {
		return nil, err
	}
	managed, err := rawObject(top["webchatManaged"])
	if err != nil {
		return nil, err
	}
	return rawStrings(managed["packages"])
}
