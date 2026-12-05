package api

import (
	"os"
	"testing"
)

func TestLegacyImportDoesNotChangePasswordOnlyState(t *testing.T) {
	fixture := newLegacyImportFixture(t)
	fixture.config.MultiUser = false
	stateHash := hashLegacyFile(t, fixture.sourceStatePath)
	queueHash := hashLegacyFile(t, fixture.sourceQueuePath)

	report, err := prepareLegacyImport(fixture.targetDir, fixture.config)
	if err != nil || report != nil {
		t.Fatalf("password-only import result = %+v, %v; want no import", report, err)
	}
	entries, err := os.ReadDir(fixture.targetDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("password-only state volume changed: %v", entries)
	}
	if hashLegacyFile(t, fixture.sourceStatePath) != stateHash || hashLegacyFile(t, fixture.sourceQueuePath) != queueHash {
		t.Fatal("password-only startup changed legacy source files")
	}
}
