package accounts

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

var (
	ErrResourceInvalid = errors.New("accounts: invalid resource request")
	ErrResourceMissing = errors.New("accounts: resource not found")
	ErrResourceExists  = errors.New("accounts: resource already exists")
)

type ResourceRequest struct {
	Scope   ResourceScope
	ScopeID string
	Kind    string
	Name    string
	Source  string
	URL     string
	Package string
	Archive []byte
	Enabled *bool
}

type ResourceInfo struct {
	Name    string        `json:"name"`
	Scope   ResourceScope `json:"scope"`
	ScopeID string        `json:"scopeId,omitempty"`
	Kind    string        `json:"kind"`
	Enabled bool          `json:"enabled"`
}

func (m *Manager) ListResources(ctx context.Context, userID string, request ResourceRequest) ([]ResourceInfo, error) {
	root, account, err := m.resourceRoot(userID, request)
	if err != nil {
		return nil, err
	}
	var entries []resourceEntry
	if request.Scope == ScopeUser {
		listing, err := m.supervisor.ListDirAs(ctx, privproto.ListDirAsArgs{Username: account.Username, Path: root})
		if err != nil {
			return nil, fmt.Errorf("list personal resources: %w", err)
		}
		for _, entry := range listing.Entries {
			if entry.Type == "dir" {
				entries = append(entries, resourceEntry{name: entry.Name, path: filepath.Join(root, entry.Name)})
			}
		}
	} else {
		directories, err := readDirectory(root)
		if err != nil {
			return nil, fmt.Errorf("list shared resources: %w", err)
		}
		for _, entry := range directories {
			if entry.IsDir() {
				entries = append(entries, resourceEntry{name: entry.Name(), path: filepath.Join(root, entry.Name())})
			}
		}
	}
	result := make([]ResourceInfo, 0, len(entries))
	for _, entry := range entries {
		enabled, err := m.resourceEnabled(ctx, resourceMetadataLocation{
			account: account, scope: request.Scope, path: entry.path,
		})
		if err != nil {
			return nil, err
		}
		result = append(result, ResourceInfo{
			Name: entry.name, Scope: request.Scope, ScopeID: request.ScopeID, Kind: request.Kind, Enabled: enabled,
		})
	}
	if request.Scope == ScopeUser && request.Kind == "extensions" {
		packages, err := m.managedPackages(ctx, userID)
		if err != nil {
			return nil, err
		}
		for _, packageSpec := range packages {
			result = append(result, ResourceInfo{
				Name: packageSpec, Scope: request.Scope, Kind: request.Kind, Enabled: true,
			})
		}
	}
	return result, nil
}

func (m *Manager) InstallResource(ctx context.Context, userID string, request ResourceRequest) error {
	if err := validateResourceRequest(request); err != nil {
		return err
	}
	if request.Source == "npm" {
		return m.setManagedPackage(ctx, packageSetting{userID: userID, packageSpec: request.Package, enabled: true})
	}
	if request.Source == "zip" {
		if err := validateSkillArchive(request.Archive); err != nil {
			return fmt.Errorf("%w: %v", ErrResourceInvalid, err)
		}
	}
	root, account, err := m.resourceRoot(userID, request)
	if err != nil {
		return err
	}
	if request.Source == "git" {
		if !validHTTPSGitURL(request.URL) {
			return ErrResourceInvalid
		}
	}
	if request.Scope == ScopeUser {
		return m.installPersonalResource(ctx, personalResourceInstall{
			account: account, root: root, request: request,
		})
	}
	return m.installSharedResource(ctx, request, root)
}

func (m *Manager) RemoveResource(ctx context.Context, userID string, request ResourceRequest) error {
	if strings.HasPrefix(request.Name, "npm:") {
		if request.Scope != ScopeUser || !validPackageName(request.Name) {
			return ErrResourceInvalid
		}
		return m.setManagedPackage(ctx, packageSetting{userID: userID, packageSpec: request.Name})
	}
	if !validResourceName(request.Name) {
		return ErrResourceInvalid
	}
	root, account, err := m.resourceRoot(userID, request)
	if err != nil {
		return err
	}
	if request.Scope == ScopeUser {
		listing, err := m.supervisor.ListDirAs(ctx, privproto.ListDirAsArgs{Username: account.Username, Path: root})
		if err != nil {
			return fmt.Errorf("list personal resources before removal: %w", err)
		}
		if !hasDirectory(listing.Entries, request.Name) {
			return ErrResourceMissing
		}
		return m.supervisor.RemoveAs(ctx, privproto.RemoveAsArgs{
			Username: account.Username, Path: filepath.Join(root, request.Name), Recursive: true,
		})
	}
	target := filepath.Join(root, request.Name)
	if !beneathResourceRoot(root, target) {
		return ErrResourceInvalid
	}
	info, err := os.Lstat(target)
	if errors.Is(err, os.ErrNotExist) {
		return ErrResourceMissing
	} else if err != nil {
		return fmt.Errorf("inspect resource before removal: %w", err)
	}
	if !info.IsDir() {
		return ErrResourceMissing
	}
	if err := os.RemoveAll(target); err != nil {
		return fmt.Errorf("remove shared resource: %w", err)
	}
	return nil
}

func (m *Manager) SetResourceEnabled(ctx context.Context, userID string, request ResourceRequest) error {
	if request.Enabled == nil {
		return ErrResourceInvalid
	}
	if !validResourceName(request.Name) {
		return ErrResourceInvalid
	}
	root, account, err := m.resourceRoot(userID, request)
	if err != nil {
		return err
	}
	target := filepath.Join(root, request.Name)
	if request.Scope == ScopeUser {
		_, err := m.supervisor.ListDirAs(ctx, privproto.ListDirAsArgs{Username: account.Username, Path: target})
		if err != nil {
			return ErrResourceMissing
		}
		content, err := json.Marshal(resourceMetadata{Enabled: *request.Enabled})
		if err != nil {
			return err
		}
		return m.supervisor.WriteFileAs(ctx, privproto.WriteFileAsArgs{
			Username: account.Username, Path: filepath.Join(target, ".webchat.json"),
			ContentBase64: base64.StdEncoding.EncodeToString(content), Mode: 0o600,
		})
	}
	info, err := os.Lstat(target)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ErrResourceMissing
		}
		return err
	}
	if !info.IsDir() {
		return ErrResourceMissing
	}
	return writeResourceMetadata(target, *request.Enabled)
}
