package accounts

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

type resourceMetadata struct {
	Enabled bool `json:"enabled"`
}

type resourceEntry struct {
	name string
	path string
}

type resourceMetadataLocation struct {
	account identity.Account
	scope   ResourceScope
	path    string
}

type resourceMetadataWrite struct {
	username string
	path     string
	enabled  bool
}

func (m *Manager) resourceRoot(userID string, request ResourceRequest) (string, identity.Account, error) {
	if !validResourceKind(request.Kind) {
		return "", identity.Account{}, ErrResourceInvalid
	}
	switch request.Scope {
	case ScopeUser:
		account, ok := m.identities.Account(userID)
		if !ok || !account.Provisioned || account.Deleted {
			return "", identity.Account{}, ErrProvisioning
		}
		return filepath.Join(account.Home, ".omo", "agent", request.Kind), account, nil
	case ScopeTeam:
		if request.ScopeID == "" {
			return "", identity.Account{}, ErrResourceInvalid
		}
		return filepath.Join(m.stateDir, "resources", "teams", request.ScopeID, request.Kind), identity.Account{}, nil
	case ScopeGlobal:
		return filepath.Join(m.stateDir, "resources", "global", request.Kind), identity.Account{}, nil
	default:
		return "", identity.Account{}, ErrResourceInvalid
	}
}

func (m *Manager) resourceEnabled(ctx context.Context, location resourceMetadataLocation) (bool, error) {
	metadataPath := filepath.Join(location.path, ".webchat.json")
	var content []byte
	if location.scope == ScopeUser {
		listing, err := m.supervisor.ListDirAs(ctx, privproto.ListDirAsArgs{Username: location.account.Username, Path: location.path})
		if err != nil {
			return false, fmt.Errorf("list personal resource metadata: %w", err)
		}
		if !hasDirectoryMetadata(listing.Entries) {
			return true, nil
		}
		result, err := m.supervisor.ReadFileAs(ctx, privproto.ReadFileAsArgs{Username: location.account.Username, Path: metadataPath})
		if err != nil {
			return false, fmt.Errorf("read personal resource metadata: %w", err)
		}
		content, err = base64.StdEncoding.DecodeString(result.ContentBase64)
		if err != nil {
			return false, fmt.Errorf("decode personal resource metadata: %w", err)
		}
	} else {
		var err error
		content, err = os.ReadFile(metadataPath)
		if errors.Is(err, os.ErrNotExist) {
			return true, nil
		}
		if err != nil {
			return false, fmt.Errorf("read shared resource metadata: %w", err)
		}
	}
	var metadata resourceMetadata
	if err := json.Unmarshal(content, &metadata); err != nil {
		return false, fmt.Errorf("parse resource metadata: %w", err)
	}
	return metadata.Enabled, nil
}

func (m *Manager) writePersonalMetadata(ctx context.Context, write resourceMetadataWrite) error {
	content, err := json.Marshal(resourceMetadata{Enabled: write.enabled})
	if err != nil {
		return err
	}
	return m.supervisor.WriteFileAs(ctx, privproto.WriteFileAsArgs{
		Username: write.username, Path: filepath.Join(write.path, ".webchat.json"),
		ContentBase64: base64.StdEncoding.EncodeToString(content), Mode: 0o600,
	})
}

func writeResourceMetadata(path string, enabled bool) error {
	content, err := json.Marshal(resourceMetadata{Enabled: enabled})
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(path, ".webchat.json"), content, 0o600)
}

func hasDirectoryMetadata(entries []privproto.DirEntry) bool {
	for _, entry := range entries {
		if entry.Name == ".webchat.json" && entry.Type == "file" {
			return true
		}
	}
	return false
}
