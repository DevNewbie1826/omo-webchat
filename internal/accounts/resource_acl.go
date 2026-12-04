package accounts

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

func (m *Manager) applyResourceACL(ctx context.Context, request ResourceRequest) error {
	root, _, err := m.resourceRoot("", request)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		return fmt.Errorf("create ACL resource root: %w", err)
	}
	entries, err := m.resourceACLEntries(ctx, request)
	if err != nil {
		return err
	}
	if err := m.supervisor.ApplyACL(ctx, privproto.ApplyACLArgs{
		Path: root, Entries: entries, Default: true, Recursive: true,
	}); err != nil {
		return fmt.Errorf("apply resource ACL: %w", err)
	}
	return nil
}

func (m *Manager) resourceACLEntries(ctx context.Context, request ResourceRequest) ([]privproto.ACLEntry, error) {
	switch request.Scope {
	case ScopeTeam:
		group, err := m.EnsureTeamGroup(ctx, request.ScopeID)
		if err != nil {
			return nil, err
		}
		return []privproto.ACLEntry{
			{Kind: privproto.ACLUser, Perms: "rwx"},
			{Kind: privproto.ACLGroup, Perms: "---"},
			{Kind: privproto.ACLGroup, ID: intPointer(group.GID), Perms: "r-x"},
			{Kind: privproto.ACLMask, Perms: "r-x"},
			{Kind: privproto.ACLOther, Perms: "---"},
		}, nil
	case ScopeGlobal:
		entries := []privproto.ACLEntry{
			{Kind: privproto.ACLUser, Perms: "rwx"},
			{Kind: privproto.ACLGroup, Perms: "---"},
			{Kind: privproto.ACLMask, Perms: "r-x"},
			{Kind: privproto.ACLOther, Perms: "---"},
		}
		for _, account := range m.identities.Accounts() {
			if account.Provisioned && !account.Deleted {
				entries = append(entries, privproto.ACLEntry{
					Kind: privproto.ACLUser, ID: intPointer(account.UID), Perms: "r-x",
				})
			}
		}
		return entries, nil
	default:
		return nil, ErrResourceInvalid
	}
}

func (m *Manager) ensureResourceRoots(ctx context.Context) error {
	for _, kind := range []string{"skills", "extensions"} {
		root := filepath.Join(m.stateDir, "resources", "global", kind)
		if err := os.MkdirAll(root, 0o700); err != nil {
			return fmt.Errorf("create global %s root: %w", kind, err)
		}
		entries, err := m.resourceACLEntries(ctx, ResourceRequest{Scope: ScopeGlobal, Kind: kind})
		if err != nil {
			return err
		}
		if err := m.supervisor.ApplyACL(ctx, privproto.ApplyACLArgs{
			Path: root, Entries: entries, Default: true, Recursive: true,
		}); err != nil {
			return fmt.Errorf("apply global %s ACL: %w", kind, err)
		}
	}
	teamsRoot := filepath.Join(m.stateDir, "resources", "teams")
	teams, err := os.ReadDir(teamsRoot)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("list shared team resources: %w", err)
	}
	for _, teamEntry := range teams {
		if !teamEntry.IsDir() {
			continue
		}
		for _, kind := range []string{"skills", "extensions"} {
			request := ResourceRequest{Scope: ScopeTeam, ScopeID: teamEntry.Name(), Kind: kind}
			root, _, err := m.resourceRoot("", request)
			if err != nil {
				return err
			}
			if _, err := os.Stat(root); errors.Is(err, os.ErrNotExist) {
				continue
			} else if err != nil {
				return err
			}
			entries, err := m.resourceACLEntries(ctx, request)
			if err != nil {
				return err
			}
			if err := m.supervisor.ApplyACL(ctx, privproto.ApplyACLArgs{
				Path: root, Entries: entries, Default: true, Recursive: true,
			}); err != nil {
				return fmt.Errorf("apply team %s %s ACL: %w", request.ScopeID, kind, err)
			}
		}
	}
	return nil
}

func (m *Manager) refreshGlobalResourceACL(ctx context.Context) error {
	for _, kind := range []string{"skills", "extensions"} {
		request := ResourceRequest{Scope: ScopeGlobal, Kind: kind}
		root := filepath.Join(m.stateDir, "resources", "global", kind)
		if _, err := os.Stat(root); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return fmt.Errorf("inspect global %s resource root: %w", kind, err)
		}
		if err := m.applyResourceACL(ctx, request); err != nil {
			return err
		}
	}
	return nil
}
