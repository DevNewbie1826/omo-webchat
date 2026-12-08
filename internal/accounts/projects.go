package accounts

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/DevNewbie1826/omo-webchat/internal/cursorstore"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

func (m *Manager) SyncProject(ctx context.Context, workspace cursorstore.Workspace, projects []cursorstore.Workspace) ([]string, error) {
	if err := m.validateProjectFolder(workspace, projects); err != nil {
		return nil, err
	}
	group, err := m.EnsureProjectGroup(ctx, workspace.ID)
	if err != nil {
		return nil, err
	}
	if err := m.ensureProjectFolder(workspace, projects); err != nil {
		return nil, err
	}

	userIDs := m.identities.ProjectEditorUsers(workspace.ID)
	usernames := make([]string, 0, len(userIDs))
	accounts := make([]identity.Account, 0, len(userIDs))
	for _, userID := range userIDs {
		if userID == "local" {
			continue
		}
		account, err := m.Provision(ctx, userID)
		if err != nil {
			return nil, err
		}
		usernames = append(usernames, account.Username)
		accounts = append(accounts, account)
	}
	slices.Sort(usernames)
	if err := m.supervisor.SetGroupMembers(ctx, privproto.SetGroupMembersArgs{
		Group: group.Name, Usernames: usernames,
	}); err != nil {
		return nil, provisioningError("set project group members "+workspace.ID, err)
	}
	if err := m.supervisor.ApplyACL(ctx, privproto.ApplyACLArgs{
		Path: workspace.Path, Entries: projectACLEntries(group.GID), Default: true, Recursive: true,
	}); err != nil {
		return nil, provisioningError("apply project ACL "+workspace.ID, err)
	}
	for _, account := range accounts {
		if err := m.ensureAccountACLs(ctx, account); err != nil {
			return nil, err
		}
	}
	return userIDs, nil
}

func (m *Manager) ensureAccountACLs(ctx context.Context, account identity.Account) error {
	agent := filepath.Join(account.Home, ".omo", "agent")
	listed, err := m.supervisor.ListDirAs(ctx, privproto.ListDirAsArgs{Username: account.Username, Path: agent})
	if err != nil {
		return provisioningError("list agent directory "+account.UserID, err)
	}
	for _, name := range []string{"sessions", "projects"} {
		var existing *privproto.DirEntry
		for index := range listed.Entries {
			if listed.Entries[index].Name == name {
				existing = &listed.Entries[index]
				break
			}
		}
		if existing != nil && existing.Type != "dir" {
			return fmt.Errorf("%w: %s is not a directory", ErrProvisioning, filepath.Join(agent, name))
		}
		if existing == nil {
			if err := m.supervisor.MkdirAs(ctx, privproto.MkdirAsArgs{
				Username: account.Username, Path: filepath.Join(agent, name), Mode: 0o700,
			}); err != nil {
				return provisioningError("create "+name+" directory for "+account.UserID, err)
			}
		}
	}
	for _, path := range []string{account.Home, filepath.Join(account.Home, ".omo"), agent} {
		if err := m.supervisor.ApplyACL(ctx, privproto.ApplyACLArgs{
			Path: path, Entries: traversalACLEntries(), Recursive: false,
		}); err != nil {
			return provisioningError("apply traversal ACL "+account.UserID, err)
		}
	}
	for _, name := range []string{"sessions", "projects"} {
		if err := m.supervisor.ApplyACL(ctx, privproto.ApplyACLArgs{
			Path: filepath.Join(agent, name), Entries: readACLEntries(), Default: true, Recursive: true,
		}); err != nil {
			return provisioningError("apply read ACL "+account.UserID+" "+name, err)
		}
	}
	return nil
}

func (m *Manager) DeleteProject(ctx context.Context, workspace cursorstore.Workspace, afterMembersRemoved func() error) error {
	group, ok := m.identities.AccountGroup(identity.ProjectAccountGroup, workspace.ID)
	if !ok {
		return nil
	}
	if group.Deleted {
		if err := m.supervisor.DeleteGroup(ctx, privproto.DeleteGroupArgs{Name: group.Name}); err != nil {
			return provisioningError("retry deleted project group "+workspace.ID, err)
		}
		return nil
	}
	if err := m.supervisor.SetGroupMembers(ctx, privproto.SetGroupMembersArgs{Group: group.Name}); err != nil {
		return provisioningError("clear project group members "+workspace.ID, err)
	}
	var restartErr error
	if afterMembersRemoved != nil {
		restartErr = afterMembersRemoved()
	}
	if _, err := os.Lstat(workspace.Path); err == nil {
		if err := m.supervisor.ApplyACL(ctx, privproto.ApplyACLArgs{
			Path: workspace.Path, Entries: retainedProjectACLEntries(), Default: true, Recursive: true,
		}); err != nil {
			return errors.Join(restartErr, provisioningError("remove project group ACL "+workspace.ID, err))
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return errors.Join(restartErr, fmt.Errorf("inspect deleted project folder: %w", err))
	}
	if err := m.identities.MarkAccountGroupDeleted(identity.ProjectAccountGroup, workspace.ID); err != nil {
		return errors.Join(restartErr, err)
	}
	if err := m.supervisor.DeleteGroup(ctx, privproto.DeleteGroupArgs{Name: group.Name}); err != nil {
		return errors.Join(restartErr, provisioningError("delete project group "+workspace.ID, err))
	}
	return restartErr
}

func projectACLEntries(groupID int) []privproto.ACLEntry {
	return []privproto.ACLEntry{
		{Kind: privproto.ACLUser, Perms: "rwx"},
		{Kind: privproto.ACLGroup, Perms: "---"},
		{Kind: privproto.ACLGroup, ID: intPointer(groupID), Perms: "rwx"},
		{Kind: privproto.ACLUser, ID: intPointer(os.Getuid()), Perms: "rwx"},
		{Kind: privproto.ACLMask, Perms: "rwx"},
		{Kind: privproto.ACLOther, Perms: "---"},
	}
}

func retainedProjectACLEntries() []privproto.ACLEntry {
	return []privproto.ACLEntry{
		{Kind: privproto.ACLUser, Perms: "rwx"},
		{Kind: privproto.ACLGroup, Perms: "---"},
		{Kind: privproto.ACLUser, ID: intPointer(os.Getuid()), Perms: "rwx"},
		{Kind: privproto.ACLMask, Perms: "rwx"},
		{Kind: privproto.ACLOther, Perms: "---"},
	}
}

func traversalACLEntries() []privproto.ACLEntry {
	return []privproto.ACLEntry{
		{Kind: privproto.ACLUser, Perms: "rwx"},
		{Kind: privproto.ACLGroup, Perms: "---"},
		{Kind: privproto.ACLUser, ID: intPointer(os.Getuid()), Perms: "--x"},
		{Kind: privproto.ACLMask, Perms: "--x"},
		{Kind: privproto.ACLOther, Perms: "---"},
	}
}

func readACLEntries() []privproto.ACLEntry {
	return []privproto.ACLEntry{
		{Kind: privproto.ACLUser, Perms: "rwx"},
		{Kind: privproto.ACLGroup, Perms: "---"},
		{Kind: privproto.ACLUser, ID: intPointer(os.Getuid()), Perms: "r-x"},
		{Kind: privproto.ACLMask, Perms: "r-x"},
		{Kind: privproto.ACLOther, Perms: "---"},
	}
}

func intPointer(value int) *int { return &value }
