package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"

	"github.com/DevNewbie1826/omo-webchat/internal/atomicfile"
	"github.com/DevNewbie1826/omo-webchat/internal/config"
	"github.com/DevNewbie1826/omo-webchat/internal/cursorstore"
	"github.com/DevNewbie1826/omo-webchat/internal/sendqueue"
)

func prepareLegacyImport(stateDir string, cfg *config.Config) (*LegacyImportReport, error) {
	if cfg == nil || !cfg.MultiUser {
		return nil, nil
	}
	if cfg.LegacyStateDir != "" {
		if err := legacyImportDirsSeparate(stateDir, cfg.LegacyStateDir); err != nil {
			return nil, err
		}
	}
	statePath := filepath.Join(stateDir, "state-v2.json")
	identityPath := filepath.Join(stateDir, "identity-v1.json")
	stateExists, err := legacyPathExists(statePath)
	if err != nil {
		return nil, err
	}
	identityExists, err := legacyPathExists(identityPath)
	if err != nil {
		return nil, err
	}
	if stateExists || identityExists || cfg.LegacyStateDir == "" {
		return readLegacyImportReport(filepath.Join(stateDir, legacyImportReportFile))
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return nil, fmt.Errorf("create state directory for legacy import: %w", err)
	}
	return importLegacyInstall(stateDir, cfg)
}

func importLegacyInstall(stateDir string, cfg *config.Config) (*LegacyImportReport, error) {
	sourceStatePath := filepath.Join(cfg.LegacyStateDir, "state-v2.json")
	rawState, err := os.ReadFile(sourceStatePath)
	if err != nil {
		return nil, fmt.Errorf("read legacy state %s: %w", sourceStatePath, err)
	}
	var source cursorstore.State
	if err := json.Unmarshal(rawState, &source); err != nil {
		return nil, fmt.Errorf("decode legacy state %s: %w", sourceStatePath, err)
	}
	if source.Workspaces == nil {
		source.Workspaces = []cursorstore.Workspace{}
	}
	if source.Chats == nil {
		source.Chats = make(map[string]cursorstore.Chat)
	}

	report := &LegacyImportReport{
		Version: 1, Imported: true, ImportedWorkspaces: []string{}, ImportedChats: []string{},
		SkippedWorkspaces: []LegacyImportSkip{}, SkippedChats: []LegacyImportSkip{},
		UnmappedSessionFiles: []LegacyImportSkip{}, DroppedQueueChats: []string{},
	}
	imported := cursorstore.State{
		Workspaces: []cursorstore.Workspace{}, Chats: make(map[string]cursorstore.Chat),
		Layout: append(json.RawMessage(nil), source.Layout...),
	}
	if source.EnrollmentTombstones != nil {
		imported.EnrollmentTombstones = make(map[string]bool, len(source.EnrollmentTombstones))
		for id, tombstone := range source.EnrollmentTombstones {
			imported.EnrollmentTombstones[id] = tombstone
		}
	}
	workspacePaths := make(map[string]string, len(source.Workspaces))
	seenWorkspaces := make(map[string]struct{}, len(source.Workspaces))
	for _, workspace := range source.Workspaces {
		if workspace.ID == "" {
			return nil, fmt.Errorf("decode legacy state %s: workspace id is empty", sourceStatePath)
		}
		if _, exists := seenWorkspaces[workspace.ID]; exists {
			return nil, fmt.Errorf("decode legacy state %s: duplicate workspace %q", sourceStatePath, workspace.ID)
		}
		seenWorkspaces[workspace.ID] = struct{}{}
		mappedPath, ok := mapLegacyPath(workspace.Path, cfg.LegacyPathMap)
		if !ok {
			report.SkippedWorkspaces = append(report.SkippedWorkspaces, LegacyImportSkip{
				ID: workspace.ID, Path: workspace.Path, Reason: "no_path_mapping",
			})
			continue
		}
		mappedPath, reason := canonicalLegacyWorkspacePath(cfg.Root, mappedPath)
		if reason != "" {
			report.SkippedWorkspaces = append(report.SkippedWorkspaces, LegacyImportSkip{
				ID: workspace.ID, Path: workspace.Path, Reason: reason,
			})
			continue
		}
		workspace.Path = mappedPath
		imported.Workspaces = append(imported.Workspaces, workspace)
		workspacePaths[workspace.ID] = mappedPath
		report.ImportedWorkspaces = append(report.ImportedWorkspaces, workspace.ID)
	}

	chatIDs := make([]string, 0, len(source.Chats))
	for chatID := range source.Chats {
		chatIDs = append(chatIDs, chatID)
	}
	sort.Strings(chatIDs)
	for _, chatID := range chatIDs {
		chat := source.Chats[chatID]
		if chat.ID != "" && chat.ID != chatID {
			return nil, fmt.Errorf("decode legacy state %s: chat key %q does not match id %q", sourceStatePath, chatID, chat.ID)
		}
		chat.ID = chatID
		workspacePath, importedWorkspace := workspacePaths[chat.WorkspaceID]
		if !importedWorkspace {
			report.SkippedChats = append(report.SkippedChats, LegacyImportSkip{
				ID: chatID, Reason: "workspace_not_imported",
			})
			continue
		}
		cwd := workspacePath
		if chat.CWD != "" {
			mappedCWD, ok := mapLegacyPath(chat.CWD, cfg.LegacyPathMap)
			if !ok {
				report.SkippedChats = append(report.SkippedChats, LegacyImportSkip{
					ID: chatID, Reason: "cwd_no_path_mapping",
				})
				continue
			}
			cwd = mappedCWD
		}
		canonicalCWD, err := validatedChatCWD(workspacePath, cwd)
		if err != nil {
			report.SkippedChats = append(report.SkippedChats, LegacyImportSkip{
				ID: chatID, Reason: "cwd_unavailable_or_outside_workspace",
			})
			continue
		}
		chat.CWD = canonicalCWD
		if chat.SessionFile != "" && cfg.LegacyAgentDir != "" {
			legacyAgentDir := filepath.Clean(cfg.LegacyAgentDir)
			if pathWithin(legacyAgentDir, filepath.Clean(chat.SessionFile)) {
				chat.SessionFile = filepath.Clean(chat.SessionFile)
			} else {
				mappedSession, ok := mapLegacyPath(chat.SessionFile, cfg.LegacyPathMap)
				if ok && pathWithin(legacyAgentDir, mappedSession) {
					chat.SessionFile = mappedSession
				} else {
					report.UnmappedSessionFiles = append(report.UnmappedSessionFiles, LegacyImportSkip{
						ID: chatID, Reason: "session_file_not_mapped_to_legacy_agent_dir",
					})
				}
			}
		} else if chat.SessionFile != "" {
			report.UnmappedSessionFiles = append(report.UnmappedSessionFiles, LegacyImportSkip{
				ID: chatID, Reason: "legacy_agent_dir_not_configured",
			})
		}
		imported.Chats[chatID] = chat
		report.ImportedChats = append(report.ImportedChats, chatID)
	}

	sort.Strings(report.ImportedWorkspaces)
	sort.Strings(report.ImportedChats)
	sort.Slice(report.SkippedWorkspaces, func(i, j int) bool {
		return report.SkippedWorkspaces[i].ID < report.SkippedWorkspaces[j].ID
	})
	sort.Slice(report.SkippedChats, func(i, j int) bool {
		return report.SkippedChats[i].ID < report.SkippedChats[j].ID
	})
	sort.Slice(report.UnmappedSessionFiles, func(i, j int) bool {
		return report.UnmappedSessionFiles[i].ID < report.UnmappedSessionFiles[j].ID
	})

	allowedChat := make(map[string]struct{}, len(imported.Chats))
	for chatID := range imported.Chats {
		allowedChat[chatID] = struct{}{}
	}
	dropped, err := sendqueue.ImportFiltered(
		filepath.Join(cfg.LegacyStateDir, "queue-v1.json"),
		filepath.Join(stateDir, "queue-v1.json"),
		func(chatID string) bool {
			_, keep := allowedChat[chatID]
			return keep
		},
	)
	if err != nil {
		return nil, fmt.Errorf("import legacy send queue: %w", err)
	}
	report.DroppedQueueChats = dropped
	reportPath := filepath.Join(stateDir, legacyImportReportFile)
	if err := atomicfile.WriteJSON(reportPath, report, 0o600); err != nil {
		return nil, fmt.Errorf("write legacy import report %s: %w", reportPath, err)
	}
	if err := atomicfile.WriteJSON(filepath.Join(stateDir, "state-v2.json"), imported, 0o600); err != nil {
		return nil, fmt.Errorf("write imported state-v2.json: %w", err)
	}
	return report, nil
}

func readLegacyImportReport(path string) (*LegacyImportReport, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read legacy import report %s: %w", path, err)
	}
	var report LegacyImportReport
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&report); err != nil {
		return nil, fmt.Errorf("decode legacy import report %s: %w", path, err)
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("decode legacy import report %s: trailing data", path)
	}
	if report.Version != 1 || !report.Imported {
		return nil, fmt.Errorf("decode legacy import report %s: unsupported report", path)
	}
	return &report, nil
}

func legacyPathExists(path string) (bool, error) {
	_, err := os.Lstat(path)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return false, fmt.Errorf("inspect state path %s: %w", path, err)
}
