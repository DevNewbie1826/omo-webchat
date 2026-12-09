package accounts

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"log/slog"
	"os"
	"path"
	"slices"
	"strings"
	"sync"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/DevNewbie1826/omo-webchat/internal/privhelper"
	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

func TestComposeSSHConfigOwnsOnlyTheTrailingManagedBlock(t *testing.T) {
	user := "Host work\n    User git\n    IdentityFile ~/.ssh/work\n"
	managed := sshConfigBegin + "\nHost *\n    StrictHostKeyChecking accept-new\n    IdentityFile ~/.ssh/id_ed25519\n" + sshConfigEnd + "\n"
	cases := []struct {
		name    string
		current string
		keys    []string
		want    string
	}{
		{"empty config gains the block", "", []string{"id_ed25519"}, managed},
		{"user entries stay above the block", user, []string{"id_ed25519"}, user + "\n" + managed},
		{"an existing block is replaced, not duplicated", user + "\n" + sshConfigBegin + "\nHost *\n    IdentityFile ~/.ssh/old\n" + sshConfigEnd + "\n",
			[]string{"id_ed25519"}, user + "\n" + managed},
		{"no keys drops the block and keeps the user's text", user + "\n" + managed, nil, user},
		{"no keys and no user text leaves an empty file", managed, nil, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := string(composeSSHConfig([]byte(tc.current), tc.keys)); got != tc.want {
				t.Fatalf("composed config =\n%q\nwant\n%q", got, tc.want)
			}
		})
	}
}

func TestSSHKeysGenerateListAndDeleteThroughTheUserHome(t *testing.T) {
	manager, home, account := newSSHKeyFixture(t)
	ctx := context.Background()

	// Given a provisioned user with no ~/.ssh, listing changes nothing on disk.
	sshDir := path.Join(account.home, ".ssh")
	if listed, err := manager.ListSSHKeys(ctx, account.userID); err != nil || len(listed) != 0 {
		t.Fatalf("initial keys = %+v, %v", listed, err)
	}
	if _, created := home.dirMode(sshDir); created {
		t.Fatal("listing keys created ~/.ssh")
	}

	// When they generate the default key.
	key, err := manager.GenerateSSHKey(ctx, account.userID, SSHKeyGenerate{})
	if err != nil {
		t.Fatal(err)
	}

	// Then the key pair and config land in ~/.ssh with OpenSSH's modes, and the
	// private key on disk matches the public key the user is shown.
	if mode, ok := home.dirMode(sshDir); !ok || mode != 0o700 {
		t.Fatalf("~/.ssh mode = %o, %v", mode, ok)
	}
	private := home.file(t, path.Join(sshDir, "id_ed25519"), 0o600)
	public := home.file(t, path.Join(sshDir, "id_ed25519.pub"), 0o644)
	config := home.file(t, path.Join(sshDir, "config"), 0o600)
	signer, err := ssh.ParsePrivateKey(private)
	if err != nil {
		t.Fatalf("stored private key does not parse unencrypted: %v", err)
	}
	if key.Name != "id_ed25519" || key.Type != ssh.KeyAlgoED25519 ||
		key.Fingerprint != ssh.FingerprintSHA256(signer.PublicKey()) || strings.TrimSpace(string(public)) != key.PublicKey {
		t.Fatalf("generated key = %+v, public file %q", key, public)
	}
	if !strings.Contains(string(config), "IdentityFile ~/.ssh/id_ed25519") || !strings.Contains(string(config), "StrictHostKeyChecking accept-new") {
		t.Fatalf("ssh config = %q", config)
	}
	if listed, err := manager.ListSSHKeys(ctx, account.userID); err != nil || !slices.Equal(listed, []SSHKey{key}) {
		t.Fatalf("listed keys = %+v, %v", listed, err)
	}
	if _, err := manager.GenerateSSHKey(ctx, account.userID, SSHKeyGenerate{}); !errors.Is(err, ErrSSHKeyExists) {
		t.Fatalf("second default key error = %v, want ErrSSHKeyExists", err)
	}

	// When the key is deleted, its files and its config entry go with it.
	if err := manager.DeleteSSHKey(ctx, account.userID, "id_ed25519"); err != nil {
		t.Fatal(err)
	}
	if home.exists(path.Join(sshDir, "id_ed25519")) || home.exists(path.Join(sshDir, "id_ed25519.pub")) {
		t.Fatal("deleted key files remain")
	}
	if config := home.file(t, path.Join(sshDir, "config"), 0o600); strings.Contains(string(config), "IdentityFile") {
		t.Fatalf("config still names the deleted key: %q", config)
	}
	if err := manager.DeleteSSHKey(ctx, account.userID, "id_ed25519"); !errors.Is(err, ErrSSHKeyMissing) {
		t.Fatalf("deleting a missing key = %v, want ErrSSHKeyMissing", err)
	}
}

func TestSSHKeyImportHandlesPassphrasesAndRejectsWeakKeys(t *testing.T) {
	manager, home, account := newSSHKeyFixture(t)
	ctx := context.Background()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	encrypted, err := ssh.MarshalPrivateKeyWithPassphrase(private, "laptop", []byte("correct horse"))
	if err != nil {
		t.Fatal(err)
	}
	weak, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	weakBlock, err := ssh.MarshalPrivateKey(weak, "")
	if err != nil {
		t.Fatal(err)
	}
	encryptedPEM := string(pem.EncodeToMemory(encrypted))

	for _, tc := range []struct {
		name    string
		request SSHKeyImport
		want    error
	}{
		{"missing passphrase", SSHKeyImport{Name: "laptop", PrivateKey: encryptedPEM}, ErrSSHKeyPassphraseRequired},
		{"wrong passphrase", SSHKeyImport{Name: "laptop", PrivateKey: encryptedPEM, Passphrase: "nope"}, ErrSSHKeyPassphraseWrong},
		{"RSA under 2048 bits", SSHKeyImport{Name: "weak", PrivateKey: string(pem.EncodeToMemory(weakBlock))}, ErrSSHKeyInvalid},
		{"not a key", SSHKeyImport{Name: "junk", PrivateKey: "hello"}, ErrSSHKeyInvalid},
		{"reserved file name", SSHKeyImport{Name: "authorized_keys", PrivateKey: encryptedPEM, Passphrase: "correct horse"}, ErrSSHKeyInvalid},
		{"path in the name", SSHKeyImport{Name: "../escape", PrivateKey: encryptedPEM, Passphrase: "correct horse"}, ErrSSHKeyInvalid},
	} {
		if _, err := manager.ImportSSHKey(ctx, account.userID, tc.request); !errors.Is(err, tc.want) {
			t.Fatalf("%s: import error = %v, want %v", tc.name, err, tc.want)
		}
	}

	// The right passphrase stores the key unencrypted so engines can sign without a prompt.
	key, err := manager.ImportSSHKey(ctx, account.userID, SSHKeyImport{Name: "laptop", PrivateKey: encryptedPEM, Passphrase: "correct horse"})
	if err != nil {
		t.Fatal(err)
	}
	stored, err := ssh.ParsePrivateKey(home.file(t, path.Join(account.home, ".ssh", "laptop"), 0o600))
	if err != nil {
		t.Fatalf("imported key is not stored unencrypted: %v", err)
	}
	if key.Fingerprint != ssh.FingerprintSHA256(stored.PublicKey()) {
		t.Fatalf("imported key fingerprint = %s, stored %s", key.Fingerprint, ssh.FingerprintSHA256(stored.PublicKey()))
	}
}

type sshKeyAccount struct {
	userID string
	home   string
}

func newSSHKeyFixture(t *testing.T) (*Manager, *memoryHome, sshKeyAccount) {
	t.Helper()
	store := openIdentityStore(t)
	putUser(t, store, "u-ssh")
	fake := privhelper.NewFake()
	if err := fake.SetResult(privproto.OpProbeACL, privproto.ProbeACLResult{Supported: true}); err != nil {
		t.Fatal(err)
	}
	home := &memoryHome{Client: fake, files: map[string]memoryFile{}, dirs: map[string]uint32{}}
	cfg := accountConfig(20_000, 20_010)
	cfg.StateDir = t.TempDir()
	manager, err := New(store, home, cfg, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	account, err := manager.Provision(context.Background(), "u-ssh")
	if err != nil {
		t.Fatal(err)
	}
	home.dirs[account.Home] = 0o700
	return manager, home, sshKeyAccount{userID: "u-ssh", home: account.Home}
}

type memoryFile struct {
	content []byte
	mode    uint32
}

// memoryHome answers the supervisor's file operations from memory so a test
// can follow what the manager wrote; every other operation goes to the fake.
type memoryHome struct {
	privhelper.Client
	mu    sync.Mutex
	files map[string]memoryFile
	dirs  map[string]uint32
}

func (h *memoryHome) ListDirAs(_ context.Context, args privproto.ListDirAsArgs) (privproto.ListDirResult, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.dirs[args.Path]; !ok {
		return privproto.ListDirResult{}, os.ErrNotExist
	}
	entries := []privproto.DirEntry{}
	for name := range h.dirs {
		if path.Dir(name) == args.Path && name != args.Path {
			entries = append(entries, privproto.DirEntry{Name: path.Base(name), Type: "dir"})
		}
	}
	for name, file := range h.files {
		if path.Dir(name) == args.Path {
			entries = append(entries, privproto.DirEntry{Name: path.Base(name), Type: "file", Size: int64(len(file.content))})
		}
	}
	return privproto.ListDirResult{Entries: entries}, nil
}

func (h *memoryHome) MkdirAs(_ context.Context, args privproto.MkdirAsArgs) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.dirs[args.Path] = args.Mode
	return nil
}

func (h *memoryHome) WriteFileAs(_ context.Context, args privproto.WriteFileAsArgs) error {
	content, err := base64.StdEncoding.DecodeString(args.ContentBase64)
	if err != nil {
		return err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.files[args.Path] = memoryFile{content: content, mode: args.Mode}
	return nil
}

func (h *memoryHome) ReadFileAs(_ context.Context, args privproto.ReadFileAsArgs) (privproto.ReadFileResult, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	file, ok := h.files[args.Path]
	if !ok {
		return privproto.ReadFileResult{}, os.ErrNotExist
	}
	return privproto.ReadFileResult{ContentBase64: base64.StdEncoding.EncodeToString(file.content)}, nil
}

func (h *memoryHome) RemoveAs(_ context.Context, args privproto.RemoveAsArgs) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.files[args.Path]; !ok {
		return os.ErrNotExist
	}
	delete(h.files, args.Path)
	return nil
}

func (h *memoryHome) file(t *testing.T, name string, mode uint32) []byte {
	t.Helper()
	h.mu.Lock()
	defer h.mu.Unlock()
	file, ok := h.files[name]
	if !ok || file.mode != mode {
		t.Fatalf("%s = present %v mode %o, want mode %o", name, ok, file.mode, mode)
	}
	return file.content
}

func (h *memoryHome) exists(name string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	_, ok := h.files[name]
	return ok
}

func (h *memoryHome) dirMode(name string) (uint32, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	mode, ok := h.dirs[name]
	return mode, ok
}
