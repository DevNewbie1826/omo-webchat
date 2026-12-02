package identity

import (
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestOpenRejectsCorruptOrUnknownVersionWithoutChangingFile(t *testing.T) {
	for _, content := range []string{
		`{`,
		`{"version":2}`,
		`{"version":1}`,
		`{"users":{},"identities":{},"teams":{},"grants":{},"invites":{},"projects":{},"layouts":{},"accounts":{}}`,
		`{"version":1,"users":{"u-a":{"id":"u-a","displayName":"A"}},"identities":{},"teams":{},"grants":{},"invites":{},"projects":{},"layouts":{},"accounts":{},"USERS":null}`,
		`{"version":1,"users":{},"Users":{},"identities":{},"teams":{},"grants":{},"invites":{},"projects":{},"layouts":{},"accounts":{}}`,
		`{"version":1,"users":{},"users":{},"identities":{},"teams":{},"grants":{},"invites":{},"projects":{},"layouts":{},"accounts":{}}`,
		`{"version":1,"users":{},"\u0075sers":{},"identities":{},"teams":{},"grants":{},"invites":{},"projects":{},"layouts":{},"accounts":{}}`,
		`{"version":1,"users":{"u-a":{"id":"u-a","ID":"u-a"}},"identities":{},"teams":{},"grants":{},"invites":{},"projects":{},"layouts":{},"accounts":{}}`,
		`{"version":1,"users":{"u-a":{"id":"u-a","K":true}},"identities":{},"teams":{},"grants":{},"invites":{},"projects":{},"layouts":{},"accounts":{}}`,
		`{"version":1,"users":{"u-a":{"id":"u-a","diſabled":true}},"identities":{},"teams":{},"grants":{},"invites":{},"projects":{},"layouts":{},"accounts":{}}`,
	} {
		t.Run(content, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "identity-v1.json")
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			before := sha256.Sum256([]byte(content))
			t.Logf("SHA-256 before Open: %x", before)
			_, err := Open(path)
			if !errors.Is(err, ErrCorrupt) {
				t.Fatalf("Open error = %v, want ErrCorrupt", err)
			}
			got, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != content {
				t.Fatalf("Open changed corrupt file to %q", got)
			}
			if after := sha256.Sum256(got); after != before {
				t.Fatalf("corrupt file SHA-256 changed: %x -> %x", before, after)
			} else {
				t.Logf("SHA-256 after Open:  %x", after)
			}
		})
	}
}
