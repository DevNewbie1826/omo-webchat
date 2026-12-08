// Package config loads runtime configuration from CLI flags and environment.
package config

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/cursorstore"
)

const (
	RegistrationInvite = "invite"
	RegistrationOpen   = "open"
)

// SSODevWarning is reported when OIDC is enabled without --multi-user: sign-in
// and identity work, but every user shares the server's engine and OS account.
const SSODevWarning = "sso-dev: users share one engine and OS account; not for shared use"

const (
	defaultOIDCScopes = "openid email profile"
	defaultUIDRange   = "20000-59999"
	uidRangeFloor     = 1000  // below this, UIDs/GIDs belong to the system
	uidRangeCeiling   = 65535 // fits a 65536-id rootless subordinate id map
)

// goos is the operating system the server runs on. Tests replace it so the
// multi-user platform gate can be exercised on any host.
var goos = runtime.GOOS

// PathMapping maps a path prefix from an old host install onto this container.
type PathMapping struct {
	HostPrefix      string
	ContainerPrefix string
}

// Config holds all runtime settings for the server.
type Config struct {
	Host        string
	Port        int
	Password    string
	Root        string
	StateDir    string
	Provider    string
	Daemon      bool
	Stop        bool
	Status      bool
	DaemonChild bool

	PublicURL        string
	OIDCIssuer       string
	OIDCClientID     string
	OIDCClientSecret string
	OIDCScopes       []string
	AdminEmails      []string
	Registration     string
	OIDCOnly         bool

	MultiUser        bool
	HomesDir         string
	UIDMin           int
	UIDMax           int
	SupervisorSocket string
	MaxEngines       int
	EngineIdle       time.Duration

	LegacyAgentDir string
	LegacyStateDir string
	LegacyPathMap  []PathMapping

	// Warnings recorded during validation; each is also logged at load time.
	Warnings []string
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func providerEnv() string {
	if v := os.Getenv("OMO_PROVIDER"); v != "" {
		return v
	}
	return envOr("GAJAE_PROVIDER", "omo")
}

func envPort(fallback int) int {
	if v := os.Getenv("TH_PORT"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return fallback
}

type repeatedFlag []string

func (r *repeatedFlag) String() string { return strings.Join(*r, ",") }

func (r *repeatedFlag) Set(value string) error {
	*r = append(*r, value)
	return nil
}

// Load parses CLI flags (with environment fallbacks) and validates the result.
func Load(ctx context.Context, args []string) (*Config, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("resolving home directory: %w", err)
	}

	fs := flag.NewFlagSet("omo-webchat", flag.ContinueOnError)
	host := fs.String("host", envOr("TH_HOST", "127.0.0.1"), "listen address (loopback only; expose remotely via a TLS reverse proxy)")
	port := fs.Int("port", envPort(8080), "listen port")
	password := fs.String("password", envOr("TH_PASSWORD", ""), "access password (required)")
	root := fs.String("root", envOr("TH_ROOT", home), "root directory for file browsing")
	stateDir := fs.String("state-dir", envOr("TH_STATE_DIR", ""), "state directory overriding the default (also TH_STATE_DIR)")
	provider := fs.String("provider", providerEnv(), "agent provider: omo")
	daemon := fs.Bool("daemon", false, "run in the background")
	stop := fs.Bool("stop", false, "stop the background server")
	status := fs.Bool("status", false, "show background server status")
	publicURL := fs.String("public-url", envOr("TH_PUBLIC_URL", ""), "public base URL of the deployment, used for OIDC redirects and cookies (also TH_PUBLIC_URL)")
	oidcIssuer := fs.String("oidc-issuer", envOr("TH_OIDC_ISSUER", ""), "OIDC issuer URL (also TH_OIDC_ISSUER)")
	oidcClientID := fs.String("oidc-client-id", envOr("TH_OIDC_CLIENT_ID", ""), "OIDC client id (also TH_OIDC_CLIENT_ID)")
	oidcSecretFile := fs.String("oidc-client-secret-file", "", "file holding the OIDC client secret (or set TH_OIDC_CLIENT_SECRET)")
	oidcScopes := fs.String("oidc-scopes", defaultOIDCScopes, "space separated OIDC scopes")
	adminEmails := fs.String("admin-emails", "", "comma separated admin email addresses")
	registration := fs.String("registration", RegistrationInvite, "registration policy: invite or open")
	oidcOnly := fs.Bool("oidc-only", false, "disable password login")
	multiUser := fs.Bool("multi-user", false, "enable multi-user mode (linux only)")
	homesDir := fs.String("homes-dir", "/home/omo", "directory holding per-user home directories (multi-user mode)")
	uidRange := fs.String("uid-range", defaultUIDRange, "UID/GID range allocated to users as min-max (multi-user mode)")
	supervisorSocket := fs.String("supervisor-socket", "/run/omo-webchat/supervisor.sock", "privileged supervisor socket path (multi-user mode)")
	legacyAgentDir := fs.String("legacy-agent-dir", "", "read-only mount of an old host agent directory (legacy import)")
	legacyStateDir := fs.String("legacy-state-dir", "", "read-only mount of an old host state directory (legacy import)")
	legacyPathMap := &repeatedFlag{}
	fs.Var(legacyPathMap, "legacy-path-map", "hostPrefix=containerPrefix path mapping for legacy import; repeatable")
	maxEngines := fs.Int("max-engines", 20, "maximum number of running engines")
	engineIdle := fs.Duration("engine-idle", 30*time.Minute, "idle time before an engine is stopped")
	daemonChild := os.Getenv("TH_DAEMON_CHILD") == "1"
	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	if (*daemon && (*stop || *status)) || (*stop && *status) {
		return nil, errors.New("--daemon, --stop, and --status cannot be combined")
	}
	if daemonChild && (*stop || *status) {
		return nil, errors.New("TH_DAEMON_CHILD cannot be combined with --stop or --status")
	}

	serving := !*stop && !*status
	cfg := &Config{
		Host:             *host,
		Port:             *port,
		Password:         *password,
		Root:             *root,
		StateDir:         *stateDir,
		Provider:         *provider,
		Daemon:           *daemon,
		Stop:             *stop,
		Status:           *status,
		DaemonChild:      daemonChild,
		PublicURL:        strings.TrimSpace(*publicURL),
		OIDCIssuer:       strings.TrimSpace(*oidcIssuer),
		OIDCClientID:     strings.TrimSpace(*oidcClientID),
		OIDCScopes:       strings.Fields(*oidcScopes),
		Registration:     strings.ToLower(strings.TrimSpace(*registration)),
		OIDCOnly:         *oidcOnly,
		MultiUser:        *multiUser,
		HomesDir:         *homesDir,
		SupervisorSocket: *supervisorSocket,
		MaxEngines:       *maxEngines,
		EngineIdle:       *engineIdle,
		LegacyAgentDir:   *legacyAgentDir,
		LegacyStateDir:   *legacyStateDir,
	}
	if cfg.StateDir != "" {
		// Unlike --root, the state directory needs no existence check: it is
		// created on demand by the store and daemon path resolution.
		abs, err := filepath.Abs(filepath.Clean(cfg.StateDir))
		if err != nil {
			return nil, fmt.Errorf("resolving state directory: %w", err)
		}
		cfg.StateDir = abs
	}
	if !serving {
		// --stop and --status never serve, so they stay exempt from every
		// serving requirement and validation below.
		return cfg, nil
	}
	if cfg.MultiUser && goos != "linux" {
		// Checked first so an off-linux invocation names the real blocker
		// instead of the next missing flag.
		return nil, fmt.Errorf("--multi-user is only supported on linux (current OS: %s)", goos)
	}
	if cfg.MultiUser && cfg.OIDCIssuer == "" {
		return nil, errors.New("--multi-user requires --oidc-issuer")
	}
	if cfg.MultiUser && cfg.PublicURL == "" {
		return nil, errors.New("--multi-user requires --public-url")
	}
	if cfg.OIDCOnly && cfg.OIDCIssuer == "" {
		return nil, errors.New("--oidc-only requires --oidc-issuer")
	}
	if cfg.Password == "" && cfg.OIDCIssuer == "" {
		return nil, errors.New("--password is required (or set TH_PASSWORD) unless --oidc-issuer is set")
	}
	if *provider == "senpi" {
		cfg.Provider = "omo"
	}
	if cfg.Provider != "omo" {
		return nil, fmt.Errorf("unsupported provider %q (only omo is accepted)", *provider)
	}
	absRoot, err := filepath.Abs(filepath.Clean(*root))
	if err != nil {
		return nil, fmt.Errorf("resolving root directory: %w", err)
	}
	resolvedRoot, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		return nil, fmt.Errorf("resolving root directory symlinks: %w", err)
	}
	info, err := os.Stat(resolvedRoot)
	if err != nil {
		return nil, fmt.Errorf("root directory %s: %w", resolvedRoot, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("root %s is not a directory", resolvedRoot)
	}
	cfg.Root = resolvedRoot
	if len(cfg.OIDCScopes) == 0 {
		return nil, errors.New("--oidc-scopes must list at least one scope")
	}
	switch cfg.Registration {
	case RegistrationInvite, RegistrationOpen:
	default:
		return nil, fmt.Errorf("registration policy %q must be %q or %q", cfg.Registration, RegistrationInvite, RegistrationOpen)
	}
	if cfg.UIDMin, cfg.UIDMax, err = parseUIDRange(*uidRange); err != nil {
		return nil, err
	}
	if cfg.AdminEmails, err = parseAdminEmails(*adminEmails); err != nil {
		return nil, err
	}
	if cfg.MaxEngines <= 0 {
		return nil, errors.New("--max-engines must be positive")
	}
	if cfg.EngineIdle <= 0 {
		return nil, errors.New("--engine-idle must be positive")
	}
	for _, legacy := range []struct {
		flag  string
		value string
	}{
		{"--legacy-agent-dir", cfg.LegacyAgentDir},
		{"--legacy-state-dir", cfg.LegacyStateDir},
	} {
		if legacy.value != "" && !filepath.IsAbs(legacy.value) {
			return nil, fmt.Errorf("%s must be an absolute container path", legacy.flag)
		}
	}
	if cfg.LegacyPathMap, err = parsePathMappings(*legacyPathMap); err != nil {
		return nil, err
	}
	if cfg.OIDCIssuer != "" {
		issuer, err := validateIssuerURL(cfg.OIDCIssuer)
		if err != nil {
			return nil, err
		}
		cfg.OIDCIssuer = issuer
		if cfg.OIDCClientID == "" {
			return nil, errors.New("OIDC client id is required (set --oidc-client-id or TH_OIDC_CLIENT_ID)")
		}
		if cfg.PublicURL == "" {
			return nil, errors.New("public URL is required when OIDC is enabled (set --public-url or TH_PUBLIC_URL)")
		}
		secret, err := loadOIDCClientSecret(*oidcSecretFile)
		if err != nil {
			return nil, err
		}
		cfg.OIDCClientSecret = secret
	}
	if cfg.PublicURL != "" {
		publicURL, err := normalizePublicURL(cfg.PublicURL)
		if err != nil {
			return nil, err
		}
		cfg.PublicURL = publicURL
	}
	if cfg.OIDCIssuer != "" && !cfg.MultiUser {
		if !IsLoopbackHost(cfg.Host) {
			return nil, fmt.Errorf("OIDC without --multi-user (sso-dev mode) requires a loopback --host (127.0.0.1, ::1 or localhost), got %q", cfg.Host)
		}
		cfg.Warnings = append(cfg.Warnings, SSODevWarning)
		slog.Warn(SSODevWarning)
	}
	if cfg.MultiUser {
		if err := cfg.validateMultiUserPaths(); err != nil {
			return nil, err
		}
	}
	return cfg, nil
}

// PasswordLoginAllowed reports whether the password form may authenticate a
// request from remoteAddr. --oidc-only disables it; multi-user mode keeps it
// only for loopback clients (the break-glass local admin).
func (c *Config) PasswordLoginAllowed(remoteAddr string) bool {
	if c.OIDCOnly {
		return false
	}
	if !c.MultiUser {
		return true
	}
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	return IsLoopbackHost(host)
}

// IsLoopbackHost reports whether a listen or client host names the loopback
// interface: 127.0.0.0/8, ::1 or localhost.
func IsLoopbackHost(host string) bool {
	host = strings.TrimSpace(host)
	if host == "" {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = host[1 : len(host)-1]
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// validateMultiUserPaths enforces the filesystem contract of multi-user mode:
// an absolute supervisor socket, an existing homes directory, and no overlap
// between --root and either the homes directory or the state directory.
func (c *Config) validateMultiUserPaths() error {
	if !filepath.IsAbs(c.SupervisorSocket) {
		return errors.New("--multi-user requires an absolute --supervisor-socket path")
	}
	if !filepath.IsAbs(c.HomesDir) {
		return errors.New("--homes-dir must be an absolute path")
	}
	homes, err := filepath.EvalSymlinks(filepath.Clean(c.HomesDir))
	if err != nil {
		return fmt.Errorf("homes directory %s: %w", c.HomesDir, err)
	}
	info, err := os.Stat(homes)
	if err != nil {
		return fmt.Errorf("homes directory %s: %w", homes, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("homes directory %s is not a directory", homes)
	}
	c.HomesDir = homes

	stateDir := c.StateDir
	if stateDir == "" {
		// Resolving here mirrors api.Run, which creates the default state
		// directory when --state-dir is absent.
		stateDir, err = cursorstore.StateDir()
		if err != nil {
			return fmt.Errorf("resolving default state directory: %w", err)
		}
	}
	stateDir = resolveForOverlap(stateDir)

	if pathContains(c.Root, homes) || pathContains(homes, c.Root) {
		return fmt.Errorf("--root %s must not overlap --homes-dir %s in multi-user mode", c.Root, homes)
	}
	if pathContains(c.Root, stateDir) || pathContains(stateDir, c.Root) {
		return fmt.Errorf("--root %s must not overlap the state directory %s in multi-user mode", c.Root, stateDir)
	}
	return nil
}

// resolveForOverlap resolves symlinks for an overlap comparison and falls back
// to the cleaned path when the target does not exist yet (the state directory
// may be created later by the server).
func resolveForOverlap(path string) string {
	clean := filepath.Clean(path)
	if resolved, err := filepath.EvalSymlinks(clean); err == nil {
		return resolved
	}
	return clean
}

func pathContains(outer, inner string) bool {
	rel, err := filepath.Rel(outer, inner)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

func validateIssuerURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" || u.User != nil ||
		(u.Scheme != "http" && u.Scheme != "https") || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("OIDC issuer %q must be an absolute http(s) URL without query or fragment", raw)
	}
	// The issuer string is compared verbatim against discovery documents, so it
	// is never rewritten here.
	return raw, nil
}

func normalizePublicURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" || u.User != nil ||
		(u.Scheme != "http" && u.Scheme != "https") {
		return "", fmt.Errorf("public URL %q must be an absolute http(s) URL", raw)
	}
	if u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return "", fmt.Errorf("public URL %q must not contain a path, query or fragment", raw)
	}
	return u.Scheme + "://" + u.Host, nil
}

// loadOIDCClientSecret reads the client secret from TH_OIDC_CLIENT_SECRET or
// from the file named by --oidc-client-secret-file. There is deliberately no
// command-line secret flag: arguments are visible in the process list.
func loadOIDCClientSecret(file string) (string, error) {
	envSecret := os.Getenv("TH_OIDC_CLIENT_SECRET")
	if envSecret != "" && file != "" {
		return "", errors.New("OIDC client secret must come from exactly one source: TH_OIDC_CLIENT_SECRET or --oidc-client-secret-file")
	}
	if envSecret != "" {
		return envSecret, nil
	}
	if file == "" {
		return "", errors.New("OIDC client secret is required (set TH_OIDC_CLIENT_SECRET or --oidc-client-secret-file)")
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		return "", fmt.Errorf("reading OIDC client secret file: %w", err)
	}
	secret := strings.TrimSpace(string(raw))
	if secret == "" {
		return "", fmt.Errorf("OIDC client secret file %s is empty", file)
	}
	return secret, nil
}

func parseUIDRange(raw string) (int, int, error) {
	invalid := fmt.Errorf("uid range %q must be min-max with %d <= min <= max <= %d", raw, uidRangeFloor, uidRangeCeiling)
	parts := strings.Split(raw, "-")
	if len(parts) != 2 {
		return 0, 0, invalid
	}
	minUID, minErr := strconv.Atoi(strings.TrimSpace(parts[0]))
	maxUID, maxErr := strconv.Atoi(strings.TrimSpace(parts[1]))
	if minErr != nil || maxErr != nil || minUID < uidRangeFloor || maxUID > uidRangeCeiling || minUID > maxUID {
		return 0, 0, invalid
	}
	return minUID, maxUID, nil
}

func parseAdminEmails(raw string) ([]string, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	var emails []string
	seen := make(map[string]bool)
	for _, part := range strings.Split(raw, ",") {
		email := strings.ToLower(strings.TrimSpace(part))
		if email == "" {
			continue
		}
		local, domain, ok := strings.Cut(email, "@")
		if !ok || local == "" || domain == "" || strings.ContainsAny(email, " \t") {
			return nil, fmt.Errorf("admin email %q is not a valid email address", part)
		}
		if !seen[email] {
			seen[email] = true
			emails = append(emails, email)
		}
	}
	return emails, nil
}

// parsePathMappings reads host=container prefixes for a legacy import into the
// Linux container, so both sides follow POSIX path rules on every OS.
func parsePathMappings(raw []string) ([]PathMapping, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	mappings := make([]PathMapping, 0, len(raw))
	for _, entry := range raw {
		hostPrefix, containerPrefix, ok := strings.Cut(entry, "=")
		if !ok || hostPrefix == "" || containerPrefix == "" ||
			!path.IsAbs(hostPrefix) || !path.IsAbs(containerPrefix) {
			return nil, fmt.Errorf("legacy path map %q must be hostPrefix=containerPrefix with absolute paths", entry)
		}
		mappings = append(mappings, PathMapping{
			HostPrefix:      path.Clean(hostPrefix),
			ContainerPrefix: path.Clean(containerPrefix),
		})
	}
	return mappings, nil
}
