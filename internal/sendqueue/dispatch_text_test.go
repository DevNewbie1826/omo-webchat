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
	if dispatching == nil || dispatching.Text != preparedText || dispatching.HistoryCursor != "history-root" {
		t.Fatalf("restarted dispatch = %+v, want its original prepared text and history cursor", dispatching)
	}
}
