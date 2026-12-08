package accounts

import (
	"context"
	"encoding/base64"
	"path/filepath"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/privhelper"
	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

func TestSettingsComposerLeavesUnchangedModelsUntouched(t *testing.T) {
	identities := openIdentityStore(t)
	putUser(t, identities, "model-owner")
	supervisor := privhelper.NewFake()
	manager := newManager(t, identities, supervisor)
	account, err := manager.Provision(context.Background(), "model-owner")
	if err != nil {
		t.Fatal(err)
	}

	models := []byte("{ \"providers\" : { \"custom\" : [1,  2] } }\n")
	if err := supervisor.SetResult(privproto.OpListDirAs, privproto.ListDirResult{Entries: []privproto.DirEntry{
		{Name: "settings.json", Type: "file"},
		{Name: "models.json", Type: "file"},
		{Name: "skills", Type: "dir"},
		{Name: "extensions", Type: "dir"},
	}}); err != nil {
		t.Fatal(err)
	}
	if err := supervisor.SetResult(privproto.OpReadFileAs, privproto.ReadFileResult{
		ContentBase64: base64.StdEncoding.EncodeToString(models),
	}); err != nil {
		t.Fatal(err)
	}
	before := len(supervisor.Calls())
	if err := manager.ComposeSettings(context.Background(), account.UserID); err != nil {
		t.Fatal(err)
	}
	// A rewrite would reload the running engine; unchanged bytes stay on disk as-is.
	for _, call := range supervisor.Calls()[before:] {
		if call.Op != privproto.OpWriteFileAs {
			continue
		}
		var write privproto.WriteFileAsArgs
		decodeCall(t, call, &write)
		if write.Path == filepath.Join(account.Home, ".omo", "agent", "models.json") {
			t.Fatalf("composition rewrote unchanged models.json with %q", write.ContentBase64)
		}
	}
}
