package config

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestLoadResolvesRootSymlink(t *testing.T) {
	target := t.TempDir()
	link := filepath.Join(t.TempDir(), "root")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("creating root symlink: %v", err)
	}
	want, err := filepath.EvalSymlinks(target)
	if err != nil {
		t.Fatalf("resolving target directory: %v", err)
	}

	cfg, err := Load(context.Background(), []string{"--password", "x", "--root", link})
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Root != want {
		t.Fatalf("Config.Root = %q, want resolved root %q", cfg.Root, want)
	}
}

func TestLoadProviderNormalizationAndPrecedence(t *testing.T) {
	for _, key := range []string{"TH_PASSWORD", "TH_PORT", "TH_HOST", "TH_ROOT", "TH_DAEMON_CHILD", "OMO_PROVIDER", "GAJAE_PROVIDER"} {
		t.Setenv(key, "")
	}
	root := t.TempDir()
	for _, provider := range []string{"omo", "senpi"} {
		t.Run(provider, func(t *testing.T) {
			cfg, err := Load(context.Background(), []string{"--password", "x", "--root", root, "--provider", provider})
			if err != nil || cfg.Provider != "omo" {
				t.Fatalf("Load() = cfg %v, error %v; want provider omo", cfg, err)
			}
		})
	}
	t.Setenv("GAJAE_PROVIDER", "senpi")
	t.Setenv("OMO_PROVIDER", "omo")
	cfg, err := Load(context.Background(), []string{"--password", "x", "--root", root})
	if err != nil || cfg.Provider != "omo" {
		t.Fatalf("environment precedence: cfg %v, error %v; want provider omo", cfg, err)
	}
	t.Setenv("OMO_PROVIDER", "other")
	if _, err := Load(context.Background(), []string{"--password", "x", "--root", root}); err == nil || !strings.Contains(err.Error(), "unsupported provider") {
		t.Fatalf("unsupported provider error = %v", err)
	}
}

func TestLoadRejectsUnsupportedProviderWhenServing(t *testing.T) {
	for _, key := range []string{"TH_PASSWORD", "TH_PORT", "TH_HOST", "TH_ROOT", "TH_DAEMON_CHILD", "GAJAE_PROVIDER"} {
		t.Setenv(key, "")
	}
	root := t.TempDir()

	t.Run("flag", func(t *testing.T) {
		_, err := Load(context.Background(), []string{
			"--password", "x",
			"--root", root,
			"--provider", "omp",
		})
		if err == nil {
			t.Fatal("Load() error = nil, want unsupported provider error")
		}
		if !strings.Contains(err.Error(), "unsupported provider") {
			t.Fatalf("Load() error = %q, want error containing %q", err.Error(), "unsupported provider")
		}
	})

	t.Run("env", func(t *testing.T) {
		t.Setenv("GAJAE_PROVIDER", "omp")
		_, err := Load(context.Background(), []string{
			"--password", "x",
			"--root", root,
		})
		if err == nil {
			t.Fatal("Load() error = nil, want unsupported provider error")
		}
		if !strings.Contains(err.Error(), "unsupported provider") {
			t.Fatalf("Load() error = %q, want error containing %q", err.Error(), "unsupported provider")
		}
	})
}

func TestLoadHostDefaultLoopback(t *testing.T) {
	for _, key := range []string{"TH_PASSWORD", "TH_PORT", "TH_HOST", "TH_ROOT", "TH_DAEMON_CHILD", "OMO_PROVIDER", "GAJAE_PROVIDER"} {
		t.Setenv(key, "")
	}
	cfg, err := Load(context.Background(), []string{"--password", "x", "--root", t.TempDir()})
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Host != "127.0.0.1" {
		t.Fatalf("Config.Host = %q, want loopback default 127.0.0.1", cfg.Host)
	}
}

func TestLoadHostEnvAndFlagOverride(t *testing.T) {
	for _, key := range []string{"TH_PASSWORD", "TH_PORT", "TH_HOST", "TH_ROOT", "TH_DAEMON_CHILD", "OMO_PROVIDER", "GAJAE_PROVIDER"} {
		t.Setenv(key, "")
	}
	root := t.TempDir()

	t.Run("env override", func(t *testing.T) {
		t.Setenv("TH_HOST", "0.0.0.0")
		cfg, err := Load(context.Background(), []string{"--password", "x", "--root", root})
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if cfg.Host != "0.0.0.0" {
			t.Fatalf("Config.Host = %q, want TH_HOST override 0.0.0.0", cfg.Host)
		}
	})

	t.Run("flag beats env", func(t *testing.T) {
		t.Setenv("TH_HOST", "0.0.0.0")
		cfg, err := Load(context.Background(), []string{"--password", "x", "--root", root, "--host", "127.0.0.1"})
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if cfg.Host != "127.0.0.1" {
			t.Fatalf("Config.Host = %q, want explicit --host to win over TH_HOST", cfg.Host)
		}
	})
}

func TestStateDirFlag(t *testing.T) {
	for _, key := range []string{"TH_PASSWORD", "TH_PORT", "TH_HOST", "TH_ROOT", "TH_DAEMON_CHILD", "OMO_PROVIDER", "GAJAE_PROVIDER", "TH_STATE_DIR"} {
		t.Setenv(key, "")
	}
	root := t.TempDir()

	t.Run("flag resolves to absolute path", func(t *testing.T) {
		dir := t.TempDir()
		want, err := filepath.Abs(dir)
		if err != nil {
			t.Fatalf("resolving want: %v", err)
		}
		cfg, err := Load(context.Background(), []string{"--password", "x", "--root", root, "--state-dir", dir})
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if cfg.StateDir != want {
			t.Fatalf("Config.StateDir = %q, want %q", cfg.StateDir, want)
		}
	})

	t.Run("flag and env absent", func(t *testing.T) {
		cfg, err := Load(context.Background(), []string{"--password", "x", "--root", root})
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if cfg.StateDir != "" {
			t.Fatalf("Config.StateDir = %q, want empty", cfg.StateDir)
		}
	})

	t.Run("env fallback", func(t *testing.T) {
		envDir := t.TempDir()
		want, err := filepath.Abs(envDir)
		if err != nil {
			t.Fatalf("resolving want: %v", err)
		}
		t.Setenv("TH_STATE_DIR", envDir)
		cfg, err := Load(context.Background(), []string{"--password", "x", "--root", root})
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if cfg.StateDir != want {
			t.Fatalf("Config.StateDir = %q, want %q", cfg.StateDir, want)
		}
	})

	t.Run("flag beats env", func(t *testing.T) {
		envDir := t.TempDir()
		flagDir := t.TempDir()
		want, err := filepath.Abs(flagDir)
		if err != nil {
			t.Fatalf("resolving want: %v", err)
		}
		t.Setenv("TH_STATE_DIR", envDir)
		cfg, err := Load(context.Background(), []string{"--password", "x", "--root", root, "--state-dir", flagDir})
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if cfg.StateDir != want {
			t.Fatalf("Config.StateDir = %q, want %q (flag must win over TH_STATE_DIR)", cfg.StateDir, want)
		}
	})
}

func TestLoad(t *testing.T) {
	for _, key := range []string{"TH_PASSWORD", "TH_PORT", "TH_HOST", "TH_ROOT", "TH_DAEMON_CHILD", "GAJAE_PROVIDER"} {
		t.Setenv(key, "")
	}

	ctx := context.Background()

	tests := []struct {
		name        string
		args        []string
		wantErr     string
		daemonChild bool
		check       func(t *testing.T, cfg *Config)
	}{
		{
			name: "stop succeeds without password",
			args: []string{"--stop"},
			check: func(t *testing.T, cfg *Config) {
				if !cfg.Stop {
					t.Errorf("Config.Stop = false, want true")
				}
				if cfg.Status {
					t.Errorf("Config.Status = true, want false")
				}
				if cfg.Daemon {
					t.Errorf("Config.Daemon = true, want false")
				}
			},
		},
		{
			name: "stop ignores unsupported provider",
			args: []string{"--stop", "--provider", "senpi"},
			check: func(t *testing.T, cfg *Config) {
				if !cfg.Stop {
					t.Errorf("Config.Stop = false, want true")
				}
			},
		},
		{
			name: "status succeeds without password",
			args: []string{"--status"},
			check: func(t *testing.T, cfg *Config) {
				if !cfg.Status {
					t.Errorf("Config.Status = false, want true")
				}
				if cfg.Stop {
					t.Errorf("Config.Stop = true, want false")
				}
			},
		},
		{
			name: "status ignores unsupported provider",
			args: []string{"--status", "--provider", "omp"},
			check: func(t *testing.T, cfg *Config) {
				if !cfg.Status {
					t.Errorf("Config.Status = false, want true")
				}
			},
		},
		{
			name:    "no args without password fails",
			args:    []string{},
			wantErr: "--password is required",
		},
		{
			name:    "daemon without password fails",
			args:    []string{"--daemon"},
			wantErr: "--password is required",
		},
		{
			name:    "daemon and stop cannot combine",
			args:    []string{"--daemon", "--stop"},
			wantErr: "cannot be combined",
		},
		{
			name:    "stop and status cannot combine",
			args:    []string{"--stop", "--status"},
			wantErr: "cannot be combined",
		},
		{
			name:        "daemon child environment with password succeeds",
			args:        []string{"--password", "x"},
			daemonChild: true,
			check: func(t *testing.T, cfg *Config) {
				if !cfg.DaemonChild {
					t.Errorf("Config.DaemonChild = false, want true")
				}
				if cfg.Password != "x" {
					t.Errorf("Config.Password = %q, want %q", cfg.Password, "x")
				}
			},
		},
		{
			name: "password and port succeed with absolute root",
			args: []string{"--password", "x", "--port", "18231"},
			check: func(t *testing.T, cfg *Config) {
				if cfg.Port != 18231 {
					t.Errorf("Config.Port = %d, want 18231", cfg.Port)
				}
				if !filepath.IsAbs(cfg.Root) {
					t.Errorf("Config.Root = %q, want absolute path", cfg.Root)
				}
				if cfg.Provider != "omo" {
					t.Errorf("Config.Provider = %q, want %q", cfg.Provider, "omo")
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("TH_DAEMON_CHILD", "")
			if tt.daemonChild {
				t.Setenv("TH_DAEMON_CHILD", "1")
			}
			cfg, err := Load(ctx, tt.args)
			if tt.wantErr != "" {
				if err == nil {
					t.Fatalf("Load() error = nil, want error containing %q", tt.wantErr)
				}
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("Load() error = %q, want error containing %q", err.Error(), tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Load() unexpected error: %v", err)
			}
			if cfg == nil {
				t.Fatal("Load() returned nil Config without error")
			}
			if tt.check != nil {
				tt.check(t, cfg)
			}
		})
	}
}

func clearConfigEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{
		"TH_PASSWORD", "TH_PORT", "TH_HOST", "TH_ROOT", "TH_STATE_DIR", "TH_DAEMON_CHILD",
		"OMO_PROVIDER", "GAJAE_PROVIDER",
		"TH_PUBLIC_URL", "TH_OIDC_ISSUER", "TH_OIDC_CLIENT_ID", "TH_OIDC_CLIENT_SECRET",
		"XDG_STATE_HOME",
	} {
		t.Setenv(key, "")
	}
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
}

// captureSlog routes the default logger into a buffer so startup warnings can be
// asserted without touching stderr. It must be called after clearConfigEnv.
func captureSlog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return &buf
}

func setGOOS(t *testing.T, name string) {
	t.Helper()
	previous := goos
	goos = name
	t.Cleanup(func() { goos = previous })
}

func oidcArgs(root string, extra ...string) []string {
	return append([]string{
		"--password", "x",
		"--root", root,
		"--oidc-issuer", "https://idp.example",
		"--oidc-client-id", "client",
		"--public-url", "https://chat.example",
	}, extra...)
}

func TestLoadIdentityDefaults(t *testing.T) {
	clearConfigEnv(t)
	cfg, err := Load(context.Background(), []string{"--password", "x", "--root", t.TempDir()})
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.PublicURL != "" || cfg.OIDCIssuer != "" || cfg.OIDCClientID != "" || cfg.OIDCClientSecret != "" {
		t.Errorf("OIDC fields = %q/%q/%q, want empty", cfg.PublicURL, cfg.OIDCIssuer, cfg.OIDCClientID)
	}
	if want := []string{"openid", "email", "profile"}; !slices.Equal(cfg.OIDCScopes, want) {
		t.Errorf("Config.OIDCScopes = %v, want %v", cfg.OIDCScopes, want)
	}
	if cfg.Registration != RegistrationInvite {
		t.Errorf("Config.Registration = %q, want %q", cfg.Registration, RegistrationInvite)
	}
	if cfg.OIDCOnly || cfg.MultiUser {
		t.Errorf("Config.OIDCOnly/MultiUser = %v/%v, want false/false", cfg.OIDCOnly, cfg.MultiUser)
	}
	if cfg.HomesDir != "/home/omo" {
		t.Errorf("Config.HomesDir = %q, want /home/omo", cfg.HomesDir)
	}
	if cfg.UIDMin != 20000 || cfg.UIDMax != 59999 {
		t.Errorf("Config.UID range = %d-%d, want 20000-59999", cfg.UIDMin, cfg.UIDMax)
	}
	if cfg.SupervisorSocket != "/run/omo-webchat/supervisor.sock" {
		t.Errorf("Config.SupervisorSocket = %q, want /run/omo-webchat/supervisor.sock", cfg.SupervisorSocket)
	}
	if cfg.MaxEngines != 20 {
		t.Errorf("Config.MaxEngines = %d, want 20", cfg.MaxEngines)
	}
	if cfg.EngineIdle != 30*time.Minute {
		t.Errorf("Config.EngineIdle = %s, want 30m", cfg.EngineIdle)
	}
	if len(cfg.AdminEmails) != 0 || len(cfg.LegacyPathMap) != 0 || len(cfg.Warnings) != 0 {
		t.Errorf("Config lists = %v/%v/%v, want empty", cfg.AdminEmails, cfg.LegacyPathMap, cfg.Warnings)
	}
}

func TestLoadIdentityEnvFallbacks(t *testing.T) {
	clearConfigEnv(t)
	root := t.TempDir()
	t.Setenv("TH_PUBLIC_URL", "https://env.example")
	t.Setenv("TH_OIDC_ISSUER", "https://env-idp.example")
	t.Setenv("TH_OIDC_CLIENT_ID", "env-client")
	t.Setenv("TH_OIDC_CLIENT_SECRET", "env-secret")

	cfg, err := Load(context.Background(), []string{"--password", "x", "--root", root})
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.PublicURL != "https://env.example" || cfg.OIDCIssuer != "https://env-idp.example" || cfg.OIDCClientID != "env-client" || cfg.OIDCClientSecret != "env-secret" {
		t.Errorf("env fallbacks = %q/%q/%q/%q", cfg.PublicURL, cfg.OIDCIssuer, cfg.OIDCClientID, cfg.OIDCClientSecret)
	}
	if len(cfg.Warnings) != 1 || cfg.Warnings[0] != SSODevWarning {
		t.Errorf("Config.Warnings = %v, want [%q]", cfg.Warnings, SSODevWarning)
	}

	cfg, err = Load(context.Background(), []string{
		"--password", "x", "--root", root,
		"--public-url", "https://flag.example",
		"--oidc-issuer", "https://flag-idp.example",
		"--oidc-client-id", "flag-client",
	})
	if err != nil {
		t.Fatalf("Load() with flag overrides error = %v", err)
	}
	if cfg.PublicURL != "https://flag.example" || cfg.OIDCIssuer != "https://flag-idp.example" || cfg.OIDCClientID != "flag-client" {
		t.Errorf("flag overrides = %q/%q/%q, want flag values to win", cfg.PublicURL, cfg.OIDCIssuer, cfg.OIDCClientID)
	}
	if cfg.OIDCClientSecret != "env-secret" {
		t.Errorf("Config.OIDCClientSecret = %q, want the env secret", cfg.OIDCClientSecret)
	}
}

func TestLoadOIDCClientSecretSources(t *testing.T) {
	clearConfigEnv(t)
	root := t.TempDir()
	base := []string{
		"--password", "x", "--root", root,
		"--oidc-issuer", "https://idp.example",
		"--oidc-client-id", "client",
		"--public-url", "https://chat.example",
	}

	t.Run("file is trimmed", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "secret")
		if err := os.WriteFile(path, []byte("  s3cr3t\n"), 0o600); err != nil {
			t.Fatalf("writing secret file: %v", err)
		}
		cfg, err := Load(context.Background(), append(base, "--oidc-client-secret-file", path))
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if cfg.OIDCClientSecret != "s3cr3t" {
			t.Errorf("Config.OIDCClientSecret = %q, want trimmed file content", cfg.OIDCClientSecret)
		}
	})

	t.Run("env and file are ambiguous", func(t *testing.T) {
		t.Setenv("TH_OIDC_CLIENT_SECRET", "env-secret")
		path := filepath.Join(t.TempDir(), "secret")
		if err := os.WriteFile(path, []byte("file-secret"), 0o600); err != nil {
			t.Fatalf("writing secret file: %v", err)
		}
		_, err := Load(context.Background(), append(base, "--oidc-client-secret-file", path))
		if err == nil || !strings.Contains(err.Error(), "client secret") {
			t.Fatalf("Load() error = %v, want client secret source conflict", err)
		}
	})

	t.Run("missing", func(t *testing.T) {
		_, err := Load(context.Background(), base)
		if err == nil || !strings.Contains(err.Error(), "client secret") {
			t.Fatalf("Load() error = %v, want missing client secret", err)
		}
	})

	t.Run("empty file", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "secret")
		if err := os.WriteFile(path, []byte(" \n"), 0o600); err != nil {
			t.Fatalf("writing secret file: %v", err)
		}
		_, err := Load(context.Background(), append(base, "--oidc-client-secret-file", path))
		if err == nil || !strings.Contains(err.Error(), "client secret") {
			t.Fatalf("Load() error = %v, want empty client secret file error", err)
		}
	})

	t.Run("unreadable file", func(t *testing.T) {
		_, err := Load(context.Background(), append(base, "--oidc-client-secret-file", filepath.Join(t.TempDir(), "missing")))
		if err == nil || !strings.Contains(err.Error(), "client secret") {
			t.Fatalf("Load() error = %v, want unreadable client secret file error", err)
		}
	})
}

func TestLoadOIDCAndIdentityValidation(t *testing.T) {
	root := t.TempDir()

	tests := []struct {
		name    string
		args    []string
		env     map[string]string
		wantErr string
		check   func(t *testing.T, cfg *Config)
	}{
		{
			name:    "oidc only requires an issuer",
			args:    []string{"--password", "x", "--root", root, "--oidc-only"},
			wantErr: "oidc-only requires",
		},
		{
			name:    "issuer requires a client id",
			args:    []string{"--password", "x", "--root", root, "--oidc-issuer", "https://idp.example", "--public-url", "https://chat.example"},
			wantErr: "client id",
		},
		{
			name:    "issuer requires a public url",
			args:    []string{"--password", "x", "--root", root, "--oidc-issuer", "https://idp.example", "--oidc-client-id", "client"},
			wantErr: "public URL",
		},
		{
			name:    "issuer must be absolute",
			args:    oidcArgs(root, "--oidc-issuer", "idp.example"),
			wantErr: "issuer",
		},
		{
			name:    "issuer rejects a query",
			args:    oidcArgs(root, "--oidc-issuer", "https://idp.example/?x=1"),
			wantErr: "issuer",
		},
		{
			name:    "issuer rejects a non http scheme",
			args:    oidcArgs(root, "--oidc-issuer", "ftp://idp.example"),
			wantErr: "issuer",
		},
		{
			name:    "public url must be absolute",
			args:    oidcArgs(root, "--public-url", "chat.example"),
			wantErr: "public URL",
		},
		{
			name:    "public url rejects a path",
			args:    oidcArgs(root, "--public-url", "https://chat.example/sub"),
			wantErr: "public URL",
		},
		{
			name:    "public url rejects a query",
			args:    oidcArgs(root, "--public-url", "https://chat.example?next=1"),
			wantErr: "public URL",
		},
		{
			name:    "public url rejects a non http scheme",
			args:    oidcArgs(root, "--public-url", "ftp://chat.example"),
			wantErr: "public URL",
		},
		{
			name: "public url trailing slash is normalized",
			args: oidcArgs(root, "--public-url", "https://chat.example/"),
			check: func(t *testing.T, cfg *Config) {
				if cfg.PublicURL != "https://chat.example" {
					t.Errorf("Config.PublicURL = %q, want normalized https://chat.example", cfg.PublicURL)
				}
			},
		},
		{
			name:    "registration must be known",
			args:    []string{"--password", "x", "--root", root, "--registration", "closed"},
			wantErr: "registration",
		},
		{
			name: "registration open is accepted",
			args: []string{"--password", "x", "--root", root, "--registration", "open"},
			check: func(t *testing.T, cfg *Config) {
				if cfg.Registration != RegistrationOpen {
					t.Errorf("Config.Registration = %q, want %q", cfg.Registration, RegistrationOpen)
				}
			},
		},
		{
			name:    "uid range needs min and max",
			args:    []string{"--password", "x", "--root", root, "--uid-range", "20000"},
			wantErr: "uid range",
		},
		{
			name:    "uid range must be ordered",
			args:    []string{"--password", "x", "--root", root, "--uid-range", "60000-20000"},
			wantErr: "uid range",
		},
		{
			name:    "uid range rejects system ids",
			args:    []string{"--password", "x", "--root", root, "--uid-range", "999-20000"},
			wantErr: "uid range",
		},
		{
			name:    "uid range rejects ids beyond the rootless map",
			args:    []string{"--password", "x", "--root", root, "--uid-range", "20000-65536"},
			wantErr: "uid range",
		},
		{
			name: "uid range is parsed",
			args: []string{"--password", "x", "--root", root, "--uid-range", "30000-39999"},
			check: func(t *testing.T, cfg *Config) {
				if cfg.UIDMin != 30000 || cfg.UIDMax != 39999 {
					t.Errorf("Config.UID range = %d-%d, want 30000-39999", cfg.UIDMin, cfg.UIDMax)
				}
			},
		},
		{
			name:    "max engines must be positive",
			args:    []string{"--password", "x", "--root", root, "--max-engines", "0"},
			wantErr: "max-engines",
		},
		{
			name:    "engine idle must be positive",
			args:    []string{"--password", "x", "--root", root, "--engine-idle", "0s"},
			wantErr: "engine-idle",
		},
		{
			name:    "legacy path map needs a separator",
			args:    []string{"--password", "x", "--root", root, "--legacy-path-map", "/host/only"},
			wantErr: "legacy path map",
		},
		{
			name:    "legacy path map needs absolute prefixes",
			args:    []string{"--password", "x", "--root", root, "--legacy-path-map", "host/=/container"},
			wantErr: "legacy path map",
		},
		{
			name: "legacy path map is parsed",
			args: []string{
				"--password", "x", "--root", root,
				"--legacy-path-map", "/Users/me/.omo/agent=/legacy-agent",
				"--legacy-path-map", "/Users/me/src=/projects",
			},
			check: func(t *testing.T, cfg *Config) {
				want := []PathMapping{
					{HostPrefix: "/Users/me/.omo/agent", ContainerPrefix: "/legacy-agent"},
					{HostPrefix: "/Users/me/src", ContainerPrefix: "/projects"},
				}
				if !slices.Equal(cfg.LegacyPathMap, want) {
					t.Errorf("Config.LegacyPathMap = %v, want %v", cfg.LegacyPathMap, want)
				}
			},
		},
		{
			name:    "legacy agent dir must be absolute",
			args:    []string{"--password", "x", "--root", root, "--legacy-agent-dir", "legacy-agent"},
			wantErr: "legacy-agent-dir",
		},
		{
			name:    "legacy state dir must be absolute",
			args:    []string{"--password", "x", "--root", root, "--legacy-state-dir", "legacy-state"},
			wantErr: "legacy-state-dir",
		},
		{
			name: "admin emails are trimmed and lowercased",
			args: []string{"--password", "x", "--root", root, "--admin-emails", " Alice@Example.COM , bob@example.com,Alice@example.com"},
			check: func(t *testing.T, cfg *Config) {
				want := []string{"alice@example.com", "bob@example.com"}
				if !slices.Equal(cfg.AdminEmails, want) {
					t.Errorf("Config.AdminEmails = %v, want %v", cfg.AdminEmails, want)
				}
			},
		},
		{
			name:    "admin emails must look like emails",
			args:    []string{"--password", "x", "--root", root, "--admin-emails", "not-an-email"},
			wantErr: "admin email",
		},
		{
			name:    "sso-dev refuses a non loopback host",
			args:    oidcArgs(root, "--host", "0.0.0.0"),
			wantErr: "loopback",
		},
		{
			name: "sso-dev allows ipv4 loopback with a warning",
			args: oidcArgs(root, "--host", "127.0.0.1"),
			check: func(t *testing.T, cfg *Config) {
				if !slices.Equal(cfg.Warnings, []string{SSODevWarning}) {
					t.Errorf("Config.Warnings = %v, want [%q]", cfg.Warnings, SSODevWarning)
				}
			},
		},
		{
			name: "sso-dev allows ipv6 loopback",
			args: oidcArgs(root, "--host", "::1"),
			check: func(t *testing.T, cfg *Config) {
				if !slices.Equal(cfg.Warnings, []string{SSODevWarning}) {
					t.Errorf("Config.Warnings = %v, want [%q]", cfg.Warnings, SSODevWarning)
				}
			},
		},
		{
			name: "sso-dev allows localhost",
			args: oidcArgs(root, "--host", "localhost"),
			check: func(t *testing.T, cfg *Config) {
				if !slices.Equal(cfg.Warnings, []string{SSODevWarning}) {
					t.Errorf("Config.Warnings = %v, want [%q]", cfg.Warnings, SSODevWarning)
				}
			},
		},
		{
			name: "stop skips identity validation",
			args: []string{
				"--stop",
				"--oidc-issuer", "not a url",
				"--uid-range", "bogus",
				"--registration", "closed",
				"--multi-user",
			},
			check: func(t *testing.T, cfg *Config) {
				if !cfg.Stop {
					t.Errorf("Config.Stop = false, want true")
				}
			},
		},
		{
			name: "status skips identity validation",
			args: []string{
				"--status",
				"--oidc-issuer", "not a url",
				"--uid-range", "bogus",
			},
			check: func(t *testing.T, cfg *Config) {
				if !cfg.Status {
					t.Errorf("Config.Status = false, want true")
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clearConfigEnv(t)
			t.Setenv("TH_OIDC_CLIENT_SECRET", "secret")
			for key, value := range tt.env {
				t.Setenv(key, value)
			}
			cfg, err := Load(context.Background(), tt.args)
			if tt.wantErr != "" {
				if err == nil {
					t.Fatalf("Load() error = nil, want error containing %q", tt.wantErr)
				}
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("Load() error = %q, want error containing %q", err.Error(), tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Load() unexpected error: %v", err)
			}
			if tt.check != nil {
				tt.check(t, cfg)
			}
		})
	}
}

func TestLoadSSODevWarningIsLogged(t *testing.T) {
	clearConfigEnv(t)
	t.Setenv("TH_OIDC_CLIENT_SECRET", "secret")
	root := t.TempDir()

	t.Run("loopback logs exactly once", func(t *testing.T) {
		logs := captureSlog(t)
		cfg, err := Load(context.Background(), oidcArgs(root, "--host", "127.0.0.1"))
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if !slices.Equal(cfg.Warnings, []string{SSODevWarning}) {
			t.Errorf("Config.Warnings = %v, want [%q]", cfg.Warnings, SSODevWarning)
		}
		if got := strings.Count(logs.String(), SSODevWarning); got != 1 {
			t.Fatalf("sso-dev warning logged %d times, want 1; logs=%q", got, logs.String())
		}
	})

	t.Run("plain single-user logs nothing", func(t *testing.T) {
		logs := captureSlog(t)
		if _, err := Load(context.Background(), []string{"--password", "x", "--root", root}); err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if strings.Contains(logs.String(), SSODevWarning) {
			t.Fatalf("unexpected sso-dev warning in plain mode: %q", logs.String())
		}
	})

	t.Run("refused sso-dev logs nothing", func(t *testing.T) {
		logs := captureSlog(t)
		if _, err := Load(context.Background(), oidcArgs(root, "--host", "0.0.0.0")); err == nil {
			t.Fatal("Load() error = nil, want loopback refusal")
		}
		if strings.Contains(logs.String(), SSODevWarning) {
			t.Fatalf("loopback refusal must not log the sso-dev warning: %q", logs.String())
		}
	})

	t.Run("multi-user logs nothing", func(t *testing.T) {
		setGOOS(t, "linux")
		base := t.TempDir()
		projects := filepath.Join(base, "projects")
		homes := filepath.Join(base, "homes")
		state := filepath.Join(base, "state")
		for _, dir := range []string{projects, homes, state} {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatalf("creating %s: %v", dir, err)
			}
		}
		logs := captureSlog(t)
		if _, err := Load(context.Background(), []string{
			"--root", projects,
			"--homes-dir", homes,
			"--state-dir", state,
			"--oidc-issuer", "https://idp.example",
			"--oidc-client-id", "client",
			"--public-url", "https://chat.example",
			"--supervisor-socket", filepath.Join(base, "supervisor.sock"),
			"--multi-user",
		}); err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if strings.Contains(logs.String(), SSODevWarning) {
			t.Fatalf("multi-user mode must not log the sso-dev warning: %q", logs.String())
		}
	})
}

func TestLoadMultiUserRequiresLinux(t *testing.T) {
	clearConfigEnv(t)
	setGOOS(t, "darwin")
	_, err := Load(context.Background(), []string{"--multi-user", "--password", "x", "--root", t.TempDir()})
	if err == nil {
		t.Fatal("Load() error = nil, want linux-only error")
	}
	if !strings.Contains(strings.ToLower(err.Error()), "linux") {
		t.Fatalf("Load() error = %q, want an error naming linux", err.Error())
	}
}

func TestLoadMultiUser(t *testing.T) {
	clearConfigEnv(t)
	setGOOS(t, "linux")
	t.Setenv("TH_OIDC_CLIENT_SECRET", "secret")

	base := t.TempDir()
	projects := filepath.Join(base, "projects")
	homes := filepath.Join(base, "homes")
	state := filepath.Join(base, "state")
	for _, dir := range []string{projects, homes, state} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("creating %s: %v", dir, err)
		}
	}
	validArgs := func() []string {
		return []string{
			"--root", projects,
			"--homes-dir", homes,
			"--state-dir", state,
			"--oidc-issuer", "https://idp.example",
			"--oidc-client-id", "client",
			"--public-url", "https://chat.example",
			"--supervisor-socket", filepath.Join(base, "supervisor.sock"),
			"--multi-user",
		}
	}

	t.Run("valid configuration", func(t *testing.T) {
		cfg, err := Load(context.Background(), validArgs())
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if !cfg.MultiUser || cfg.PublicURL != "https://chat.example" || len(cfg.Warnings) != 0 {
			t.Errorf("Config = multiUser %v, publicURL %q, warnings %v", cfg.MultiUser, cfg.PublicURL, cfg.Warnings)
		}
	})

	t.Run("requires an issuer", func(t *testing.T) {
		_, err := Load(context.Background(), append(validArgs(), "--oidc-issuer", ""))
		if err == nil || !strings.Contains(err.Error(), "oidc-issuer") {
			t.Fatalf("Load() error = %v, want issuer requirement", err)
		}
	})

	t.Run("requires a public url", func(t *testing.T) {
		_, err := Load(context.Background(), append(validArgs(), "--public-url", ""))
		if err == nil || !strings.Contains(err.Error(), "public-url") {
			t.Fatalf("Load() error = %v, want public URL requirement", err)
		}
	})

	t.Run("requires a client secret", func(t *testing.T) {
		t.Setenv("TH_OIDC_CLIENT_SECRET", "")
		_, err := Load(context.Background(), validArgs())
		if err == nil || !strings.Contains(err.Error(), "client secret") {
			t.Fatalf("Load() error = %v, want client secret requirement", err)
		}
	})

	t.Run("requires an absolute supervisor socket", func(t *testing.T) {
		_, err := Load(context.Background(), append(validArgs(), "--supervisor-socket", "supervisor.sock"))
		if err == nil || !strings.Contains(err.Error(), "supervisor-socket") {
			t.Fatalf("Load() error = %v, want supervisor socket requirement", err)
		}
	})

	t.Run("requires an existing homes directory", func(t *testing.T) {
		_, err := Load(context.Background(), append(validArgs(), "--homes-dir", filepath.Join(base, "missing")))
		if err == nil || !strings.Contains(err.Error(), "homes directory") {
			t.Fatalf("Load() error = %v, want missing homes directory error", err)
		}
	})

	t.Run("root must not contain homes", func(t *testing.T) {
		_, err := Load(context.Background(), append(validArgs(), "--root", base))
		if err == nil || !strings.Contains(err.Error(), "must not overlap") {
			t.Fatalf("Load() error = %v, want overlap error", err)
		}
	})

	t.Run("homes must not contain root", func(t *testing.T) {
		_, err := Load(context.Background(), append(validArgs(), "--homes-dir", base))
		if err == nil || !strings.Contains(err.Error(), "must not overlap") {
			t.Fatalf("Load() error = %v, want overlap error", err)
		}
	})

	t.Run("root must not equal the state dir", func(t *testing.T) {
		_, err := Load(context.Background(), append(validArgs(), "--root", state))
		if err == nil || !strings.Contains(err.Error(), "state directory") {
			t.Fatalf("Load() error = %v, want state directory overlap error", err)
		}
	})

	t.Run("implicit state dir overlaps root", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("the default state directory ignores XDG_STATE_HOME on Windows")
		}
		t.Setenv("XDG_STATE_HOME", filepath.Join(projects, "xdg"))
		_, err := Load(context.Background(), append(validArgs(), "--state-dir", ""))
		if err == nil || !strings.Contains(err.Error(), "state directory") {
			t.Fatalf("Load() error = %v, want implicit state directory overlap error", err)
		}
	})
}

func TestPasswordLoginAllowed(t *testing.T) {
	tests := []struct {
		name   string
		cfg    Config
		remote string
		want   bool
	}{
		{"single-user allows any address", Config{Password: "x"}, "10.0.0.5:1234", true},
		{"multi-user allows loopback ipv4", Config{MultiUser: true}, "127.0.0.1:1234", true},
		{"multi-user allows loopback ipv6", Config{MultiUser: true}, "[::1]:1234", true},
		{"multi-user rejects remote", Config{MultiUser: true}, "10.0.0.5:1234", false},
		{"multi-user rejects an address without a port", Config{MultiUser: true}, "10.0.0.5", false},
		{"oidc-only disables password login", Config{OIDCOnly: true}, "127.0.0.1:1234", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.cfg.PasswordLoginAllowed(tt.remote); got != tt.want {
				t.Fatalf("PasswordLoginAllowed(%q) = %v, want %v", tt.remote, got, tt.want)
			}
		})
	}
}

func TestIsLoopbackHost(t *testing.T) {
	tests := []struct {
		host string
		want bool
	}{
		{"127.0.0.1", true},
		{"127.9.9.9", true},
		{"::1", true},
		{"[::1]", true},
		{"localhost", true},
		{"LOCALHOST", true},
		{"", false},
		{"0.0.0.0", false},
		{"::", false},
		{"10.0.0.5", false},
		{"chat.example", false},
	}
	for _, tt := range tests {
		if got := IsLoopbackHost(tt.host); got != tt.want {
			t.Errorf("IsLoopbackHost(%q) = %v, want %v", tt.host, got, tt.want)
		}
	}
}
