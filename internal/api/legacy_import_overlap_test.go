package api

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLegacyImportRefusesTargetInsideLegacyMount(t *testing.T) {
	fixture := newLegacyImportFixture(t)
	sourceStateHash := hashLegacyFile(t, fixture.sourceStatePath)
	sourceQueueHash := hashLegacyFile(t, fixture.sourceQueuePath)
	fixture.config.LegacyStateDir = filepath.Dir(fixture.sourceStatePath)
	targetDir := filepath.Join(fixture.config.LegacyStateDir, "new-state")

	_, err := prepareLegacyImport(targetDir, fixture.config)
	if err == nil || !strings.Contains(err.Error(), "directories must be separate") {
		t.Fatalf("overlapping import error = %v", err)
	}
	if hashLegacyFile(t, fixture.sourceStatePath) != sourceStateHash ||
		hashLegacyFile(t, fixture.sourceQueuePath) != sourceQueueHash {
		t.Fatal("legacy source files changed after the overlapping import was refused")
	}
	if _, err := os.Lstat(targetDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("target inside legacy mount was created: %v", err)
	}
}
