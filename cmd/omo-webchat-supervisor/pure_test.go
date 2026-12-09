package main

import (
	"archive/zip"
	"bytes"
	"errors"
	"io/fs"
	"slices"
	"strings"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

func Test_buildEngineEnv_is_exactly_the_allowlist(t *testing.T) {
	supervisorEnv := map[string]string{"PATH": "/opt/bin", "TZ": "UTC", "TH_PASSWORD": "secret", "HTTPS_PROXY": "http://p:1", "NO_PROXY": "x", "HOME": "/root"}
	got := buildEngineEnv(engineEnvSpec{
		Username: "omo-u-aaaaaaaaaa", Home: "/homes/omo-u-aaaaaaaaaa", AgentDir: "/homes/omo-u-aaaaaaaaaa/.omo/agent",
		Provided: map[string]string{"OMO_KEY": "v"}, Passthrough: []string{"HTTPS_PROXY"},
		Lookup: func(key string) (string, bool) { value, ok := supervisorEnv[key]; return value, ok },
	})
	want := []string{"HOME=/homes/omo-u-aaaaaaaaaa", "HTTPS_PROXY=http://p:1", "LANG=C.UTF-8", "LOGNAME=omo-u-aaaaaaaaaa",
		"OMO_CODING_AGENT_DIR=/homes/omo-u-aaaaaaaaaa/.omo/agent", "OMO_KEY=v", "PATH=/homes/omo-u-aaaaaaaaaa/.local/bin:/opt/bin", "SHELL=/bin/bash",
		"TMPDIR=/homes/omo-u-aaaaaaaaaa/.tmp", "TZ=UTC", "USER=omo-u-aaaaaaaaaa"}
	if !slices.Equal(got, want) {
		t.Fatalf("env = %q\nwant  %q", got, want)
	}
}

func Test_buildEngineEnv_maps_provider_placeholders_only_to_canonical_key_names(t *testing.T) {
	placeholders := []privproto.ProviderKeyPlaceholder{
		{Provider: privproto.ProviderAnthropic, Value: "omo-webchat-placeholder-0123456789abcdef0123456789abcdef"},
		{Provider: privproto.ProviderOpenAI, Value: "omo-webchat-placeholder-fedcba9876543210fedcba9876543210"},
		{Provider: privproto.ProviderGoogle, Value: "omo-webchat-placeholder-abcdef0123456789abcdef0123456789"},
		{Provider: privproto.ProviderOpenRouter, Value: "omo-webchat-placeholder-9876543210fedcba9876543210fedcba"},
	}
	got := buildEngineEnv(engineEnvSpec{
		Username: "omo-u-aaaaaaaaaa", Home: "/homes/omo-u-aaaaaaaaaa", AgentDir: "/homes/omo-u-aaaaaaaaaa/.omo/agent",
		ProviderKeyPlaceholders: placeholders,
		Lookup:                  func(string) (string, bool) { return "", false },
	})
	want := []string{
		"ANTHROPIC_API_KEY=omo-webchat-placeholder-0123456789abcdef0123456789abcdef",
		"OPENAI_API_KEY=omo-webchat-placeholder-fedcba9876543210fedcba9876543210",
		"GEMINI_API_KEY=omo-webchat-placeholder-abcdef0123456789abcdef0123456789",
		"OPENROUTER_API_KEY=omo-webchat-placeholder-9876543210fedcba9876543210fedcba",
	}
	var providerKeys []string
	for _, value := range got {
		if strings.Contains(value, "_API_KEY=") {
			providerKeys = append(providerKeys, value)
		}
	}
	slices.Sort(providerKeys)
	slices.Sort(want)
	if !slices.Equal(providerKeys, want) {
		t.Fatalf("provider key environment = %q, want only %q", providerKeys, want)
	}
}

func Test_planZip_rejects_unsafe_archives_before_writing(t *testing.T) {
	cases := map[string]func(*zip.Writer){
		"dotdot":    func(w *zip.Writer) { w.Create("skill/../../evil/SKILL.md") },
		"absolute":  func(w *zip.Writer) { w.Create("/etc/cron.d/x") },
		"backslash": func(w *zip.Writer) { w.Create(`..\evil`) },
		"unclean":   func(w *zip.Writer) { w.Create("a//b") },
		"symlink": func(w *zip.Writer) {
			header := &zip.FileHeader{Name: "link"}
			header.SetMode(fs.ModeSymlink | 0o777)
			entry, _ := w.CreateHeader(header)
			entry.Write([]byte("/etc/passwd"))
		},
		"oversize": func(w *zip.Writer) {
			entry, _ := w.CreateHeader(&zip.FileHeader{Name: "big", Method: zip.Deflate})
			entry.Write(bytes.Repeat([]byte{0}, maxZipBytes+1))
		},
	}
	for name, build := range cases {
		t.Run(name, func(t *testing.T) {
			var buf bytes.Buffer
			writer := zip.NewWriter(&buf)
			build(writer)
			writer.Close()
			reader, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := planZip(reader); !errors.Is(err, privproto.ErrRejected) {
				t.Fatalf("planZip error = %v, want rejected", err)
			}
		})
	}
}

func Test_path_confinement_helpers(t *testing.T) {
	cases := []struct {
		root, path, rel string
		ok              bool
	}{
		{"/homes", "/homes/u/x", "u/x", true},
		{"/homes", "/homes", "", false},
		{"/homes", "/homesick/x", "", false},
		{"/homes", "/etc/passwd", "", false},
	}
	for _, tc := range cases {
		if rel, ok := beneath(tc.root, tc.path); rel != tc.rel || ok != tc.ok {
			t.Errorf("beneath(%q, %q) = %q, %v", tc.root, tc.path, rel, ok)
		}
	}
	for rel, want := range map[string]bool{"u/.omo/agent/rpc": true, "u/.omo/agent/rpc/rpc.sock": true, "u/.omo/agent/sessions": false, "u/.omo/agentrpc": false} {
		if got := isEngineRPCPath(rel); got != want {
			t.Errorf("isEngineRPCPath(%q) = %v", rel, got)
		}
	}
}
