package accounts

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/crypto/ssh"

	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

// SSH keys are ordinary OpenSSH files in the user's ~/.ssh, written through
// the supervisor as that user, so the engine's git and ssh use them with no
// further setup. A managed block at the end of ~/.ssh/config names every key
// and accepts unknown host keys on first use; the user's own entries above it
// take precedence.

var (
	ErrSSHKeyInvalid            = errors.New("accounts: invalid ssh key")
	ErrSSHKeyPassphraseRequired = errors.New("accounts: ssh key is passphrase-protected")
	ErrSSHKeyPassphraseWrong    = errors.New("accounts: ssh key passphrase is incorrect")
	ErrSSHKeyExists             = errors.New("accounts: ssh key already exists")
	ErrSSHKeyMissing            = errors.New("accounts: ssh key not found")
)

// DefaultSSHKeyName is the file OpenSSH tries without configuration.
const DefaultSSHKeyName = "id_ed25519"

const (
	sshConfigBegin      = "# BEGIN omo-webchat managed keys (rewritten by omo-webchat; edit above this block)"
	sshConfigEnd        = "# END omo-webchat managed keys"
	defaultSSHComment   = "omo-webchat"
	minRSAKeyBits       = 2048
	maxSSHPublicKeySize = 16 << 10
)

var (
	sshKeyNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	sshCommentPattern = regexp.MustCompile(`^[A-Za-z0-9 ._@+-]{0,128}$`)
	// Files OpenSSH owns in ~/.ssh; a key may never take one of these names.
	reservedSSHNames = []string{"config", "known_hosts", "known_hosts.old", "authorized_keys", "authorized_keys2", "environment", "rc"}
)

// SSHKey is one key pair in the user's ~/.ssh. PublicKey is the
// authorized_keys line to paste into a forge; the private key never leaves
// the account.
type SSHKey struct {
	Name        string `json:"name"`
	Type        string `json:"type"`
	Fingerprint string `json:"fingerprint"`
	PublicKey   string `json:"publicKey"`
}

type SSHKeyGenerate struct {
	Name    string
	Comment string
}

// SSHKeyImport carries a pasted private key and its optional passphrase. The
// key is stored unencrypted: engines sign without a terminal to ask for it.
type SSHKeyImport struct {
	Name       string
	PrivateKey string
	Passphrase string
	Comment    string
}

// ListSSHKeys returns the user's key pairs (a private key with its .pub).
func (m *Manager) ListSSHKeys(ctx context.Context, userID string) ([]SSHKey, error) {
	m.sshMu.Lock()
	defer m.sshMu.Unlock()
	dir, err := m.sshDirectory(ctx, userID, false)
	if err != nil {
		return nil, err
	}
	return m.readSSHKeys(ctx, dir)
}

func (m *Manager) GenerateSSHKey(ctx context.Context, userID string, request SSHKeyGenerate) (SSHKey, error) {
	name, comment, err := sshKeyLabels(request.Name, request.Comment)
	if err != nil {
		return SSHKey{}, err
	}
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return SSHKey{}, fmt.Errorf("generate ssh key: %w", err)
	}
	return m.storeSSHKey(ctx, userID, sshKeyMaterial{name: name, comment: comment, private: private})
}

// ImportSSHKey stores a pasted ed25519, ECDSA or RSA (2048 bits or more) key.
func (m *Manager) ImportSSHKey(ctx context.Context, userID string, request SSHKeyImport) (SSHKey, error) {
	name, comment, err := sshKeyLabels(request.Name, request.Comment)
	if err != nil {
		return SSHKey{}, err
	}
	private, err := parseImportedSSHKey([]byte(request.PrivateKey), request.Passphrase)
	if err != nil {
		return SSHKey{}, err
	}
	return m.storeSSHKey(ctx, userID, sshKeyMaterial{name: name, comment: comment, private: private})
}

func (m *Manager) DeleteSSHKey(ctx context.Context, userID, name string) error {
	if !validSSHKeyName(name) {
		return ErrSSHKeyInvalid
	}
	m.sshMu.Lock()
	defer m.sshMu.Unlock()
	dir, err := m.sshDirectory(ctx, userID, false)
	if err != nil {
		return err
	}
	keys, err := m.readSSHKeys(ctx, dir)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(keys, func(key SSHKey) bool { return key.Name == name }) {
		return ErrSSHKeyMissing
	}
	for _, file := range []string{name, name + ".pub"} {
		if err := m.supervisor.RemoveAs(ctx, privproto.RemoveAsArgs{
			Username: dir.account.Username, Path: filepath.Join(dir.path, file),
		}); err != nil {
			return fmt.Errorf("remove ssh key file: %w", err)
		}
	}
	remaining := slices.DeleteFunc(keys, func(key SSHKey) bool { return key.Name == name })
	return m.writeSSHConfig(ctx, dir, remaining)
}

type sshDirectory struct {
	account identity.Account
	path    string
	entries []privproto.DirEntry
}

type sshKeyMaterial struct {
	name    string
	comment string
	private any
}

func (m *Manager) storeSSHKey(ctx context.Context, userID string, material sshKeyMaterial) (SSHKey, error) {
	signer, err := ssh.NewSignerFromKey(material.private)
	if err != nil {
		return SSHKey{}, ErrSSHKeyInvalid
	}
	block, err := ssh.MarshalPrivateKey(material.private, material.comment)
	if err != nil {
		return SSHKey{}, ErrSSHKeyInvalid
	}
	key := newSSHKey(material.name, signer.PublicKey(), material.comment)

	m.sshMu.Lock()
	defer m.sshMu.Unlock()
	dir, err := m.sshDirectory(ctx, userID, true)
	if err != nil {
		return SSHKey{}, err
	}
	if sshEntryExists(dir.entries, material.name) || sshEntryExists(dir.entries, material.name+".pub") {
		return SSHKey{}, ErrSSHKeyExists
	}
	keys, err := m.readSSHKeys(ctx, dir)
	if err != nil {
		return SSHKey{}, err
	}
	files := []struct {
		name    string
		content []byte
		mode    uint32
	}{
		{material.name, pem.EncodeToMemory(block), 0o600},
		{material.name + ".pub", []byte(key.PublicKey + "\n"), 0o644},
	}
	for _, file := range files {
		if err := m.supervisor.WriteFileAs(ctx, privproto.WriteFileAsArgs{
			Username: dir.account.Username, Path: filepath.Join(dir.path, file.name),
			ContentBase64: base64.StdEncoding.EncodeToString(file.content), Mode: file.mode,
		}); err != nil {
			return SSHKey{}, fmt.Errorf("write ssh key file: %w", err)
		}
	}
	if err := m.writeSSHConfig(ctx, dir, append(keys, key)); err != nil {
		return SSHKey{}, err
	}
	return key, nil
}

func (m *Manager) sshDirectory(ctx context.Context, userID string, create bool) (sshDirectory, error) {
	account, ok := m.identities.Account(userID)
	if !ok || !account.Provisioned || account.Deleted {
		return sshDirectory{}, fmt.Errorf("%w: user %q has no provisioned account", ErrProvisioning, userID)
	}
	path := filepath.Join(account.Home, ".ssh")
	home, err := m.supervisor.ListDirAs(ctx, privproto.ListDirAsArgs{Username: account.Username, Path: account.Home})
	if err != nil {
		return sshDirectory{}, fmt.Errorf("list home: %w", err)
	}
	if !hasDirectory(home.Entries, ".ssh") {
		if !create {
			return sshDirectory{account: account, path: path}, nil
		}
		if err := m.supervisor.MkdirAs(ctx, privproto.MkdirAsArgs{Username: account.Username, Path: path, Mode: 0o700}); err != nil {
			return sshDirectory{}, fmt.Errorf("create ssh directory: %w", err)
		}
		return sshDirectory{account: account, path: path}, nil
	}
	listing, err := m.supervisor.ListDirAs(ctx, privproto.ListDirAsArgs{Username: account.Username, Path: path})
	if err != nil {
		return sshDirectory{}, fmt.Errorf("list ssh directory: %w", err)
	}
	return sshDirectory{account: account, path: path, entries: listing.Entries}, nil
}

func (m *Manager) readSSHKeys(ctx context.Context, dir sshDirectory) ([]SSHKey, error) {
	keys := make([]SSHKey, 0)
	for _, entry := range dir.entries {
		name, isPublic := strings.CutSuffix(entry.Name, ".pub")
		if entry.Type != "file" || !isPublic || !validSSHKeyName(name) || !sshEntryExists(dir.entries, name) {
			continue
		}
		result, err := m.supervisor.ReadFileAs(ctx, privproto.ReadFileAsArgs{
			Username: dir.account.Username, Path: filepath.Join(dir.path, entry.Name), MaxBytes: maxSSHPublicKeySize,
		})
		if err != nil {
			return nil, fmt.Errorf("read ssh public key: %w", err)
		}
		content, err := base64.StdEncoding.DecodeString(result.ContentBase64)
		if err != nil {
			return nil, fmt.Errorf("decode ssh public key: %w", err)
		}
		public, comment, _, _, err := ssh.ParseAuthorizedKey(content)
		if err != nil {
			continue // not a key this dialog manages; leave it alone
		}
		keys = append(keys, newSSHKey(name, public, comment))
	}
	slices.SortFunc(keys, func(a, b SSHKey) int { return strings.Compare(a.Name, b.Name) })
	return keys, nil
}

func (m *Manager) writeSSHConfig(ctx context.Context, dir sshDirectory, keys []SSHKey) error {
	path := filepath.Join(dir.path, "config")
	current, err := m.readAgentFile(ctx, agentFileRead{username: dir.account.Username, path: path, entries: dir.entries})
	if err != nil {
		return err
	}
	if !sshEntryExists(dir.entries, "config") {
		current = nil
	}
	names := make([]string, 0, len(keys))
	for _, key := range keys {
		names = append(names, key.Name)
	}
	composed := composeSSHConfig(current, names)
	if bytes.Equal(composed, current) {
		return nil
	}
	if err := m.supervisor.WriteFileAs(ctx, privproto.WriteFileAsArgs{
		Username: dir.account.Username, Path: path,
		ContentBase64: base64.StdEncoding.EncodeToString(composed), Mode: 0o600,
	}); err != nil {
		return fmt.Errorf("write ssh config: %w", err)
	}
	return nil
}

// composeSSHConfig replaces the managed block at the end of ~/.ssh/config,
// keeping everything the user wrote. With no keys the block is dropped.
func composeSSHConfig(current []byte, keyNames []string) []byte {
	var kept []string
	inBlock := false
	for line := range strings.Lines(string(current)) {
		trimmed := strings.TrimRight(line, "\r\n")
		switch {
		case trimmed == sshConfigBegin:
			inBlock = true
		case trimmed == sshConfigEnd:
			inBlock = false
		case !inBlock:
			kept = append(kept, trimmed)
		}
	}
	for len(kept) > 0 && strings.TrimSpace(kept[len(kept)-1]) == "" {
		kept = kept[:len(kept)-1]
	}
	if len(keyNames) > 0 {
		if len(kept) > 0 {
			kept = append(kept, "")
		}
		kept = append(kept, sshConfigBegin, "Host *", "    StrictHostKeyChecking accept-new")
		for _, name := range keyNames {
			kept = append(kept, "    IdentityFile ~/.ssh/"+name)
		}
		kept = append(kept, sshConfigEnd)
	}
	if len(kept) == 0 {
		return []byte{}
	}
	return []byte(strings.Join(kept, "\n") + "\n")
}

func parseImportedSSHKey(pemBytes []byte, passphrase string) (any, error) {
	var private any
	var err error
	if passphrase == "" {
		private, err = ssh.ParseRawPrivateKey(pemBytes)
	} else {
		private, err = ssh.ParseRawPrivateKeyWithPassphrase(pemBytes, []byte(passphrase))
	}
	var missing *ssh.PassphraseMissingError
	switch {
	case errors.As(err, &missing):
		return nil, ErrSSHKeyPassphraseRequired
	case errors.Is(err, x509.IncorrectPasswordError):
		return nil, ErrSSHKeyPassphraseWrong
	case err != nil:
		return nil, ErrSSHKeyInvalid
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		return nil, ErrSSHKeyInvalid
	}
	switch signer.PublicKey().Type() {
	case ssh.KeyAlgoED25519, ssh.KeyAlgoECDSA256, ssh.KeyAlgoECDSA384, ssh.KeyAlgoECDSA521:
	case ssh.KeyAlgoRSA:
		if key, ok := private.(*rsa.PrivateKey); !ok || key.N.BitLen() < minRSAKeyBits {
			return nil, ErrSSHKeyInvalid
		}
	default:
		return nil, ErrSSHKeyInvalid
	}
	return private, nil
}

func newSSHKey(name string, public ssh.PublicKey, comment string) SSHKey {
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(public)))
	if comment != "" {
		line += " " + comment
	}
	return SSHKey{Name: name, Type: public.Type(), Fingerprint: ssh.FingerprintSHA256(public), PublicKey: line}
}

func sshKeyLabels(name, comment string) (string, string, error) {
	if name == "" {
		name = DefaultSSHKeyName
	}
	if comment == "" {
		comment = defaultSSHComment
	}
	if !validSSHKeyName(name) || !sshCommentPattern.MatchString(comment) {
		return "", "", ErrSSHKeyInvalid
	}
	return name, comment, nil
}

func validSSHKeyName(name string) bool {
	return sshKeyNamePattern.MatchString(name) && !strings.HasSuffix(name, ".pub") &&
		!slices.Contains(reservedSSHNames, name)
}

func sshEntryExists(entries []privproto.DirEntry, name string) bool {
	return slices.ContainsFunc(entries, func(entry privproto.DirEntry) bool { return entry.Name == name })
}
