package main

import (
	"slices"
	"strings"
	"testing"
)

func TestCloneCommandAllowsOnlyHTTPSAndSSHWithoutHooksOrPrompts(t *testing.T) {
	argv, env := cloneCommand("/usr/bin/git", "/home/omo/omo-u-aaaaaaaaaa", "git@github.com:org/repo.git", "repo", true)

	separator := slices.Index(argv, "--")
	if separator < 0 || argv[separator+1] != "git@github.com:org/repo.git" || argv[len(argv)-1] != "repo" {
		t.Fatalf("clone argv must end with -- <url> <dir>: %q", argv)
	}
	for _, setting := range []string{"core.hooksPath=/dev/null", "protocol.allow=never", "protocol.https.allow=always", "protocol.ssh.allow=always"} {
		index := slices.Index(argv, setting)
		if index < 1 || argv[index-1] != "-c" || index > separator {
			t.Fatalf("clone argv lacks -c %s before the url: %q", setting, argv)
		}
	}
	want := map[string]string{
		"HOME": "/home/omo/omo-u-aaaaaaaaaa", "GIT_ALLOW_PROTOCOL": "https:ssh", "GIT_TERMINAL_PROMPT": "0",
		"GIT_CONFIG_NOSYSTEM": "1", "GIT_CONFIG_GLOBAL": "/dev/null",
	}
	got := map[string]string{}
	for _, entry := range env {
		key, value, _ := strings.Cut(entry, "=")
		got[key] = value
	}
	for key, value := range want {
		if got[key] != value {
			t.Fatalf("clone env %s = %q, want %q (env %q)", key, got[key], value, env)
		}
	}
	if ssh := got["GIT_SSH_COMMAND"]; !strings.Contains(ssh, "BatchMode=yes") || !strings.Contains(ssh, "StrictHostKeyChecking=accept-new") {
		t.Fatalf("clone ssh command = %q, want non-interactive accept-new", ssh)
	}
}

func TestCloneCommandKeepsFullHistoryOnlyForProjectClones(t *testing.T) {
	shallow, shallowEnv := cloneCommand("/usr/bin/git", "/home/omo/u", "https://example.com/r.git", ".", true)
	full, fullEnv := cloneCommand("/usr/bin/git", "/home/omo/u", "https://example.com/r.git", ".", false)
	if !slices.Contains(shallow, "--depth") {
		t.Fatalf("shallow clone argv lacks --depth: %q", shallow)
	}
	if slices.Contains(full, "--depth") || full[len(full)-1] != "." || full[len(full)-2] != "https://example.com/r.git" {
		t.Fatalf("project clone argv = %q, want full history into .", full)
	}
	if !slices.Equal(shallowEnv, fullEnv) {
		t.Fatalf("project clone env = %q, want %q", fullEnv, shallowEnv)
	}
	unshallowed := slices.DeleteFunc(slices.Clone(shallow), func(arg string) bool { return arg == "--depth" || arg == "1" })
	if !slices.Equal(unshallowed, full) {
		t.Fatalf("project clone hardening differs:\n%q\n%q", full, shallow)
	}
}
