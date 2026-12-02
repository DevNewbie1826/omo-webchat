package sendqueue

import (
	"path/filepath"
	"testing"
)

func TestSetDispatchTextSurvivesRestartBeforeReconciliation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "queue-v1.json")
	store, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Append("chat", Item{Text: "queued prompt", AuthorID: "alice"}); err != nil {
		t.Fatal(err)
	}
	item, ok, err := store.BeginDispatch("chat")
	if err != nil || !ok {
		t.Fatalf("begin dispatch = (%+v, %v, %v)", item, ok, err)
	}
	preparedText := "⟦from:Alice|alice⟧\nqueued prompt"
	beforeRevision := store.Snapshot("chat").Revision
	revision, err := store.SetDispatchText("chat", item.DeliveryID, preparedText)
	if err != nil {
		t.Fatal(err)
	}
	if revision != beforeRevision {
		t.Fatalf("setting hidden dispatch text changed queue revision: got %d, want %d", revision, beforeRevision)
	}
	if _, err := store.MarkDispatchAttempted("chat", item.DeliveryID, "history-root"); err != nil {
		t.Fatal(err)
	}

	restarted, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	dispatching := restarted.Snapshot("chat").Dispatching
	if dispatching == nil || dispatching.Text != "queued prompt" ||
		dispatching.DispatchText != preparedText || dispatching.HistoryCursor != "history-root" {
		t.Fatalf("restarted dispatch = %+v, want raw queue text, prepared dispatch text, and history cursor", dispatching)
	}
}

func TestRestoreDispatchKeepsRawTextForSendTimeFormatting(t *testing.T) {
	store, err := Load(filepath.Join(t.TempDir(), "queue-v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Append("chat", Item{Text: "queued prompt", AuthorID: "alice"}); err != nil {
		t.Fatal(err)
	}
	item, ok, err := store.BeginDispatch("chat")
	if err != nil || !ok {
		t.Fatalf("begin dispatch = (%+v, %v, %v)", item, ok, err)
	}
	if _, err := store.SetDispatchText("chat", item.DeliveryID, "⟦from:Alice|alice⟧\nqueued prompt"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.RestoreDispatch("chat", item.DeliveryID); err != nil {
		t.Fatal(err)
	}

	snapshot := store.Snapshot("chat")
	if len(snapshot.Items) != 1 || snapshot.Items[0].Text != "queued prompt" || snapshot.Items[0].DispatchText != "" {
		t.Fatalf("restored queue item = %+v, want raw text without prepared dispatch payload", snapshot.Items)
	}
}
