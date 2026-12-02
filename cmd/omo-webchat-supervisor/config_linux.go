//go:build linux

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"syscall"
)

const defaultConfigPath = "/etc/omo-webchat/supervisor.json"

// Config is /etc/omo-webchat/supervisor.json.
type Config struct {
	SocketPath     string   `json:"socketPath"`
	ServerUser     string   `json:"serverUser"`
	HomesDir       string   `json:"homesDir"`
	RootDir        string   `json:"rootDir"`
	StateDir       string   `json:"stateDir"`
	LegacyAgentDir string   `json:"legacyAgentDir"`
	UIDMin         int      `json:"uidMin"`
	UIDMax         int      `json:"uidMax"`
	OmoBinary      string   `json:"omoBinary"`
	EnvPassthrough []string `json:"envPassthrough"`
}

var allowedPassthrough = []string{"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy"}

// loadConfig reads a root-owned, regular, non-group/other-writable config.
func loadConfig(path string) (Config, error) {
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return Config{}, fmt.Errorf("open config: %w", err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return Config{}, fmt.Errorf("stat config: %w", err)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	switch {
	case !info.Mode().IsRegular():
		return Config{}, errors.New("config must be a regular file")
	case !ok || stat.Uid != 0:
		return Config{}, errors.New("config must be owned by root")
	case info.Mode().Perm()&0o022 != 0:
		return Config{}, errors.New("config must not be group- or other-writable")
	}
	data, err := io.ReadAll(io.LimitReader(file, 1<<20))
	if err != nil {
		return Config{}, fmt.Errorf("read config: %w", err)
	}
	return parseConfig(data)
}

func parseConfig(data []byte) (Config, error) {
	var cfg Config
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&cfg); err != nil {
		return Config{}, fmt.Errorf("decode config: %w", err)
	}
	if decoder.More() {
		return Config{}, errors.New("decode config: trailing data")
	}
	return cfg, cfg.validate()
}

func (c Config) validate() error {
	paths := map[string]string{"socketPath": c.SocketPath, "homesDir": c.HomesDir, "rootDir": c.RootDir, "stateDir": c.StateDir, "omoBinary": c.OmoBinary}
	if c.LegacyAgentDir != "" {
		paths["legacyAgentDir"] = c.LegacyAgentDir
	}
	for name, path := range paths {
		if path == "" || !filepath.IsAbs(path) || filepath.Clean(path) != path || path == "/" {
			return fmt.Errorf("config %s must be an absolute clean path", name)
		}
	}
	if c.ServerUser == "" || c.ServerUser == "root" {
		return errors.New("config serverUser must name a non-root account")
	}
	if c.UIDMin < 1000 || c.UIDMax < c.UIDMin || c.UIDMax > 1<<31-1 {
		return errors.New("config uidMin/uidMax must satisfy 1000 <= uidMin <= uidMax")
	}
	for _, name := range c.EnvPassthrough {
		if !slices.Contains(allowedPassthrough, name) {
			return fmt.Errorf("config envPassthrough %q is not a proxy variable", name)
		}
	}
	return nil
}

// serverIdentity resolves the server account: its uid is the only peer
// accepted on the socket and its primary gid owns the socket.
func serverIdentity(name string) (uid, gid int, err error) {
	account, err := user.Lookup(name)
	if err != nil {
		return 0, 0, fmt.Errorf("look up server user: %w", err)
	}
	uid, err = strconv.Atoi(account.Uid)
	if err != nil {
		return 0, 0, fmt.Errorf("server user uid: %w", err)
	}
	gid, err = strconv.Atoi(account.Gid)
	if err != nil {
		return 0, 0, fmt.Errorf("server user gid: %w", err)
	}
	if uid == 0 {
		return 0, 0, errors.New("server user must not be root")
	}
	return uid, gid, nil
}
