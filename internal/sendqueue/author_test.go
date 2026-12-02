package sendqueue

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestAuthorIDSurvivesQueueRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "queue-v1.json")
	store, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Append("chat", Item{Text: "queued", AuthorID: "u-b"}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var persisted struct {
		Chats map[string]struct {
			Items []map[string]json.RawMessage `json:"items"`
		} `json:"chats"`
	}
	if err := json.Unmarshal(raw, &persisted); err != nil {
		t.Fatal(err)
	}
	var authorID string
	if err := json.Unmarshal(persisted.Chats["chat"].Items[0]["authorId"], &authorID); err != nil || authorID != "u-b" {
		t.Fatalf("persisted authorId = %q, decode error = %v, want u-b", authorID, err)
	}

	restarted, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	items := restarted.Snapshot("chat").Items
	if len(items) != 1 || items[0].AuthorID != "u-b" {
		t.Fatalf("restarted author = %+v, want queued author u-b", items)
	}
}
