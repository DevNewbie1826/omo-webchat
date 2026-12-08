package accounts

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"

	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

func (m *Manager) ComposeSettings(ctx context.Context, userID string) error {
	account, ok := m.identities.Account(userID)
	if !ok || !account.Provisioned || account.Deleted {
		return fmt.Errorf("%w: user %q has no provisioned account", ErrProvisioning, userID)
	}
	agentDir := filepath.Join(account.Home, ".omo", "agent")
	listing, err := m.supervisor.ListDirAs(ctx, privproto.ListDirAsArgs{Username: account.Username, Path: agentDir})
	if err != nil {
		return fmt.Errorf("list agent settings: %w", err)
	}
	settingsPath := filepath.Join(agentDir, "settings.json")
	modelsPath := filepath.Join(agentDir, "models.json")
	authPath := filepath.Join(agentDir, "auth.json")
	settings, err := m.readAgentFile(ctx, agentFileRead{username: account.Username, path: settingsPath, entries: listing.Entries})
	if err != nil {
		return err
	}
	models, err := m.readAgentFile(ctx, agentFileRead{username: account.Username, path: modelsPath, entries: listing.Entries})
	if err != nil {
		return err
	}
	auth, err := m.readAgentFile(ctx, agentFileRead{username: account.Username, path: authPath, entries: listing.Entries})
	if err != nil {
		return err
	}
	desired, err := m.managedResources(ctx, account, listing.Entries)
	if err != nil {
		return err
	}
	sharedProviders := []SharedProvider(nil)
	if m.sharedProviderResolver != nil {
		sharedProviders = m.sharedProviderResolver(account.UserID)
	}
	composedModels, err := composeSharedProviderModels(models, auth, sharedProviders)
	if err != nil {
		return fmt.Errorf("compose shared provider settings: %w", err)
	}
	composed, err := composeSettings(settings, desired)
	if err != nil {
		return fmt.Errorf("compose user settings: %w", err)
	}
	// The running engine watches these files and re-serializes them itself:
	// rewriting equivalent JSON on every membership sync would reload its
	// sessions mid-turn.
	if !agentFileExists(listing.Entries, settingsPath) || !sameJSON(composed, settings) {
		if err := m.supervisor.WriteFileAs(ctx, privproto.WriteFileAsArgs{
			Username: account.Username, Path: settingsPath, ContentBase64: base64.StdEncoding.EncodeToString(composed), Mode: 0o600,
		}); err != nil {
			return fmt.Errorf("write composed settings: %w", err)
		}
	}
	if !agentFileExists(listing.Entries, modelsPath) || !sameJSON(composedModels, models) {
		if err := m.supervisor.WriteFileAs(ctx, privproto.WriteFileAsArgs{
			Username: account.Username, Path: modelsPath, ContentBase64: base64.StdEncoding.EncodeToString(composedModels), Mode: 0o600,
		}); err != nil {
			return fmt.Errorf("preserve models settings: %w", err)
		}
	}
	return nil
}

// sameJSON reports whether two documents hold the same JSON value; anything
// unparsable counts as different so it is rewritten.
func sameJSON(left, right []byte) bool {
	var leftValue, rightValue any
	if json.Unmarshal(left, &leftValue) != nil || json.Unmarshal(right, &rightValue) != nil {
		return false
	}
	return reflect.DeepEqual(leftValue, rightValue)
}

func agentFileExists(entries []privproto.DirEntry, path string) bool {
	for _, entry := range entries {
		if entry.Name == filepath.Base(path) && entry.Type == "file" {
			return true
		}
	}
	return false
}

type agentFileRead struct {
	username string
	path     string
	entries  []privproto.DirEntry
}

func (m *Manager) readAgentFile(ctx context.Context, file agentFileRead) ([]byte, error) {
	if !agentFileExists(file.entries, file.path) {
		return []byte("{}"), nil
	}
	result, err := m.supervisor.ReadFileAs(ctx, privproto.ReadFileAsArgs{Username: file.username, Path: file.path})
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", file.path, err)
	}
	content, err := base64.StdEncoding.DecodeString(result.ContentBase64)
	if err != nil {
		return nil, fmt.Errorf("decode %s: %w", file.path, err)
	}
	return content, nil
}

func (m *Manager) managedResources(ctx context.Context, account identity.Account, agentEntries []privproto.DirEntry) ([]ManagedResource, error) {
	result := make([]ManagedResource, 0)
	userRoot := filepath.Join(account.Home, ".omo", "agent")
	for _, kind := range []string{"skills", "extensions"} {
		path := filepath.Join(userRoot, kind)
		if !hasDirectory(agentEntries, kind) {
			if err := m.supervisor.MkdirAs(ctx, privproto.MkdirAsArgs{Username: account.Username, Path: path, Mode: 0o700}); err != nil {
				return nil, fmt.Errorf("create personal %s directory: %w", kind, err)
			}
		}
		entries, err := m.supervisor.ListDirAs(ctx, privproto.ListDirAsArgs{Username: account.Username, Path: path})
		if err != nil {
			return nil, fmt.Errorf("list personal %s: %w", kind, err)
		}
		resources, err := m.personalDirectoryResources(ctx, entries.Entries, resourceDirectory{
			path: path, kind: kind, scope: ScopeUser, account: account,
		})
		if err != nil {
			return nil, err
		}
		result = append(result, resources...)
	}
	teams := m.identities.TeamsFor(account.UserID)
	sort.Slice(teams, func(i, j int) bool {
		if teams[i].Name != teams[j].Name {
			return teams[i].Name < teams[j].Name
		}
		return teams[i].ID < teams[j].ID
	})
	for _, team := range teams {
		for _, kind := range []string{"skills", "extensions"} {
			path := filepath.Join(m.stateDir, "resources", "teams", team.ID, kind)
			entries, err := readDirectory(path)
			if err != nil {
				return nil, fmt.Errorf("list team %s %s: %w", team.ID, kind, err)
			}
			resources, err := m.directoryResources(ctx, entries, resourceDirectory{
				path: path, kind: kind, scope: ScopeTeam, teamName: team.Name,
			})
			if err != nil {
				return nil, err
			}
			result = append(result, resources...)
		}
	}
	for _, kind := range []string{"skills", "extensions"} {
		path := filepath.Join(m.stateDir, "resources", "global", kind)
		entries, err := readDirectory(path)
		if err != nil {
			return nil, fmt.Errorf("list global %s: %w", kind, err)
		}
		resources, err := m.directoryResources(ctx, entries, resourceDirectory{
			path: path, kind: kind, scope: ScopeGlobal,
		})
		if err != nil {
			return nil, err
		}
		result = append(result, resources...)
	}
	return result, nil
}

func hasDirectory(entries []privproto.DirEntry, name string) bool {
	for _, entry := range entries {
		if entry.Name == name && entry.Type == "dir" {
			return true
		}
	}
	return false
}

type resourceDirectory struct {
	path     string
	kind     string
	scope    ResourceScope
	teamName string
	account  identity.Account
}

func (m *Manager) personalDirectoryResources(ctx context.Context, entries []privproto.DirEntry, directory resourceDirectory) ([]ManagedResource, error) {
	resources := make([]ManagedResource, 0, len(entries))
	for _, entry := range entries {
		if entry.Type != "dir" {
			continue
		}
		path := filepath.Join(directory.path, entry.Name)
		enabled, err := m.resourceEnabled(ctx, resourceMetadataLocation{
			account: directory.account, scope: directory.scope, path: path,
		})
		if err != nil {
			return nil, err
		}
		resources = append(resources, ManagedResource{
			Name: entry.Name, Path: path, Kind: directory.kind, Scope: directory.scope, Enabled: enabled,
		})
	}
	return resources, nil
}

func (m *Manager) directoryResources(ctx context.Context, entries []os.DirEntry, directory resourceDirectory) ([]ManagedResource, error) {
	resources := make([]ManagedResource, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		path := filepath.Join(directory.path, entry.Name())
		enabled, err := m.resourceEnabled(ctx, resourceMetadataLocation{scope: directory.scope, path: path})
		if err != nil {
			return nil, err
		}
		resources = append(resources, ManagedResource{
			Name: entry.Name(), Path: path, Kind: directory.kind,
			Scope: directory.scope, TeamName: directory.teamName, Enabled: enabled,
		})
	}
	return resources, nil
}

func readDirectory(path string) ([]os.DirEntry, error) {
	entries, err := os.ReadDir(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return entries, err
}
