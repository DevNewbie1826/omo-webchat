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
