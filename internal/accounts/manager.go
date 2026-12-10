package accounts

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"sync"

	"github.com/DevNewbie1826/omo-webchat/internal/config"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/privhelper"
	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

var (
	ErrConfig         = errors.New("accounts: invalid multi-user configuration")
	ErrACLUnsupported = errors.New("accounts: ACL support required")
	ErrCapacity       = errors.New("accounts: UID/GID range exhausted")
	ErrCollision      = errors.New("accounts: OS account or group collision")
	ErrProvisioning   = errors.New("accounts: provisioning failed")
	ErrDisabled       = errors.New("accounts: user is disabled")
	ErrLocalUser      = errors.New("accounts: local admin has no OS account")
)

type Manager struct {
	identities             *identity.Store
	supervisor             privhelper.Client
	homesDir               string
	stateDir               string
	rootDir                string
	uidRange               identity.UIDRange
	logger                 *slog.Logger
	sharedProviderResolver SharedProviderResolver
	sshMu                  sync.Mutex
	toolsMu                sync.Mutex
}

func New(identities *identity.Store, supervisor privhelper.Client, cfg *config.Config, logger *slog.Logger) (*Manager, error) {
	if identities == nil || supervisor == nil || cfg == nil || logger == nil || !cfg.MultiUser ||
		!filepath.IsAbs(cfg.HomesDir) || !filepath.IsAbs(cfg.StateDir) || !filepath.IsAbs(cfg.Root) {
		return nil, ErrConfig
	}
	uidRange, err := identity.NewUIDRange(cfg.UIDMin, cfg.UIDMax)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrConfig, err)
	}
	return &Manager{
		identities: identities,
		supervisor: supervisor,
		homesDir:   cfg.HomesDir,
		stateDir:   cfg.StateDir,
		rootDir:    cfg.Root,
		uidRange:   uidRange,
		logger:     logger,
	}, nil
}

func (m *Manager) EnsureProjectGroup(ctx context.Context, projectID string) (identity.AccountGroup, error) {
	return m.ensureGroup(ctx, identity.ProjectAccountGroup, projectID)
}

func (m *Manager) EnsureTeamGroup(ctx context.Context, teamID string) (identity.AccountGroup, error) {
	return m.ensureGroup(ctx, identity.TeamAccountGroup, teamID)
}

func (m *Manager) ensureGroup(ctx context.Context, kind identity.AccountGroupKind, resourceID string) (identity.AccountGroup, error) {
	prefix, err := groupPrefix(kind)
	if err != nil {
		return identity.AccountGroup{}, err
	}
	group, err := m.identities.ReserveAccountGroup(identity.AccountGroupAllocation{
		Kind: kind, ResourceID: resourceID, Name: prefix + nameHash(resourceID),
	}, m.uidRange)
	if err != nil {
		return identity.AccountGroup{}, allocationError(err)
	}
	if err := m.validateGroupRange(group); err != nil {
		return identity.AccountGroup{}, err
	}
	if err := m.supervisor.EnsureGroup(ctx, privproto.EnsureGroupArgs{Name: group.Name, GID: group.GID}); err != nil {
		return identity.AccountGroup{}, provisioningError("ensure "+string(kind)+" group "+resourceID, err)
	}
	return group, nil
}

func (m *Manager) Disable(ctx context.Context, userID, engineID string) error {
	if _, ok := m.identities.Account(userID); !ok {
		return nil
	}
	account, err := m.identities.SetAccountLocked(userID, true)
	if err != nil {
		return err
	}
	if !account.Provisioned {
		return nil
	}
	if err := m.supervisor.LockUser(ctx, privproto.UserArgs{Username: account.Username}); err != nil {
		return provisioningError("lock user "+userID, err)
	}
	if _, err := m.supervisor.KillUserProcesses(ctx, privproto.UserArgs{Username: account.Username}); err != nil {
		return provisioningError("kill processes for "+userID, err)
	}
	if engineID != "" {
		if err := m.supervisor.StopEngine(ctx, privproto.StopEngineArgs{EngineID: engineID, Graceful: true}); err != nil {
			return provisioningError("stop engine for "+userID, err)
		}
	}
	return nil
}

func (m *Manager) Enable(ctx context.Context, userID string) error {
	account, ok := m.identities.Account(userID)
	if !ok {
		return nil
	}
	if err := m.supervisor.UnlockUser(ctx, privproto.UserArgs{Username: account.Username}); err != nil {
		return provisioningError("unlock user "+userID, err)
	}
	_, err := m.identities.SetAccountLocked(userID, false)
	return err
}

func (m *Manager) Delete(ctx context.Context, userID, engineID string) error {
	account, ok := m.identities.Account(userID)
	if !ok {
		return nil
	}
	if engineID != "" {
		if err := m.supervisor.StopEngine(ctx, privproto.StopEngineArgs{EngineID: engineID, Graceful: true}); err != nil {
			return provisioningError("stop engine for "+userID, err)
		}
	}
	if _, err := m.supervisor.KillUserProcesses(ctx, privproto.UserArgs{Username: account.Username}); err != nil {
		return provisioningError("kill processes for "+userID, err)
	}
	if err := m.supervisor.DeleteUser(ctx, privproto.DeleteUserArgs{Username: account.Username, RemoveHome: true}); err != nil {
		return provisioningError("delete user "+userID, err)
	}
	return m.identities.MarkAccountDeleted(userID)
}

func (m *Manager) materialize(ctx context.Context, account identity.Account, writeSettings bool) error {
	if err := m.supervisor.EnsureGroup(ctx, privproto.EnsureGroupArgs{Name: account.Username, GID: account.GID}); err != nil {
		return provisioningError("ensure private group", err)
	}
	if err := m.supervisor.EnsureUser(ctx, privproto.EnsureUserArgs{
		Username: account.Username, UID: account.UID, GID: account.GID, Home: account.Home,
	}); err != nil {
		return provisioningError("ensure user", err)
	}
	for _, path := range []string{filepath.Join(account.Home, ".omo"), filepath.Join(account.Home, ".omo", "agent")} {
		if err := m.supervisor.MkdirAs(ctx, privproto.MkdirAsArgs{Username: account.Username, Path: path, Mode: 0o700}); err != nil {
			return fmt.Errorf("create agent directory %s: %w", path, err)
		}
	}
	if writeSettings {
		if err := m.supervisor.WriteFileAs(ctx, privproto.WriteFileAsArgs{
			Username:      account.Username,
			Path:          filepath.Join(account.Home, ".omo", "agent", "settings.json"),
			ContentBase64: base64.StdEncoding.EncodeToString([]byte(`{"skills":[]}`)),
			Mode:          0o600,
		}); err != nil {
			return fmt.Errorf("write minimal agent settings: %w", err)
		}
	}
	return nil
}

func allocationError(err error) error {
	switch {
	case errors.Is(err, identity.ErrAccountRange):
		return fmt.Errorf("%w: %w", ErrCapacity, err)
	case errors.Is(err, identity.ErrAccountConflict):
		return fmt.Errorf("%w: %w", ErrCollision, err)
	case errors.Is(err, identity.ErrAccountDisabled):
		return ErrDisabled
	default:
		return err
	}
}

func provisioningError(operation string, err error) error {
	if errors.Is(err, privhelper.ErrRejected) {
		return fmt.Errorf("%w: %s: %w", ErrCollision, operation, err)
	}
	return fmt.Errorf("%w: %s: %w", ErrProvisioning, operation, err)
}

func (m *Manager) validateAccountRange(account identity.Account) error {
	if !m.uidRange.Contains(account.UID) || !m.uidRange.Contains(account.GID) {
		return fmt.Errorf("%w: persisted account %q is outside --uid-range %d-%d", ErrConfig, account.UserID, m.uidRange.Min(), m.uidRange.Max())
	}
	if account.Username != "omo-u-"+nameHash(account.UserID) ||
		account.Home != filepath.Join(m.homesDir, account.Username) {
		return fmt.Errorf("%w: persisted account %q does not match --homes-dir or its deterministic name", ErrConfig, account.UserID)
	}
	return nil
}

func (m *Manager) validateGroupRange(group identity.AccountGroup) error {
	if !m.uidRange.Contains(group.GID) {
		return fmt.Errorf("%w: persisted group %q is outside --uid-range %d-%d", ErrConfig, group.Name, m.uidRange.Min(), m.uidRange.Max())
	}
	prefix, err := groupPrefix(group.Kind)
	if err != nil {
		return err
	}
	if group.Name != prefix+nameHash(group.ResourceID) {
		return fmt.Errorf("%w: persisted group %q has a nondeterministic name", ErrCollision, group.Name)
	}
	return nil
}

func groupPrefix(kind identity.AccountGroupKind) (string, error) {
	switch kind {
	case identity.ProjectAccountGroup:
		return "omo-p-", nil
	case identity.TeamAccountGroup:
		return "omo-t-", nil
	default:
		return "", fmt.Errorf("%w: invalid account group kind %q", ErrConfig, kind)
	}
}
