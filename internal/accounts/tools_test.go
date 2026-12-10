package accounts

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

// CopyFileAs reads the staged source from disk, as the root supervisor does,
// and refuses an existing destination like the real worker.
func (h *memoryHome) CopyFileAs(_ context.Context, args privproto.CopyFileAsArgs) error {
	if err := args.Validate(); err != nil {
		return err
	}
	content, err := os.ReadFile(args.Src)
	if err != nil {
		return err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.files[args.Dst]; ok {
		return os.ErrExist
	}
	h.files[args.Dst] = memoryFile{content: content, mode: args.Mode}
	return nil
}

func TestToolsInstallListReplaceAndRemoveInLocalBin(t *testing.T) {
	manager, home, account := newSSHKeyFixture(t)
	ctx := context.Background()
	bin := path.Join(account.home, ".local", "bin")

	// Given a user with no ~/.local, listing is empty and creates nothing.
	if tools, err := manager.ListTools(ctx, account.userID); err != nil || len(tools) != 0 {
		t.Fatalf("initial tools = %+v, %v", tools, err)
	}
	if _, ok := home.dirMode(path.Join(account.home, ".local")); ok {
		t.Fatal("listing tools created ~/.local")
	}

	// When they install a tool.
	tool, err := manager.InstallTool(ctx, account.userID, "rg", strings.NewReader("v1"))
	if err != nil || tool != (Tool{Name: "rg", Size: 2}) {
		t.Fatalf("InstallTool() = %+v, %v", tool, err)
	}

	// Then ~/.local/bin exists and the binary is executable.
	if mode, ok := home.dirMode(bin); !ok || mode != 0o755 {
		t.Fatalf("~/.local/bin mode = %o, %v", mode, ok)
	}
	if got := home.file(t, path.Join(bin, "rg"), 0o755); string(got) != "v1" {
		t.Fatalf("installed content = %q", got)
	}

	// A reinstall replaces the binary; the listing reflects it.
	if _, err := manager.InstallTool(ctx, account.userID, "rg", strings.NewReader("v2!")); err != nil {
		t.Fatal(err)
	}
	if got := home.file(t, path.Join(bin, "rg"), 0o755); string(got) != "v2!" {
		t.Fatalf("replaced content = %q", got)
	}
	tools, err := manager.ListTools(ctx, account.userID)
	if err != nil || len(tools) != 1 || tools[0] != (Tool{Name: "rg", Size: 3}) {
		t.Fatalf("tools = %+v, %v", tools, err)
	}

	// Removal deletes the file; removing it again is ErrToolMissing.
	if err := manager.RemoveTool(ctx, account.userID, "rg"); err != nil {
		t.Fatal(err)
	}
	if home.exists(path.Join(bin, "rg")) {
		t.Fatal("tool still present after removal")
	}
	if err := manager.RemoveTool(ctx, account.userID, "rg"); !errors.Is(err, ErrToolMissing) {
		t.Fatalf("second removal = %v, want ErrToolMissing", err)
	}
	assertNoStagedTools(t, manager)
}

func TestToolsRejectBadNamesEmptyOversizeAndUnreadableContent(t *testing.T) {
	manager, home, account := newSSHKeyFixture(t)
	ctx := context.Background()
	for _, name := range []string{"", ".hidden", "../x", "a/b", "-rf", "sp ace", strings.Repeat("a", 129)} {
		if _, err := manager.InstallTool(ctx, account.userID, name, strings.NewReader("x")); !errors.Is(err, ErrToolInvalid) {
			t.Errorf("InstallTool(%q) = %v, want ErrToolInvalid", name, err)
		}
		if err := manager.RemoveTool(ctx, account.userID, name); !errors.Is(err, ErrToolInvalid) {
			t.Errorf("RemoveTool(%q) = %v, want ErrToolInvalid", name, err)
		}
	}
	if _, err := manager.InstallTool(ctx, account.userID, "empty", strings.NewReader("")); !errors.Is(err, ErrToolInvalid) {
		t.Errorf("empty tool = %v, want ErrToolInvalid", err)
	}
	oversize := io.LimitReader(zeroReader{}, MaxToolBytes+1)
	if _, err := manager.InstallTool(ctx, account.userID, "big", oversize); !errors.Is(err, ErrToolTooLarge) {
		t.Errorf("oversize tool = %v, want ErrToolTooLarge", err)
	}
	broken := io.MultiReader(bytes.NewReader([]byte("partial")), errReader{})
	if _, err := manager.InstallTool(ctx, account.userID, "broken", broken); !errors.Is(err, ErrToolSource) {
		t.Errorf("broken source = %v, want ErrToolSource", err)
	}
	if _, err := manager.InstallTool(ctx, "u-missing", "rg", strings.NewReader("x")); !errors.Is(err, ErrProvisioning) {
		t.Errorf("unprovisioned user = %v, want ErrProvisioning", err)
	}
	if home.exists(path.Join(account.home, ".local", "bin", "broken")) {
		t.Fatal("a failed install left a tool behind")
	}
	assertNoStagedTools(t, manager)
}

func TestToolsRefuseToReplaceADirectory(t *testing.T) {
	manager, home, account := newSSHKeyFixture(t)
	home.dirs[path.Join(account.home, ".local")] = 0o755
	home.dirs[path.Join(account.home, ".local", "bin")] = 0o755
	home.dirs[path.Join(account.home, ".local", "bin", "node_modules")] = 0o755
	if _, err := manager.InstallTool(context.Background(), account.userID, "node_modules", strings.NewReader("x")); !errors.Is(err, ErrToolExists) {
		t.Fatalf("install over a directory = %v, want ErrToolExists", err)
	}
	if tools, err := manager.ListTools(context.Background(), account.userID); err != nil || len(tools) != 0 {
		t.Fatalf("directories are not tools: %+v, %v", tools, err)
	}
}

func assertNoStagedTools(t *testing.T, manager *Manager) {
	t.Helper()
	staged, _ := filepath.Glob(filepath.Join(manager.stateDir, "uploads", "tool-*"))
	if len(staged) != 0 {
		t.Fatalf("staging files left behind: %v", staged)
	}
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errors.New("connection reset") }
