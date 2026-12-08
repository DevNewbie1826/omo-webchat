package accounts

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

type personalResourceInstall struct {
	account identity.Account
	root    string
	request ResourceRequest
}

func (m *Manager) installPersonalResource(ctx context.Context, install personalResourceInstall) error {
	parent := filepath.Dir(install.root)
	entries, err := m.supervisor.ListDirAs(ctx, privproto.ListDirAsArgs{
		Username: install.account.Username, Path: parent,
	})
	if err != nil {
		return fmt.Errorf("list personal agent directory: %w", err)
	}
	if !hasDirectory(entries.Entries, filepath.Base(install.root)) {
		if err := m.supervisor.MkdirAs(ctx, privproto.MkdirAsArgs{
			Username: install.account.Username, Path: install.root, Mode: 0o700,
		}); err != nil {
			return fmt.Errorf("create personal resource root: %w", err)
		}
	}
	destination := filepath.Join(install.root, install.request.Name)
	switch install.request.Source {
	case "zip":
		if err := m.supervisor.ExtractZipAs(ctx, privproto.ExtractZipAsArgs{
			Username:  install.account.Username,
			ZipBase64: base64.StdEncoding.EncodeToString(install.request.Archive),
			Dst:       destination,
		}); err != nil {
			return fmt.Errorf("extract personal skill: %w", err)
		}
	case "git":
		if err := m.supervisor.CloneAs(ctx, privproto.CloneAsArgs{
			Username: install.account.Username, URL: install.request.URL, Dst: destination,
		}); err != nil {
			return fmt.Errorf("clone personal resource: %w", err)
		}
	default:
		return ErrResourceInvalid
	}
	return m.writePersonalMetadata(ctx, resourceMetadataWrite{
		username: install.account.Username, path: destination, enabled: true,
	})
}

func (m *Manager) installSharedResource(ctx context.Context, request ResourceRequest, root string) (resultErr error) {
	if err := os.MkdirAll(root, 0o700); err != nil {
		return fmt.Errorf("create shared resource root: %w", err)
	}
	target := filepath.Join(root, request.Name)
	if !beneathResourceRoot(root, target) {
		return ErrResourceInvalid
	}
	if _, err := os.Lstat(target); err == nil {
		return ErrResourceExists
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("inspect shared resource path: %w", err)
	}
	staging, err := os.MkdirTemp(root, ".resource-")
	if err != nil {
		return fmt.Errorf("create shared resource staging directory: %w", err)
	}
	defer func() { resultErr = errors.Join(resultErr, os.RemoveAll(staging)) }()
	if err := unpackSharedSource(ctx, request, staging); err != nil {
		return err
	}
	if err := writeResourceMetadata(staging, true); err != nil {
		return err
	}
	if err := os.Rename(staging, target); err != nil {
		return fmt.Errorf("publish shared resource: %w", err)
	}
	if err := m.applyResourceACL(ctx, request); err != nil {
		return errors.Join(err, os.RemoveAll(target))
	}
	return nil
}

func unpackSharedSource(ctx context.Context, request ResourceRequest, staging string) error {
	switch request.Source {
	case "zip":
		return unpackSkillArchive(request.Archive, staging)
	case "git":
		checkout := filepath.Join(staging, "checkout")
		command := exec.CommandContext(ctx, "git", "-c", "core.hooksPath=/dev/null",
			"-c", "protocol.allow=never", "-c", "protocol.https.allow=always",
			"clone", "--depth", "1", "--no-recurse-submodules", "--", request.URL, checkout)
		command.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_ALLOW_PROTOCOL=https",
			"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
		if output, err := command.CombinedOutput(); err != nil {
			return fmt.Errorf("clone shared resource: %w: %s", err, strings.TrimSpace(string(output)))
		}
		return os.Rename(checkout, staging)
	default:
		return ErrResourceInvalid
	}
}
