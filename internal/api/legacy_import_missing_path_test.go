//go:build unix || darwin || linux

package api

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/cursorstore"
)

func TestLegacyImportSkipsMappedWorkspaceWhenDirectoryIsMissing(t *testing.T) {
	fixture := newLegacyImportFixture(t)
	data, err := os.ReadFile(fixture.sourceStatePath)
	if err != nil {
		t.Fatal(err)
	}
	var state cursorstore.State
	if err := json.Unmarshal(data, &state); err != nil {
		t.Fatal(err)
	}
	state.Workspaces = append(state.Workspaces, cursorstore.Workspace{
		ID: "ws-missing", Name: "Missing", Path: "/host/projects/missing",
	})
	state.Chats["chat-missing"] = cursorstore.Chat{
		ID: "chat-missing", WorkspaceID: "ws-missing", CWD: "/host/projects/missing",
		SessionFile: "/host/.omo/agent/sessions/chat-missing.jsonl", Name: "Missing",
		NameSource: "user", CreatedAt: 4,
	}
	data, err = json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fixture.sourceStatePath, data, 0o600); err != nil {
		t.Fatal(err)
	}

	report, err := prepareLegacyImport(fixture.targetDir, fixture.config)
	if err != nil {
		t.Fatal(err)
	}
	missingWorkspaceSkipped := false
	for _, skipped := range report.SkippedWorkspaces {
		if skipped.ID == "ws-missing" && skipped.Reason == "path_missing" {
			missingWorkspaceSkipped = true
		}
	}
	if len(report.SkippedWorkspaces) != 2 || !missingWorkspaceSkipped {
		t.Fatalf("skipped workspaces = %+v", report.SkippedWorkspaces)
	}
	missingChatSkipped := false
	for _, skipped := range report.SkippedChats {
		if skipped.ID == "chat-missing" && skipped.Reason == "workspace_not_imported" {
			missingChatSkipped = true
		}
	}
	if len(report.SkippedChats) != 2 || !missingChatSkipped {
		t.Fatalf("skipped chats = %+v", report.SkippedChats)
	}
}
