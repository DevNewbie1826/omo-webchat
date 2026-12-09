package main

import (
	"path"
	"slices"
	"strings"

	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

// engineEnvSpec is everything an engine environment is built from; provided
// keys were already validated at the protocol boundary (OMO_*/SENPI_* only).
type engineEnvSpec struct {
	Username                string
	Home                    string
	AgentDir                string
	Provided                map[string]string
	ProviderKeyPlaceholders []privproto.ProviderKeyPlaceholder
	Passthrough             []string
	Lookup                  func(string) (string, bool)
}

const defaultEnginePath = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"

// buildEngineEnv returns the complete engine environment: the fixed
// allowlist, the agent dir, configured proxy passthrough, and provided keys.
// Nothing else from the supervisor's environment (TH_* included) leaks in.
func buildEngineEnv(spec engineEnvSpec) []string {
	env := map[string]string{
		"HOME": spec.Home, "USER": spec.Username, "LOGNAME": spec.Username, "SHELL": "/bin/bash",
		"PATH": defaultEnginePath, "LANG": "C.UTF-8", "OMO_CODING_AGENT_DIR": spec.AgentDir,
		"TMPDIR": path.Join(spec.Home, ".tmp"),
	}
	for _, key := range []string{"LANG", "PATH", "TZ"} {
		if value, ok := spec.Lookup(key); ok && value != "" {
			env[key] = value
		}
	}
	env["PATH"] = path.Join(spec.Home, ".local", "bin") + ":" + env["PATH"]
	for _, key := range spec.Passthrough {
		if value, ok := spec.Lookup(key); ok {
			env[key] = value
		}
	}
	for key, value := range spec.Provided {
		env[key] = value
	}
	for _, placeholder := range spec.ProviderKeyPlaceholders {
		if name, ok := placeholder.Provider.KeyEnvironmentName(); ok {
			env[name] = placeholder.Value
		}
	}
	out := make([]string, 0, len(env))
	for key, value := range env {
		out = append(out, key+"="+value)
	}
	slices.Sort(out)
	return out
}

// engineArgv is the fixed omo invocation; nothing in it comes from a request
// beyond the validated agent dir.
func engineArgv(omoBinary, agentDir string) []string {
	return []string{omoBinary, "--mode", "rpc", "--multi-session", "--listen", "unix://" + strings.TrimSuffix(agentDir, "/") + "/rpc/rpc.sock"}
}
