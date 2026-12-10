package privproto

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"strings"
)

var (
	usernamePattern       = regexp.MustCompile(`^omo-u-[a-z0-9]{10}$`)
	groupPattern          = regexp.MustCompile(`^omo-[upt]-[a-z0-9]{10}$`)
	engineIDPattern       = regexp.MustCompile(`^[a-f0-9]{32}$`)
	engineEnvPattern      = regexp.MustCompile(`^(OMO|SENPI)_[A-Z0-9_]+$`)
	aclPermsPattern       = regexp.MustCompile(`^[r-][w-][x-]$`)
	keyPlaceholderPattern = regexp.MustCompile(`^omo-webchat-placeholder-[a-f0-9]{32}$`)
	// A clone host must start and end with an alphanumeric so ssh can never
	// read it as an option ("-oProxyCommand=...").
	cloneHostPattern = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9.-]*[A-Za-z0-9])?$`)
	cloneUserPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	clonePathPattern = regexp.MustCompile(`^[A-Za-z0-9._~][A-Za-z0-9._~/-]*$`)
)

// ValidUsername reports whether name is a managed account name.
func ValidUsername(name string) bool { return usernamePattern.MatchString(name) }

func validateUsername(name string) error {
	if !ValidUsername(name) {
		return fmt.Errorf("invalid username %q", name)
	}
	return nil
}

// Project (omo-p-), team (omo-t-) and user private (omo-u-) groups.
func validateGroupName(name string) error {
	if !groupPattern.MatchString(name) {
		return fmt.Errorf("invalid group %q", name)
	}
	return nil
}

func validateID(field string, id int) error {
	if id <= 0 || id > 1<<31-1 {
		return fmt.Errorf("%s out of range", field)
	}
	return nil
}

func validateEngineID(id string) error {
	if !engineIDPattern.MatchString(id) {
		return errors.New("invalid engineId")
	}
	return nil
}

// InUserBinDir reports whether dst is a direct child of a .local/bin directory.
// The supervisor also checks that directory is the user's own.
func InUserBinDir(dst string) bool {
	dir := path.Dir(dst)
	return path.Base(dir) == "bin" && path.Base(path.Dir(dir)) == ".local"
}

// validatePath checks a supervisor-side Linux path, so it uses POSIX path
// rules whatever OS the server itself runs on.
func validatePath(field, value string) error {
	switch {
	case value == "" || len(value) > 4096:
		return fmt.Errorf("%s has invalid length", field)
	case strings.ContainsRune(value, 0):
		return fmt.Errorf("%s contains NUL", field)
	case !path.IsAbs(value) || path.Clean(value) != value:
		return fmt.Errorf("%s must be an absolute clean path", field)
	}
	return nil
}

func validateMode(mode uint32) error {
	if mode&^0o777 != 0 {
		return errors.New("mode may only carry permission bits")
	}
	return nil
}

func validateBase64(content string) error {
	if _, err := base64.StdEncoding.DecodeString(content); err != nil {
		return errors.New("invalid base64 content")
	}
	return nil
}

// ValidateEngineEnvKey accepts caller-provided engine environment keys:
// OMO_*/SENPI_* except the agent-dir keys the supervisor owns.
func ValidateEngineEnvKey(key string) error {
	switch {
	case !engineEnvPattern.MatchString(key):
		return fmt.Errorf("environment key %q is not allowed", key)
	case key == "OMO_CODING_AGENT_DIR" || key == "SENPI_CODING_AGENT_DIR":
		return fmt.Errorf("environment key %q is owned by the supervisor", key)
	}
	return nil
}

func validateEnvValue(key, value string) error {
	if strings.ContainsRune(value, 0) {
		return fmt.Errorf("environment value of %q contains NUL", key)
	}
	return nil
}

func (p ProviderKeyPlaceholder) Validate() error {
	if _, ok := p.Provider.KeyEnvironmentName(); !ok {
		return fmt.Errorf("unsupported provider %q", p.Provider)
	}
	if !keyPlaceholderPattern.MatchString(p.Value) {
		return errors.New("invalid provider key placeholder")
	}
	return nil
}

// ValidateCloneURL accepts an https URL without credentials, or an SSH URL
// (ssh://[user@]host[:port]/path or user@host:path) that names only a user,
// never a password.
func ValidateCloneURL(raw string) error {
	if raw == "" || strings.ContainsFunc(raw, func(r rune) bool { return r <= ' ' || r == 0x7f }) {
		return errors.New("invalid clone url")
	}
	if user, rest, ok := strings.Cut(raw, "@"); ok && !strings.Contains(raw, "://") {
		host, repoPath, ok := strings.Cut(rest, ":")
		if !ok || !cloneUserPattern.MatchString(user) || !cloneHostPattern.MatchString(host) || !clonePathPattern.MatchString(repoPath) {
			return errors.New("invalid ssh clone url")
		}
		return nil
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Opaque != "" || parsed.RawQuery != "" || parsed.Fragment != "" {
		return errors.New("invalid clone url")
	}
	switch parsed.Scheme {
	case "https":
		if parsed.Host == "" {
			return errors.New("invalid clone url")
		}
		if parsed.User != nil {
			return errors.New("clone url must not carry credentials")
		}
	case "ssh":
		_, hasPassword := parsed.User.Password()
		if hasPassword || (parsed.User != nil && !cloneUserPattern.MatchString(parsed.User.Username())) {
			return errors.New("clone url must not carry credentials")
		}
		if !cloneHostPattern.MatchString(parsed.Hostname()) || !clonePathPattern.MatchString(strings.TrimPrefix(parsed.Path, "/")) {
			return errors.New("invalid ssh clone url")
		}
	default:
		return errors.New("clone url must be https or ssh")
	}
	return nil
}

// ACL entry kinds.
const (
	ACLUser  = "user"
	ACLGroup = "group"
	ACLMask  = "mask"
	ACLOther = "other"
)

// ACLEntry is one POSIX ACL entry. ID selects a named user or group by
// numeric id; without it, user and group mean the owning user and group.
type ACLEntry struct {
	Kind  string `json:"kind"`
	ID    *int   `json:"id,omitempty"`
	Perms string `json:"perms"`
}

func validateACLEntries(entries []ACLEntry) error {
	seen := map[string]bool{}
	named := false
	for _, entry := range entries {
		if !aclPermsPattern.MatchString(entry.Perms) {
			return fmt.Errorf("invalid ACL perms %q", entry.Perms)
		}
		switch entry.Kind {
		case ACLUser, ACLGroup:
			if entry.ID != nil {
				if *entry.ID < 0 || *entry.ID > 1<<31-1 {
					return errors.New("ACL id out of range")
				}
				named = true
			}
		case ACLMask, ACLOther:
			if entry.ID != nil {
				return fmt.Errorf("ACL %s entry takes no id", entry.Kind)
			}
		default:
			return fmt.Errorf("invalid ACL kind %q", entry.Kind)
		}
		key := entry.Kind
		if entry.ID != nil {
			key = fmt.Sprintf("%s:%d", entry.Kind, *entry.ID)
		}
		if seen[key] {
			return fmt.Errorf("duplicate ACL entry %s", key)
		}
		seen[key] = true
	}
	if !seen[ACLUser] || !seen[ACLGroup] || !seen[ACLOther] {
		return errors.New("ACL requires owner user, owner group and other entries")
	}
	if named && !seen[ACLMask] {
		return errors.New("ACL with named entries requires a mask")
	}
	return nil
}
