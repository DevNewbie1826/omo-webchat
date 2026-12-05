package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/config"
	"github.com/DevNewbie1826/omo-webchat/internal/cursorstore"
	"github.com/DevNewbie1826/omo-webchat/internal/sendqueue"
)

type legacyImportFixture struct {
	config          *config.Config
	sourceStatePath string
	sourceQueuePath string
	targetDir       string
	projectDir      string
	legacyAgentDir  string
}

func newLegacyImportFixture(t *testing.T) legacyImportFixture {
	t.Helper()
	root := t.TempDir()
	var err error
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	projectDir := filepath.Join(root, "projects", "mapped")
	if err := os.MkdirAll(filepath.Join(projectDir, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	legacyAgentDir := filepath.Join(t.TempDir(), "legacy-agent")
	if err := os.MkdirAll(legacyAgentDir, 0o700); err != nil {
		t.Fatal(err)
	}
	legacyStateDir := t.TempDir()
	statePath := filepath.Join(legacyStateDir, "state-v2.json")
	queuePath := filepath.Join(legacyStateDir, "queue-v1.json")
	state := cursorstore.State{
		Workspaces: []cursorstore.Workspace{
			{ID: "ws-mapped", Name: "Mapped", Path: "/host/projects/mapped"},
			{ID: "ws-unmapped", Name: "Unmapped", Path: "/unmapped/workspace"},
		},
		Chats: map[string]cursorstore.Chat{
			"chat-good-1": {
				ID: "chat-good-1", WorkspaceID: "ws-mapped", CWD: "/host/projects/mapped/sub",
				SessionFile: "/host/.omo/agent/sessions/chat-good-1.jsonl", Name: "First",
				NameSource: "user", CreatedAt: 1,
			},
			"chat-good-2": {
				ID: "chat-good-2", WorkspaceID: "ws-mapped", CWD: "/host/projects/mapped",
				SessionFile: "/host/.omo/agent/sessions/chat-good-2.jsonl", Name: "Second",
				NameSource: "user", CreatedAt: 2,
			},
			"chat-skipped": {
				ID: "chat-skipped", WorkspaceID: "ws-unmapped", CWD: "/unmapped/workspace",
				SessionFile: "/host/.omo/agent/sessions/chat-skipped.jsonl", Name: "Skipped",
				NameSource: "user", CreatedAt: 3,
			},
		},
		Layout:               json.RawMessage(`{"legacy":true}`),
		EnrollmentTombstones: map[string]bool{"retired": true},
	}
	rawState, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statePath, rawState, 0o600); err != nil {
		t.Fatal(err)
	}
	queue, err := sendqueue.Load(queuePath)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range []struct {
		chatID string
		id     string
	}{
		{chatID: "chat-good-1", id: "queue-good"},
		{chatID: "chat-skipped", id: "queue-skipped"},
		{chatID: "orphan", id: "queue-orphan"},
	} {
		if _, _, err := queue.Append(item.chatID, sendqueue.Item{ID: item.id, Text: item.id, CreatedAt: 1}); err != nil {
			t.Fatal(err)
		}
	}
	return legacyImportFixture{
		config: &config.Config{
			MultiUser: true, Root: root, LegacyStateDir: legacyStateDir, LegacyAgentDir: legacyAgentDir,
			LegacyPathMap: []config.PathMapping{
				{HostPrefix: "/host", ContainerPrefix: filepath.Join(root, "fallback")},
				{HostPrefix: "/host/projects/mapped", ContainerPrefix: projectDir},
				{HostPrefix: "/host/.omo/agent", ContainerPrefix: legacyAgentDir},
			},
		},
		sourceStatePath: statePath,
		sourceQueuePath: queuePath,
		targetDir:       t.TempDir(),
		projectDir:      projectDir,
		legacyAgentDir:  legacyAgentDir,
	}
}

func hashLegacyFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func equalStrings(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	left, right := slices.Clone(got), slices.Clone(want)
	sort.Strings(left)
	sort.Strings(right)
	return slices.Equal(left, right)
}
