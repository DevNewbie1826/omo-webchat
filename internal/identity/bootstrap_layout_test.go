package identity

import (
	"bytes"
	"path/filepath"
	"testing"
)

func TestBootstrapLocalAdmin_preserves_invalidUTF8InLegacyLayout(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "identity-v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	layout := []byte("{\"panes\":[{\"id\":\"pane-\xff\"}]}")

	if err := store.BootstrapLocalAdmin([]string{"ws-legacy"}, layout); err != nil {
		t.Fatalf("bootstrap legacy layout: %v", err)
	}

	reopened, err := Open(store.path)
	if err != nil {
		t.Fatal(err)
	}
	if got := reopened.Layout("local"); !bytes.Equal(got, layout) {
		t.Fatalf("reopened layout bytes = %v, want %v", got, layout)
	}
}

func TestSetLayout_preserves_invalidUTF8InJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "identity-v1.json")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	layout := []byte("{\"pane\":\"pane-\xff\"}")

	if err := store.SetLayout("local", layout); err != nil {
		t.Fatalf("set opaque layout: %v", err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := reopened.Layout("local"); !bytes.Equal(got, layout) {
		t.Fatalf("reopened layout bytes = %v, want %v", got, layout)
	}
}

func TestBootstrapLocalAdmin_rejectsInvalidUTF8ProjectID(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "identity-v1.json"))
	if err != nil {
		t.Fatal(err)
	}

	if err := store.BootstrapLocalAdmin([]string{"ws-\xff"}, []byte(`{}`)); err == nil {
		t.Fatal("bootstrap accepted invalid UTF-8 project ID")
	}
}
