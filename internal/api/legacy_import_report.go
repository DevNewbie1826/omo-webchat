package api

import (
	"net/http"
)

const legacyImportReportFile = "legacy-import-report.json"

// LegacyImportReport summarizes the one-time host-state migration.
type LegacyImportReport struct {
	Version              int                `json:"version"`
	Imported             bool               `json:"imported"`
	ImportedWorkspaces   []string           `json:"importedWorkspaces"`
	ImportedChats        []string           `json:"importedChats"`
	SkippedWorkspaces    []LegacyImportSkip `json:"skippedWorkspaces"`
	SkippedChats         []LegacyImportSkip `json:"skippedChats"`
	UnmappedSessionFiles []LegacyImportSkip `json:"unmappedSessionFiles"`
	DroppedQueueChats    []string           `json:"droppedQueueChats"`
}

// LegacyImportSkip identifies one workspace or chat omitted from migration.
type LegacyImportSkip struct {
	ID     string `json:"id"`
	Path   string `json:"path,omitempty"`
	Reason string `json:"reason"`
}

func (s *Server) handleGetLegacyImportReport(w http.ResponseWriter, _ *http.Request) {
	if s.legacyImportReport == nil {
		writeError(w, http.StatusNotFound, "legacy import report not found")
		return
	}
	writeJSON(w, http.StatusOK, s.legacyImportReport)
}
