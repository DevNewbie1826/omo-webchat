package privproto

import (
	"errors"
	"fmt"
	"slices"
)

// PingArgs is the empty argument object of OpPing and OpSubscribe.
type PingArgs struct{}

func (PingArgs) Validate() error { return nil }

// EnsureGroupArgs creates a managed group or confirms it exists with GID.
type EnsureGroupArgs struct {
	Name string `json:"name"`
	GID  int    `json:"gid"`
}

func (a EnsureGroupArgs) Validate() error {
	return errors.Join(validateGroupName(a.Name), validateID("gid", a.GID))
}

type DeleteGroupArgs struct {
	Name string `json:"name"`
}

func (a DeleteGroupArgs) Validate() error { return validateGroupName(a.Name) }

// EnsureUserArgs creates a managed account or confirms it exists.
type EnsureUserArgs struct {
	Username string `json:"username"`
	UID      int    `json:"uid"`
	GID      int    `json:"gid"`
	Home     string `json:"home"`
}

func (a EnsureUserArgs) Validate() error {
	return errors.Join(validateUsername(a.Username), validateID("uid", a.UID), validateID("gid", a.GID), validatePath("home", a.Home))
}

// UserArgs names one managed account (lock-user, unlock-user,
// kill-user-processes).
type UserArgs struct {
	Username string `json:"username"`
}

func (a UserArgs) Validate() error { return validateUsername(a.Username) }

// DeleteUserArgs removes a managed account and optionally its home.
type DeleteUserArgs struct {
	Username   string `json:"username"`
	RemoveHome bool   `json:"removeHome"`
}

func (a DeleteUserArgs) Validate() error { return validateUsername(a.Username) }

// ProviderID names a supported Omo provider whose key is supplied by
// user-level credentials.
type ProviderID string

const (
	ProviderAnthropic  ProviderID = "anthropic"
	ProviderOpenAI     ProviderID = "openai"
	ProviderGoogle     ProviderID = "google"
	ProviderOpenRouter ProviderID = "openrouter"
)

// KeyEnvironmentName returns the canonical Omo API-key variable for provider.
// Unsupported providers do not have a name and cannot choose one.
func (provider ProviderID) KeyEnvironmentName() (string, bool) {
	switch provider {
	case ProviderAnthropic:
		return "ANTHROPIC_API_KEY", true
	case ProviderOpenAI:
		return "OPENAI_API_KEY", true
	case ProviderGoogle:
		return "GEMINI_API_KEY", true
	case ProviderOpenRouter:
		return "OPENROUTER_API_KEY", true
	default:
		return "", false
	}
}

// ProviderKeyPlaceholder is a per-user, non-secret value Omo can use to route
// provider authentication to the webchat credential broker.
type ProviderKeyPlaceholder struct {
	Provider ProviderID `json:"provider"`
	Value    string     `json:"value"`
}

// SetGroupMembersArgs replaces a managed group's supplementary members.
type SetGroupMembersArgs struct {
	Group     string   `json:"group"`
	Usernames []string `json:"usernames"`
}

func (a SetGroupMembersArgs) Validate() error {
	errs := []error{validateGroupName(a.Group)}
	for i, name := range a.Usernames {
		errs = append(errs, validateUsername(name))
		if slices.Contains(a.Usernames[:i], name) {
			errs = append(errs, fmt.Errorf("duplicate member %q", name))
		}
	}
	return errors.Join(errs...)
}

// ApplyACLArgs sets the POSIX ACL of Path (and, when Recursive, of every
// non-symlink entry beneath it). Default also sets the same entries as the
// default ACL of directories.
type ApplyACLArgs struct {
	Path      string     `json:"path"`
	Entries   []ACLEntry `json:"entries"`
	Default   bool       `json:"default"`
	Recursive bool       `json:"recursive"`
}

func (a ApplyACLArgs) Validate() error {
	return errors.Join(validatePath("path", a.Path), validateACLEntries(a.Entries))
}

// ProbeACLArgs names a directory whose filesystem is probed for ACL support.
type ProbeACLArgs struct {
	Path string `json:"path"`
}

func (a ProbeACLArgs) Validate() error { return validatePath("path", a.Path) }

// SpawnEngineArgs starts an omo engine as Username.
type SpawnEngineArgs struct {
	Username                string                   `json:"username"`
	AgentDir                string                   `json:"agentDir"`
	Env                     map[string]string        `json:"env"`
	ProviderKeyPlaceholders []ProviderKeyPlaceholder `json:"providerKeyPlaceholders,omitempty"`
}

func (a SpawnEngineArgs) Validate() error {
	errs := []error{validateUsername(a.Username), validatePath("agentDir", a.AgentDir)}
	for key, value := range a.Env {
		errs = append(errs, ValidateEngineEnvKey(key), validateEnvValue(key, value))
	}
	for i, placeholder := range a.ProviderKeyPlaceholders {
		errs = append(errs, placeholder.Validate())
		for _, earlier := range a.ProviderKeyPlaceholders[:i] {
			if earlier.Provider == placeholder.Provider {
				errs = append(errs, fmt.Errorf("duplicate provider key placeholder %q", placeholder.Provider))
				break
			}
		}
	}
	return errors.Join(errs...)
}

// EngineArgs names a running engine (connect-engine, restart-engine).
type EngineArgs struct {
	EngineID                string                   `json:"engineId"`
	ProviderKeyPlaceholders []ProviderKeyPlaceholder `json:"providerKeyPlaceholders,omitempty"`
}

func (a EngineArgs) Validate() error {
	errs := []error{validateEngineID(a.EngineID)}
	for i, placeholder := range a.ProviderKeyPlaceholders {
		errs = append(errs, placeholder.Validate())
		for _, earlier := range a.ProviderKeyPlaceholders[:i] {
			if earlier.Provider == placeholder.Provider {
				errs = append(errs, fmt.Errorf("duplicate provider key placeholder %q", placeholder.Provider))
				break
			}
		}
	}
	return errors.Join(errs...)
}

// StopEngineArgs stops an engine; Graceful sends TERM before the deadline KILL.
type StopEngineArgs struct {
	EngineID string `json:"engineId"`
	Graceful bool   `json:"graceful"`
}

func (a StopEngineArgs) Validate() error { return validateEngineID(a.EngineID) }

// CopyFileAsArgs copies a root-readable regular file into Username's home.
// Zero Mode means 0o640; execute bits require a ~/.local/bin/<name> Dst.
type CopyFileAsArgs struct {
	Username string `json:"username"`
	Src      string `json:"src"`
	Dst      string `json:"dst"`
	Mode     uint32 `json:"mode,omitempty"`
}

func (a CopyFileAsArgs) Validate() error {
	var execErr error
	if a.Mode&0o111 != 0 && !InUserBinDir(a.Dst) {
		execErr = errors.New("execute bits require a .local/bin destination")
	}
	return errors.Join(validateUsername(a.Username), validatePath("src", a.Src), validatePath("dst", a.Dst),
		validateMode(a.Mode), execErr)
}

// WriteFileAsArgs atomically replaces Path inside Username's home.
type WriteFileAsArgs struct {
	Username      string `json:"username"`
	Path          string `json:"path"`
	ContentBase64 string `json:"contentBase64"`
	Mode          uint32 `json:"mode"`
}

func (a WriteFileAsArgs) Validate() error {
	return errors.Join(validateUsername(a.Username), validatePath("path", a.Path), validateMode(a.Mode), validateBase64(a.ContentBase64))
}

// ReadFileAsArgs reads a regular file inside Username's home.
type ReadFileAsArgs struct {
	Username string `json:"username"`
	Path     string `json:"path"`
	MaxBytes int64  `json:"maxBytes"`
}

// DefaultReadMaxBytes applies when MaxBytes is zero.
const DefaultReadMaxBytes = 1 << 20

// MaxReadBytes caps MaxBytes so a result stays below MaxFrameBytes.
const MaxReadBytes = 16 << 20

func (a ReadFileAsArgs) Validate() error {
	var sizeErr error
	if a.MaxBytes < 0 || a.MaxBytes > MaxReadBytes {
		sizeErr = fmt.Errorf("maxBytes must be within [0, %d]", MaxReadBytes)
	}
	return errors.Join(validateUsername(a.Username), validatePath("path", a.Path), sizeErr)
}

// ListDirAsArgs lists one directory inside Username's home.
type ListDirAsArgs struct {
	Username string `json:"username"`
	Path     string `json:"path"`
}

func (a ListDirAsArgs) Validate() error {
	return errors.Join(validateUsername(a.Username), validatePath("path", a.Path))
}

// MkdirAsArgs creates one directory inside Username's home.
type MkdirAsArgs struct {
	Username string `json:"username"`
	Path     string `json:"path"`
	Mode     uint32 `json:"mode"`
}

func (a MkdirAsArgs) Validate() error {
	return errors.Join(validateUsername(a.Username), validatePath("path", a.Path), validateMode(a.Mode))
}

// RemoveAsArgs removes an entry inside Username's home without following
// symlinks.
type RemoveAsArgs struct {
	Username  string `json:"username"`
	Path      string `json:"path"`
	Recursive bool   `json:"recursive"`
}

func (a RemoveAsArgs) Validate() error {
	return errors.Join(validateUsername(a.Username), validatePath("path", a.Path))
}

// ExtractZipAsArgs extracts a validated zip into Dst inside Username's home.
// Exactly one of ZipBase64 and SrcPath (beneath <stateDir>/uploads) is set.
type ExtractZipAsArgs struct {
	Username  string `json:"username"`
	ZipBase64 string `json:"zipBase64,omitempty"`
	SrcPath   string `json:"srcPath,omitempty"`
	Dst       string `json:"dst"`
}

func (a ExtractZipAsArgs) Validate() error {
	errs := []error{validateUsername(a.Username), validatePath("dst", a.Dst)}
	switch {
	case (a.ZipBase64 == "") == (a.SrcPath == ""):
		errs = append(errs, errors.New("exactly one of zipBase64 and srcPath is required"))
	case a.SrcPath != "":
		errs = append(errs, validatePath("srcPath", a.SrcPath))
	default:
		errs = append(errs, validateBase64(a.ZipBase64))
	}
	return errors.Join(errs...)
}

// CloneAsArgs shallow-clones an https or ssh repository into Username's home;
// an ssh clone authenticates with that user's own keys.
type CloneAsArgs struct {
	Username string `json:"username"`
	URL      string `json:"url"`
	Dst      string `json:"dst"`
}

func (a CloneAsArgs) Validate() error {
	return errors.Join(validateUsername(a.Username), ValidateCloneURL(a.URL), validatePath("dst", a.Dst))
}

// CloneProjectAsArgs clones full history as Username into Dst, an existing
// empty folder beneath the supervisor's rootDir.
type CloneProjectAsArgs struct {
	Username string `json:"username"`
	URL      string `json:"url"`
	Dst      string `json:"dst"`
}

func (a CloneProjectAsArgs) Validate() error {
	return errors.Join(validateUsername(a.Username), ValidateCloneURL(a.URL), validatePath("dst", a.Dst))
}

// SpawnEngineResult answers spawn-engine and restart-engine.
type SpawnEngineResult struct {
	EngineID string `json:"engineId"`
	PID      int    `json:"pid"`
}

// ConnectEngineResult answers connect-engine; the connected engine socket
// travels with this response line as one SCM_RIGHTS descriptor.
type ConnectEngineResult struct {
	FDAttached bool `json:"fdAttached"`
}

// KillUserProcessesResult reports how many processes were signalled.
type KillUserProcessesResult struct {
	Killed int `json:"killed"`
}

// ReadFileResult answers read-file-as.
type ReadFileResult struct {
	ContentBase64 string `json:"contentBase64"`
}

// DirEntry is one list-dir-as entry; Type is dir, file, or symlink.
type DirEntry struct {
	Name string `json:"name"`
	Type string `json:"type"`
	Size int64  `json:"size"`
}

// ListDirResult answers list-dir-as.
type ListDirResult struct {
	Entries []DirEntry `json:"entries"`
}

// ProbeACLResult answers probe-acl.
type ProbeACLResult struct {
	Supported bool   `json:"supported"`
	Detail    string `json:"detail,omitempty"`
}
