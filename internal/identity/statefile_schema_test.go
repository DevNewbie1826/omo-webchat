package identity

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestLayoutWithDuplicateKeysRoundTrips(t *testing.T) {
	path := filepath.Join(t.TempDir(), "identity-v1.json")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.PutUser(User{ID: "u-a"}); err != nil {
		t.Fatal(err)
	}

	layout := json.RawMessage(`{"panes":[],"panes":["x"]}`)
	if err := store.SetLayout("u-a", layout); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("reopen state with opaque duplicate-key layout: %v", err)
	}
	var gotCompact, wantCompact bytes.Buffer
	if err := json.Compact(&gotCompact, reopened.Layout("u-a")); err != nil {
		t.Fatal(err)
	}
	if err := json.Compact(&wantCompact, layout); err != nil {
		t.Fatal(err)
	}
	if gotCompact.String() != wantCompact.String() {
		t.Fatalf("layout round trip = %s, want JSON %s", gotCompact.String(), wantCompact.String())
	}
}

func TestJSONObjectFieldsMatchStructTags(t *testing.T) {
	for _, schema := range []struct {
		shape string
		value any
	}{
		{shape: "root", value: diskState{}},
		{shape: "user", value: User{}},
		{shape: "identity", value: Identity{}},
		{shape: "team", value: Team{}},
		{shape: "grant", value: Grant{}},
		{shape: "project", value: ProjectSettings{}},
		{shape: "invite", value: Invite{}},
		{shape: "account", value: Account{}},
		{shape: "accountGroup", value: AccountGroup{}},
	} {
		t.Run(schema.shape, func(t *testing.T) {
			expected := jsonObjectFields(schema.shape)
			actual := make(map[string]struct{})
			typeOf := reflect.TypeOf(schema.value)
			for index := range typeOf.NumField() {
				field := typeOf.Field(index)
				name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
				if name == "-" {
					continue
				}
				if name == "" {
					name = field.Name
				}
				actual[name] = struct{}{}
			}

			if len(actual) != len(expected) {
				t.Errorf("schema %q has %d struct JSON fields, validator has %d", schema.shape, len(actual), len(expected))
			}
			for name := range actual {
				if _, ok := expected[name]; !ok {
					t.Errorf("schema %q struct has unvalidated JSON field %q", schema.shape, name)
				}
			}
			for name := range expected {
				if _, ok := actual[name]; !ok {
					t.Errorf("schema %q validator allows absent struct JSON field %q", schema.shape, name)
				}
			}
			if schema.shape != "root" {
				return
			}
			written := writtenRootFields(t)
			for name := range actual {
				if name == "accountGroups" || name == "nextAccountID" {
					continue
				}
				if _, ok := written[name]; !ok {
					t.Errorf("state writer drops root JSON field %q", name)
				}
			}
			for name := range written {
				if _, ok := actual[name]; !ok {
					t.Errorf("state writer emits root field %q that diskState does not declare", name)
				}
			}
		})
	}
}

func writtenRootFields(t *testing.T) map[string]json.RawMessage {
	t.Helper()
	path := filepath.Join(t.TempDir(), "identity-v1.json")
	if err := writeState(path, emptyState()); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var root map[string]json.RawMessage
	if err := json.Unmarshal(raw, &root); err != nil {
		t.Fatalf("state writer output is not a JSON object: %v", err)
	}
	return root
}
