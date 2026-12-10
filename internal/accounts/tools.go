package accounts

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

// Tools are executables in the user's ~/.local/bin, first on every engine's
// PATH. Content is staged in <stateDir>/uploads, then the supervisor copies it
// in as the user with mode 0755.

var (
	ErrToolInvalid  = errors.New("accounts: invalid tool")
	ErrToolTooLarge = errors.New("accounts: tool exceeds the size limit")
	ErrToolSource   = errors.New("accounts: tool content could not be read")
	ErrToolExists   = errors.New("accounts: a directory already uses the tool name")
	ErrToolMissing  = errors.New("accounts: tool not found")
)

// MaxToolBytes caps one installed tool.
const MaxToolBytes = 256 << 20

// toolCopyTimeout replaces the supervisor's 30 s default for large copies.
const toolCopyTimeout = 5 * time.Minute

var toolNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,127}$`)

type Tool struct {
	Name    string `json:"name"`
	Size    int64  `json:"size"`
	Symlink bool   `json:"symlink,omitempty"`
}

// ValidToolName rejects dot-files, path separators and shell-hostile names.
func ValidToolName(name string) bool { return toolNamePattern.MatchString(name) }

func (m *Manager) ListTools(ctx context.Context, userID string) ([]Tool, error) {
	m.toolsMu.Lock()
	defer m.toolsMu.Unlock()
	dir, err := m.toolDirectory(ctx, userID, false)
	if err != nil {
		return nil, err
	}
	tools := make([]Tool, 0, len(dir.entries))
	for _, entry := range dir.entries {
		if (entry.Type == "file" || entry.Type == "symlink") && ValidToolName(entry.Name) {
			tools = append(tools, Tool{Name: entry.Name, Size: entry.Size, Symlink: entry.Type == "symlink"})
		}
	}
	slices.SortFunc(tools, func(a, b Tool) int { return strings.Compare(a.Name, b.Name) })
	return tools, nil
}

// InstallTool reads at most MaxToolBytes from content and installs it as
// ~/.local/bin/<name>, replacing a file or symlink of the same name.
func (m *Manager) InstallTool(ctx context.Context, userID, name string, content io.Reader) (Tool, error) {
	if !ValidToolName(name) {
		return Tool{}, ErrToolInvalid
	}
	if _, err := m.provisionedAccount(userID); err != nil {
		return Tool{}, err
	}
	staged, size, err := m.stageTool(content)
	if err != nil {
		return Tool{}, err
	}
	defer os.Remove(staged)

	m.toolsMu.Lock()
	defer m.toolsMu.Unlock()
	dir, err := m.toolDirectory(ctx, userID, true)
	if err != nil {
		return Tool{}, err
	}
	destination := filepath.Join(dir.path, name)
	if index := slices.IndexFunc(dir.entries, func(entry privproto.DirEntry) bool { return entry.Name == name }); index >= 0 {
		if dir.entries[index].Type == "dir" {
			return Tool{}, ErrToolExists
		}
		// copy-file-as never overwrites; the old binary goes first.
		if err := m.supervisor.RemoveAs(ctx, privproto.RemoveAsArgs{Username: dir.account.Username, Path: destination}); err != nil {
			return Tool{}, fmt.Errorf("remove previous tool: %w", err)
		}
	}
	copyCtx, cancel := context.WithTimeout(ctx, toolCopyTimeout)
	defer cancel()
	if err := m.supervisor.CopyFileAs(copyCtx, privproto.CopyFileAsArgs{
		Username: dir.account.Username, Src: staged, Dst: destination, Mode: 0o755,
	}); err != nil {
		return Tool{}, fmt.Errorf("install tool: %w", err)
	}
	return Tool{Name: name, Size: size}, nil
}

func (m *Manager) RemoveTool(ctx context.Context, userID, name string) error {
	if !ValidToolName(name) {
		return ErrToolInvalid
	}
	m.toolsMu.Lock()
	defer m.toolsMu.Unlock()
	dir, err := m.toolDirectory(ctx, userID, false)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(dir.entries, func(entry privproto.DirEntry) bool {
		return entry.Name == name && (entry.Type == "file" || entry.Type == "symlink")
	}) {
		return ErrToolMissing
	}
	if err := m.supervisor.RemoveAs(ctx, privproto.RemoveAsArgs{Username: dir.account.Username, Path: filepath.Join(dir.path, name)}); err != nil {
		return fmt.Errorf("remove tool: %w", err)
	}
	return nil
}

// stageTool writes content to a server-owned 0600 file the root supervisor
// may read (openCopySource allows stateDir).
func (m *Manager) stageTool(content io.Reader) (path string, size int64, resultErr error) {
	uploads := filepath.Join(m.stateDir, "uploads")
	if err := os.MkdirAll(uploads, 0o700); err != nil {
		return "", 0, fmt.Errorf("create upload staging directory: %w", err)
	}
	file, err := os.CreateTemp(uploads, "tool-*")
	if err != nil {
		return "", 0, fmt.Errorf("create tool staging file: %w", err)
	}
	defer func() {
		if resultErr != nil {
			_ = os.Remove(file.Name())
		}
	}()
	size, copyErr := io.Copy(file, io.LimitReader(content, MaxToolBytes+1))
	if err := file.Close(); err != nil && copyErr == nil {
		return "", 0, fmt.Errorf("write tool staging file: %w", err)
	}
	switch {
	case copyErr != nil:
		return "", 0, fmt.Errorf("%w: %w", ErrToolSource, copyErr)
	case size > MaxToolBytes:
		return "", 0, ErrToolTooLarge
	case size == 0:
		return "", 0, ErrToolInvalid
	}
	return file.Name(), size, nil
}

type toolDirectory struct {
	account identity.Account
	path    string
	entries []privproto.DirEntry
}

// toolDirectory lists ~/.local/bin; with create it makes the missing levels.
func (m *Manager) toolDirectory(ctx context.Context, userID string, create bool) (toolDirectory, error) {
	account, err := m.provisionedAccount(userID)
	if err != nil {
		return toolDirectory{}, err
	}
	dir := toolDirectory{account: account, path: filepath.Join(account.Home, ".local", "bin")}
	current, created := account.Home, false
	for _, level := range []string{".local", "bin"} {
		parent := current
		current = filepath.Join(current, level)
		if !created {
			listing, err := m.supervisor.ListDirAs(ctx, privproto.ListDirAsArgs{Username: account.Username, Path: parent})
			if err != nil {
				return toolDirectory{}, fmt.Errorf("list %s: %w", parent, err)
			}
			if hasDirectory(listing.Entries, level) {
				continue
			}
		}
		if !create {
			return dir, nil
		}
		if err := m.supervisor.MkdirAs(ctx, privproto.MkdirAsArgs{Username: account.Username, Path: current, Mode: 0o755}); err != nil {
			return toolDirectory{}, fmt.Errorf("create %s: %w", current, err)
		}
		created = true
	}
	if created {
		return dir, nil
	}
	listing, err := m.supervisor.ListDirAs(ctx, privproto.ListDirAsArgs{Username: account.Username, Path: dir.path})
	if err != nil {
		return toolDirectory{}, fmt.Errorf("list tool directory: %w", err)
	}
	dir.entries = listing.Entries
	return dir, nil
}

func (m *Manager) provisionedAccount(userID string) (identity.Account, error) {
	account, ok := m.identities.Account(userID)
	if !ok || !account.Provisioned || account.Deleted {
		return identity.Account{}, fmt.Errorf("%w: user %q has no provisioned account", ErrProvisioning, userID)
	}
	return account, nil
}
