package identity

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestOpen_rejectsAllocatorThatWouldReusePersistedAccountID(t *testing.T) {
	path := filepath.Join(t.TempDir(), "identity-v1.json")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.PutUser(User{ID: "u-editor"}); err != nil {
		t.Fatal(err)
	}
	idRange, err := NewUIDRange(20_000, 20_010)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ReserveAccount(AccountAllocation{
		UserID: "u-editor", Username: "omo-u-test", Home: filepath.Join(t.TempDir(), "omo-u-test"),
	}, idRange); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var state map[string]json.RawMessage
	if err := json.Unmarshal(raw, &state); err != nil {
		t.Fatal(err)
	}
	state["nextAccountID"], err = json.Marshal(20_000)
	if err != nil {
		t.Fatal(err)
	}
	raw, err = json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := Open(path); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("Open error = %v, want ErrCorrupt for an allocator that can reuse an ID", err)
	}
}
