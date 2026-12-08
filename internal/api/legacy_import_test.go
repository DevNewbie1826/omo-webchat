//go:build unix || darwin || linux

package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/cursorstore"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/sendqueue"
)

func TestLegacyImportRewritesMappedPathsAndFiltersQueues(t *testing.T) {
	fixture := newLegacyImportFixture(t)
	stateHash := hashLegacyFile(t, fixture.sourceStatePath)
	queueHash := hashLegacyFile(t, fixture.sourceQueuePath)

	report, err := prepareLegacyImport(fixture.targetDir, fixture.config)
	if err != nil {
		t.Fatal(err)
	}
	if report == nil || !report.Imported {
		t.Fatalf("import report = %+v, want imported", report)
	}
	if !equalStrings(report.ImportedWorkspaces, []string{"ws-mapped"}) {
		t.Fatalf("imported workspaces = %v", report.ImportedWorkspaces)
	}
	if len(report.SkippedWorkspaces) != 1 ||
		report.SkippedWorkspaces[0].ID != "ws-unmapped" ||
		report.SkippedWorkspaces[0].Reason != "no_path_mapping" {
		t.Fatalf("skipped workspaces = %+v", report.SkippedWorkspaces)
	}
	if !equalStrings(report.ImportedChats, []string{"chat-good-1", "chat-good-2"}) {
		t.Fatalf("imported chats = %v", report.ImportedChats)
	}
	if len(report.SkippedChats) != 1 || report.SkippedChats[0].ID != "chat-skipped" {
		t.Fatalf("skipped chats = %+v", report.SkippedChats)
	}
	if !equalStrings(report.DroppedQueueChats, []string{"chat-skipped", "orphan"}) {
		t.Fatalf("dropped queue chats = %v", report.DroppedQueueChats)
	}

	cursors, err := cursorstore.Open(filepath.Join(fixture.targetDir, "state-v2.json"))
	if err != nil {
		t.Fatal(err)
	}
	workspaces := cursors.ListWorkspaces()
	if len(workspaces) != 1 || workspaces[0].Path != fixture.projectDir {
		t.Fatalf("imported workspaces = %+v", workspaces)
	}
	chat, err := cursors.GetChat("chat-good-1")
	if err != nil {
		t.Fatal(err)
	}
	wantCWD := filepath.Join(fixture.projectDir, "sub")
	wantSession := filepath.Join(fixture.legacyAgentDir, "sessions", "chat-good-1.jsonl")
	if chat.CWD != wantCWD || chat.SessionFile != wantSession {
		t.Fatalf("imported chat paths = cwd %q session %q, want %q and %q", chat.CWD, chat.SessionFile, wantCWD, wantSession)
	}
	secondChat, err := cursors.GetChat("chat-good-2")
	if err != nil || secondChat.SessionFile != filepath.Join(fixture.legacyAgentDir, "sessions", "chat-good-2.jsonl") {
		t.Fatalf("second imported chat = %+v, %v", secondChat, err)
	}
	if _, err := cursors.GetChat("chat-skipped"); err == nil {
		t.Fatal("chat from an unmapped workspace was imported")
	}
	var cursorLayout map[string]bool
	if err := json.Unmarshal(cursors.GetLayout(), &cursorLayout); err != nil || !cursorLayout["legacy"] {
		t.Fatalf("legacy cursor layout = %s, %v", cursors.GetLayout(), err)
	}

	identities, err := openIdentityStore(filepath.Join(fixture.targetDir, "identity-v1.json"), cursors)
	if err != nil {
		t.Fatal(err)
	}
	authorizer := identity.NewAuthorizer(identities, func(projectID string) bool {
		_, err := cursors.GetWorkspace(projectID)
		return err == nil
	})
	if role := authorizer.ProjectRole("local", "ws-mapped"); role != identity.RoleOwner {
		t.Fatalf("local role on imported workspace = %v, want owner", role)
	}
	if role := authorizer.ProjectRole("local", "ws-unmapped"); role != identity.RoleNone {
		t.Fatalf("local role on skipped workspace = %v, want none", role)
	}
	var localLayout map[string]bool
	if err := json.Unmarshal(identities.Layout("local"), &localLayout); err != nil || !localLayout["legacy"] {
		t.Fatalf("local identity layout = %s, %v", identities.Layout("local"), err)
	}

	queue, err := sendqueue.Load(filepath.Join(fixture.targetDir, "queue-v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	kept := queue.Snapshot("chat-good-1")
	if len(kept.Items) != 1 || kept.Items[0].ID != "queue-good" {
		t.Fatalf("imported queue = %+v", kept)
	}
	for _, dropped := range []string{"chat-skipped", "orphan"} {
		if snapshot := queue.Snapshot(dropped); len(snapshot.Items) != 0 || snapshot.Dispatching != nil {
			t.Errorf("queue for %s survived import: %+v", dropped, snapshot)
		}
	}
	if hashLegacyFile(t, fixture.sourceStatePath) != stateHash || hashLegacyFile(t, fixture.sourceQueuePath) != queueHash {
		t.Fatal("legacy source files changed during import")
	}

	stateTargetHash := hashLegacyFile(t, filepath.Join(fixture.targetDir, "state-v2.json"))
	queueTargetHash := hashLegacyFile(t, filepath.Join(fixture.targetDir, "queue-v1.json"))
	reportTargetHash := hashLegacyFile(t, filepath.Join(fixture.targetDir, "legacy-import-report.json"))
	if err := os.WriteFile(fixture.sourceStatePath, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	secondReport, err := prepareLegacyImport(fixture.targetDir, fixture.config)
	if err != nil || !secondReport.Imported {
		t.Fatalf("second startup report = %+v, %v", secondReport, err)
	}
	if hashLegacyFile(t, filepath.Join(fixture.targetDir, "state-v2.json")) != stateTargetHash ||
		hashLegacyFile(t, filepath.Join(fixture.targetDir, "queue-v1.json")) != queueTargetHash ||
		hashLegacyFile(t, filepath.Join(fixture.targetDir, "legacy-import-report.json")) != reportTargetHash {
		t.Fatal("second startup rewrote the imported state, queue, or report")
	}
}

func TestLegacyImportRejectsCorruptStateBeforeWritingTargetFiles(t *testing.T) {
	fixture := newLegacyImportFixture(t)
	if err := os.WriteFile(fixture.sourceStatePath, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}

	_, err := prepareLegacyImport(fixture.targetDir, fixture.config)
	if err == nil || !strings.Contains(err.Error(), fixture.sourceStatePath) {
		t.Fatalf("corrupt legacy state error = %v, want source file path", err)
	}
	files, err := os.ReadDir(fixture.targetDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 0 {
		t.Fatalf("target state volume contains files after corrupt import: %v", files)
	}
}
