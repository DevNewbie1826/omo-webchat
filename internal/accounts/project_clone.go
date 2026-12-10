package accounts

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/cursorstore"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

// projectCloneTimeout bounds a full-history clone; the supervisor caps requests at 30 minutes.
const projectCloneTimeout = 15 * time.Minute

const maxCloneFailureRunes = 300

// CloneProject clones the workspace's pending repository as the requesting
// user. A non-empty folder means an earlier clone landed, so it is skipped.
func (m *Manager) CloneProject(ctx context.Context, workspace cursorstore.Workspace) error {
	settings, _ := m.identities.ProjectSettings(workspace.ID)
	clone := settings.PendingClone
	if clone.URL == "" {
		return nil
	}
	empty, err := folderEmpty(workspace.Path)
	if err != nil {
		return fmt.Errorf("inspect project folder before clone: %w", err)
	}
	if !empty {
		m.logger.WarnContext(ctx, "project folder is not empty; skipping pending clone", "workspace_id", workspace.ID)
		return nil
	}
	account, err := m.Provision(ctx, clone.UserID)
	if err != nil {
		return fmt.Errorf("clone %s: %w", clone.URL, err)
	}
	cloneCtx, cancel := context.WithTimeout(ctx, projectCloneTimeout)
	defer cancel()
	if err := m.supervisor.CloneProjectAs(cloneCtx, privproto.CloneProjectAsArgs{
		Username: account.Username, URL: clone.URL, Dst: workspace.Path,
	}); err != nil {
		return fmt.Errorf("%w: clone %s: %s", ErrProvisioning, clone.URL, cloneFailureDetail(err))
	}
	return nil
}

// ClearPendingClone forgets the workspace's clone once it landed or was skipped.
func (m *Manager) ClearPendingClone(workspaceID string) error {
	return m.identities.SetProjectPendingClone(workspaceID, identity.ProjectClone{})
}

func (m *Manager) clonePending(workspaceID string) bool {
	settings, _ := m.identities.ProjectSettings(workspaceID)
	return settings.PendingClone.URL != ""
}

func folderEmpty(path string) (bool, error) {
	dir, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer dir.Close()
	if _, err := dir.Readdirnames(1); errors.Is(err, io.EOF) {
		return true, nil
	} else if err != nil {
		return false, err
	}
	return false, nil
}

// cloneFailureDetail keeps git's own diagnosis (from "fatal:" or ssh's "ERROR:") on one short line.
func cloneFailureDetail(err error) string {
	message := err.Error()
	start := -1
	for _, marker := range []string{"ERROR:", "fatal:"} {
		if index := strings.Index(message, marker); index >= 0 && (start < 0 || index < start) {
			start = index
		}
	}
	if start >= 0 {
		message = message[start:]
	}
	message = strings.ToValidUTF8(strings.Join(strings.Fields(message), " "), "?")
	if runes := []rune(message); len(runes) > maxCloneFailureRunes {
		message = string(runes[:maxCloneFailureRunes]) + "..."
	}
	return message
}
