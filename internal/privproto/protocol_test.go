package privproto

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func Test_ParseRequest_accepts_a_well_formed_frame(t *testing.T) {
	req, err := ParseRequest([]byte(`{"id":"r-1","op":"ping","args":{},"timeoutMs":1500}`))
	if err != nil {
		t.Fatalf("ParseRequest() error = %v", err)
	}
	if req.ID != "r-1" || req.Op != OpPing || req.TimeoutMs != 1500 {
		t.Fatalf("ParseRequest() = %+v", req)
	}
}

func Test_ParseRequest_accepts_delete_group_operation(t *testing.T) {
	req, err := ParseRequest([]byte(`{"id":"delete-1","op":"delete-group","args":{"name":"omo-p-abcdefghij"}}`))
	if err != nil || req.Op != OpDeleteGroup {
		t.Fatalf("ParseRequest(delete-group) = %+v, %v", req, err)
	}
}

func Test_DecodeArgs_accepts_clone_project_as_over_https_and_ssh(t *testing.T) {
	req, err := ParseRequest([]byte(`{"id":"c-1","op":"clone-project-as","args":{"username":"omo-u-abcdefghij","url":"git@github.com:org/r.git","dst":"/projects/app"}}`))
	if err != nil || req.Op != OpCloneProjectAs {
		t.Fatalf("ParseRequest(clone-project-as) = %+v, %v", req, err)
	}
	if _, err := DecodeArgs[CloneProjectAsArgs](req.Args); err != nil {
		t.Fatalf("DecodeArgs(ssh) = %v", err)
	}
	if _, err := DecodeArgs[CloneProjectAsArgs](raw(`{"username":"omo-u-abcdefghij","url":"https://example.com/r.git","dst":"/projects/app"}`)); err != nil {
		t.Fatalf("DecodeArgs(https) = %v", err)
	}
}

func Test_ParseRequest_rejects_malformed_frames(t *testing.T) {
	cases := map[string]string{
		"not json":         `{"id":`,
		"unknown field":    `{"id":"a","op":"ping","args":{},"extra":1}`,
		"trailing data":    `{"id":"a","op":"ping","args":{}} {}`,
		"missing id":       `{"op":"ping","args":{}}`,
		"bad id chars":     `{"id":"a b","op":"ping","args":{}}`,
		"long id":          `{"id":"` + strings.Repeat("a", 65) + `","op":"ping","args":{}}`,
		"unknown op":       `{"id":"a","op":"run-shell","args":{}}`,
		"missing args":     `{"id":"a","op":"ping"}`,
		"args not object":  `{"id":"a","op":"ping","args":"rm -rf /"}`,
		"negative timeout": `{"id":"a","op":"ping","args":{},"timeoutMs":-1}`,
		"huge timeout":     `{"id":"a","op":"ping","args":{},"timeoutMs":999999999999}`,
	}
	for name, line := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := ParseRequest([]byte(line)); !errors.Is(err, ErrMalformed) {
				t.Fatalf("ParseRequest(%s) error = %v, want ErrMalformed", line, err)
			}
		})
	}
}

func Test_DecodeArgs_rejects_unknown_fields_and_invalid_values(t *testing.T) {
	cases := []struct {
		name string
		run  func() error
	}{
		{"unknown field", func() error { _, err := DecodeArgs[UserArgs](raw(`{"username":"omo-u-abcdefghij","x":1}`)); return err }},
		{"bad username", func() error { _, err := DecodeArgs[UserArgs](raw(`{"username":"root"}`)); return err }},
		{"uppercase username", func() error { _, err := DecodeArgs[UserArgs](raw(`{"username":"omo-u-ABCDEFGHIJ"}`)); return err }},
		{"bad group", func() error { _, err := DecodeArgs[EnsureGroupArgs](raw(`{"name":"wheel","gid":20001}`)); return err }},
		{"zero gid", func() error {
			_, err := DecodeArgs[EnsureGroupArgs](raw(`{"name":"omo-p-abcdefghij","gid":0}`))
			return err
		}},
		{"bad group deletion", func() error {
			_, err := DecodeArgs[DeleteGroupArgs](raw(`{"name":"wheel"}`))
			return err
		}},
		{"relative home", func() error {
			_, err := DecodeArgs[EnsureUserArgs](raw(`{"username":"omo-u-abcdefghij","uid":20001,"gid":20001,"home":"homes/x"}`))
			return err
		}},
		{"unclean path", func() error {
			_, err := DecodeArgs[ReadFileAsArgs](raw(`{"username":"omo-u-abcdefghij","path":"/homes/omo-u-abcdefghij/../omo-u-zzzzzzzzzz/x"}`))
			return err
		}},
		{"nul in path", func() error {
			_, err := DecodeArgs[ReadFileAsArgs](raw(`{"username":"omo-u-abcdefghij","path":"/homes/a\u0000b"}`))
			return err
		}},
		{"setuid mode", func() error {
			_, err := DecodeArgs[WriteFileAsArgs](raw(`{"username":"omo-u-abcdefghij","path":"/h/x","contentBase64":"","mode":2541}`))
			return err
		}},
		{"bad base64", func() error {
			_, err := DecodeArgs[WriteFileAsArgs](raw(`{"username":"omo-u-abcdefghij","path":"/h/x","contentBase64":"%%%","mode":420}`))
			return err
		}},
		{"non-https clone", func() error {
			_, err := DecodeArgs[CloneAsArgs](raw(`{"username":"omo-u-abcdefghij","url":"ext::sh -c id","dst":"/h/x"}`))
			return err
		}},
		{"http clone", func() error {
			_, err := DecodeArgs[CloneAsArgs](raw(`{"username":"omo-u-abcdefghij","url":"http://example.com/r.git","dst":"/h/x"}`))
			return err
		}},
		{"clone userinfo", func() error {
			_, err := DecodeArgs[CloneAsArgs](raw(`{"username":"omo-u-abcdefghij","url":"https://tok@example.com/r.git","dst":"/h/x"}`))
			return err
		}},
		{"project clone ext transport", func() error {
			_, err := DecodeArgs[CloneProjectAsArgs](raw(`{"username":"omo-u-abcdefghij","url":"ext::sh -c id","dst":"/p/x"}`))
			return err
		}},
		{"project clone userinfo", func() error {
			_, err := DecodeArgs[CloneProjectAsArgs](raw(`{"username":"omo-u-abcdefghij","url":"https://tok@example.com/r.git","dst":"/p/x"}`))
			return err
		}},
		{"project clone unclean dst", func() error {
			_, err := DecodeArgs[CloneProjectAsArgs](raw(`{"username":"omo-u-abcdefghij","url":"https://example.com/r.git","dst":"/p/x/../y"}`))
			return err
		}},
		{"project clone bad username", func() error {
			_, err := DecodeArgs[CloneProjectAsArgs](raw(`{"username":"root","url":"https://example.com/r.git","dst":"/p/x"}`))
			return err
		}},
		{"zip both sources", func() error {
			_, err := DecodeArgs[ExtractZipAsArgs](raw(`{"username":"omo-u-abcdefghij","zipBase64":"UEs=","srcPath":"/s/uploads/a.zip","dst":"/h/x"}`))
			return err
		}},
		{"zip no source", func() error {
			_, err := DecodeArgs[ExtractZipAsArgs](raw(`{"username":"omo-u-abcdefghij","dst":"/h/x"}`))
			return err
		}},
		{"acl bad perms", func() error {
			_, err := DecodeArgs[ApplyACLArgs](raw(`{"path":"/r/p","entries":[{"kind":"user","perms":"rwz"},{"kind":"group","perms":"r-x"},{"kind":"other","perms":"---"}]}`))
			return err
		}},
		{"acl missing other", func() error {
			_, err := DecodeArgs[ApplyACLArgs](raw(`{"path":"/r/p","entries":[{"kind":"user","perms":"rwx"},{"kind":"group","perms":"r-x"}]}`))
			return err
		}},
		{"acl named without mask", func() error {
			_, err := DecodeArgs[ApplyACLArgs](raw(`{"path":"/r/p","entries":[{"kind":"user","perms":"rwx"},{"kind":"group","perms":"r-x"},{"kind":"other","perms":"---"},{"kind":"group","id":20001,"perms":"rwx"}]}`))
			return err
		}},
		{"acl duplicate", func() error {
			_, err := DecodeArgs[ApplyACLArgs](raw(`{"path":"/r/p","entries":[{"kind":"user","perms":"rwx"},{"kind":"user","perms":"r-x"},{"kind":"group","perms":"r-x"},{"kind":"other","perms":"---"}]}`))
			return err
		}},
		{"acl id on mask", func() error {
			_, err := DecodeArgs[ApplyACLArgs](raw(`{"path":"/r/p","entries":[{"kind":"user","perms":"rwx"},{"kind":"group","perms":"r-x"},{"kind":"other","perms":"---"},{"kind":"mask","id":3,"perms":"rwx"}]}`))
			return err
		}},
		{"bad engine id", func() error { _, err := DecodeArgs[EngineArgs](raw(`{"engineId":"../x"}`)); return err }},
		{"duplicate member", func() error {
			_, err := DecodeArgs[SetGroupMembersArgs](raw(`{"group":"omo-p-abcdefghij","usernames":["omo-u-abcdefghij","omo-u-abcdefghij"]}`))
			return err
		}},
		{"negative maxBytes", func() error {
			_, err := DecodeArgs[ReadFileAsArgs](raw(`{"username":"omo-u-abcdefghij","path":"/h/x","maxBytes":-5}`))
			return err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.run(); !errors.Is(err, ErrRejected) {
				t.Fatalf("error = %v, want ErrRejected", err)
			}
		})
	}
}

func Test_DecodeArgs_accepts_valid_acl_and_engine_requests(t *testing.T) {
	acl, err := DecodeArgs[ApplyACLArgs](raw(`{"path":"/r/p","entries":[{"kind":"user","perms":"rwx"},{"kind":"group","perms":"r-x"},{"kind":"other","perms":"---"},{"kind":"group","id":20001,"perms":"rwx"},{"kind":"mask","perms":"rwx"}],"default":true,"recursive":true}`))
	if err != nil || len(acl.Entries) != 5 || !acl.Default || !acl.Recursive {
		t.Fatalf("DecodeArgs(ApplyACLArgs) = %+v, %v", acl, err)
	}
	spawn, err := DecodeArgs[SpawnEngineArgs](raw(`{"username":"omo-u-abcdefghij","agentDir":"/homes/omo-u-abcdefghij/.omo/agent","env":{"OMO_X":"1"}}`))
	if err != nil || spawn.Env["OMO_X"] != "1" {
		t.Fatalf("DecodeArgs(SpawnEngineArgs) = %+v, %v", spawn, err)
	}
}

func Test_DecodeArgs_accepts_provider_key_placeholders_and_rejects_invalid_values(t *testing.T) {
	valid := raw(`{"username":"omo-u-abcdefghij","agentDir":"/homes/omo-u-abcdefghij/.omo/agent","providerKeyPlaceholders":[{"provider":"anthropic","value":"omo-webchat-placeholder-0123456789abcdef0123456789abcdef"},{"provider":"openai","value":"omo-webchat-placeholder-fedcba9876543210fedcba9876543210"},{"provider":"google","value":"omo-webchat-placeholder-abcdef0123456789abcdef0123456789"},{"provider":"openrouter","value":"omo-webchat-placeholder-9876543210fedcba9876543210fedcba"}]}`)
	spawn, err := DecodeArgs[SpawnEngineArgs](valid)
	if err != nil || len(spawn.ProviderKeyPlaceholders) != 4 {
		t.Fatalf("DecodeArgs(SpawnEngineArgs) = %+v, %v", spawn, err)
	}

	cases := map[string]json.RawMessage{
		"unknown provider":      raw(`{"username":"omo-u-abcdefghij","agentDir":"/homes/omo-u-abcdefghij/.omo/agent","providerKeyPlaceholders":[{"provider":"unknown","value":"omo-webchat-placeholder-0123456789abcdef0123456789abcdef"}]}`),
		"malformed placeholder": raw(`{"username":"omo-u-abcdefghij","agentDir":"/homes/omo-u-abcdefghij/.omo/agent","providerKeyPlaceholders":[{"provider":"anthropic","value":"omo-webchat-placeholder-short"}]}`),
		"real key-like value":   raw(`{"username":"omo-u-abcdefghij","agentDir":"/homes/omo-u-abcdefghij/.omo/agent","providerKeyPlaceholders":[{"provider":"anthropic","value":"sk-ant-api03-0123456789abcdef"}]}`),
		"duplicate provider":    raw(`{"username":"omo-u-abcdefghij","agentDir":"/homes/omo-u-abcdefghij/.omo/agent","providerKeyPlaceholders":[{"provider":"anthropic","value":"omo-webchat-placeholder-0123456789abcdef0123456789abcdef"},{"provider":"anthropic","value":"omo-webchat-placeholder-fedcba9876543210fedcba9876543210"}]}`),
		"arbitrary env name":    raw(`{"username":"omo-u-abcdefghij","agentDir":"/homes/omo-u-abcdefghij/.omo/agent","env":{"OPENAI_API_KEY":"omo-webchat-placeholder-0123456789abcdef0123456789abcdef"}}`),
	}
	for name, args := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := DecodeArgs[SpawnEngineArgs](args); !errors.Is(err, ErrRejected) {
				t.Fatalf("DecodeArgs(SpawnEngineArgs) error = %v, want ErrRejected", err)
			}
		})
	}
}

func Test_DecodeArgs_validates_restart_provider_key_placeholders(t *testing.T) {
	valid := raw(`{"engineId":"0123456789abcdef0123456789abcdef","providerKeyPlaceholders":[{"provider":"anthropic","value":"omo-webchat-placeholder-0123456789abcdef0123456789abcdef"}]}`)
	args, err := DecodeArgs[EngineArgs](valid)
	if err != nil || len(args.ProviderKeyPlaceholders) != 1 {
		t.Fatalf("DecodeArgs(EngineArgs) = %+v, %v", args, err)
	}

	cases := map[string]json.RawMessage{
		"unknown provider":      raw(`{"engineId":"0123456789abcdef0123456789abcdef","providerKeyPlaceholders":[{"provider":"custom","value":"omo-webchat-placeholder-0123456789abcdef0123456789abcdef"}]}`),
		"malformed placeholder": raw(`{"engineId":"0123456789abcdef0123456789abcdef","providerKeyPlaceholders":[{"provider":"anthropic","value":"omo-webchat-placeholder-short"}]}`),
		"real key-like value":   raw(`{"engineId":"0123456789abcdef0123456789abcdef","providerKeyPlaceholders":[{"provider":"anthropic","value":"sk-ant-api03-0123456789abcdef"}]}`),
		"arbitrary environment": raw(`{"engineId":"0123456789abcdef0123456789abcdef","env":{"LD_PRELOAD":"/tmp/injected.so"}}`),
	}
	for name, encoded := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := DecodeArgs[EngineArgs](encoded); !errors.Is(err, ErrRejected) {
				t.Fatalf("DecodeArgs(EngineArgs) error = %v, want ErrRejected", err)
			}
		})
	}
}

func Test_ProviderID_KeyEnvironmentName_returns_only_canonical_names(t *testing.T) {
	cases := []struct {
		provider ProviderID
		want     string
		found    bool
	}{
		{ProviderAnthropic, "ANTHROPIC_API_KEY", true},
		{ProviderOpenAI, "OPENAI_API_KEY", true},
		{ProviderGoogle, "GEMINI_API_KEY", true},
		{ProviderOpenRouter, "OPENROUTER_API_KEY", true},
		{ProviderID("custom"), "", false},
	}
	for _, tc := range cases {
		t.Run(string(tc.provider), func(t *testing.T) {
			got, found := tc.provider.KeyEnvironmentName()
			if got != tc.want || found != tc.found {
				t.Fatalf("KeyEnvironmentName() = %q, %v; want %q, %v", got, found, tc.want, tc.found)
			}
		})
	}
}

func Test_Event_round_trips_engine_exit(t *testing.T) {
	event, err := NewEvent(EventEngineExited, EngineExited{EngineID: strings.Repeat("a", 32), Username: "omo-u-abcdefghij", Status: ExitStatus{Code: -1, Signal: "killed"}})
	if err != nil {
		t.Fatalf("NewEvent() error = %v", err)
	}
	var decoded EngineExited
	if err := json.Unmarshal(event.Data, &decoded); err != nil || decoded.Status.Signal != "killed" {
		t.Fatalf("decoded = %+v, %v", decoded, err)
	}
}

func raw(s string) json.RawMessage { return json.RawMessage(s) }

func Test_ValidateCloneURL_accepts_https_and_ssh_forms_only(t *testing.T) {
	for _, accepted := range []string{
		"https://github.com/org/repo.git",
		"ssh://git@github.com/org/repo.git",
		"ssh://git@gitea.example.com:2222/org/repo.git",
		"git@github.com:org/repo.git",
		"git@gitlab.example.com:group/sub/repo",
	} {
		if err := ValidateCloneURL(accepted); err != nil {
			t.Errorf("ValidateCloneURL(%q) = %v, want accepted", accepted, err)
		}
	}
	for _, rejected := range []string{
		"",
		"http://example.com/r.git",
		"https://tok@example.com/r.git",
		"ext::sh -c id",
		"file:///etc",
		"ssh://git:secret@github.com/org/repo.git",
		"ssh://-oProxyCommand=id/repo",
		"git@-oProxyCommand=id:repo",
		"git@github.com:-upload-pack=id",
		"git@github.com:org/repo.git --upload-pack=id",
		"-o@github.com:org/repo.git",
		"github.com:org/repo.git",
		"ssh://github.com/",
	} {
		if err := ValidateCloneURL(rejected); err == nil {
			t.Errorf("ValidateCloneURL(%q) accepted, want rejected", rejected)
		}
	}
}

func Test_DecodeArgs_confines_copy_file_execute_bits_to_local_bin(t *testing.T) {
	const prefix = `{"username":"omo-u-abcdefghij","src":"/s/uploads/tool-1","dst":`
	accepted := map[string]string{
		"default mode":       prefix + `"/h/omo-u-abcdefghij/.omo/x"}`,
		"plain mode":         prefix + `"/h/omo-u-abcdefghij/notes","mode":416}`,
		"exec in local bin":  prefix + `"/h/omo-u-abcdefghij/.local/bin/rg","mode":493}`,
		"plain in local bin": prefix + `"/h/omo-u-abcdefghij/.local/bin/rg","mode":420}`,
	}
	for name, line := range accepted {
		if _, err := DecodeArgs[CopyFileAsArgs](raw(line)); err != nil {
			t.Fatalf("%s: DecodeArgs() error = %v", name, err)
		}
	}
	rejected := map[string]string{
		"exec outside bin":   prefix + `"/h/omo-u-abcdefghij/run.sh","mode":493}`,
		"exec in bin subdir": prefix + `"/h/omo-u-abcdefghij/.local/bin/sub/rg","mode":493}`,
		"exec in other bin":  prefix + `"/h/omo-u-abcdefghij/bin/rg","mode":448}`,
		"setuid":             prefix + `"/h/omo-u-abcdefghij/.local/bin/rg","mode":2541}`,
	}
	for name, line := range rejected {
		if _, err := DecodeArgs[CopyFileAsArgs](raw(line)); !errors.Is(err, ErrRejected) {
			t.Fatalf("%s: DecodeArgs() error = %v, want ErrRejected", name, err)
		}
	}
}
