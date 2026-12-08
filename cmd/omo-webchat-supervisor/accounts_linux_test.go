//go:build linux

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

func decode(t *testing.T, raw json.RawMessage, target any) {
	t.Helper()
	if err := json.Unmarshal(raw, target); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
}

func Test_account_ops_build_the_exact_argv_plan(t *testing.T) {
	const newUser = "omo-u-nnnnnnnnnn"
	cases := []struct {
		name string
		op   privproto.Op
		args func(fx *fixture) any
		want []string
	}{
		{"ensure-group", privproto.OpEnsureGroup, func(*fixture) any { return privproto.EnsureGroupArgs{Name: "omo-p-pppppppppp", GID: 21000} },
			[]string{"/usr/sbin/groupadd", "-g", "21000", "omo-p-pppppppppp"}},
		{"delete-group", privproto.OpDeleteGroup, func(fx *fixture) any {
			fx.accounts.mu.Lock()
			fx.accounts.groups["omo-p-pppppppppp"] = 21000
			fx.accounts.mu.Unlock()
			return privproto.DeleteGroupArgs{Name: "omo-p-pppppppppp"}
		}, []string{"/usr/sbin/groupdel", "omo-p-pppppppppp"}},
		{"ensure-user", privproto.OpEnsureUser, func(fx *fixture) any {
			fx.accounts.mu.Lock()
			fx.accounts.groups[newUser] = 21001
			fx.accounts.mu.Unlock()
			return privproto.EnsureUserArgs{Username: newUser, UID: 21001, GID: 21001, Home: filepath.Join(fx.homes, newUser)}
		}, nil},
		{"lock-user", privproto.OpLockUser, func(*fixture) any { return privproto.UserArgs{Username: alice} },
			[]string{"/usr/sbin/usermod", "--expiredate", "1", alice}},
		{"unlock-user", privproto.OpUnlockUser, func(*fixture) any { return privproto.UserArgs{Username: alice} },
			[]string{"/usr/sbin/usermod", "--expiredate", "", alice}},
		{"delete-user", privproto.OpDeleteUser, func(*fixture) any { return privproto.DeleteUserArgs{Username: alice} },
			[]string{"/usr/sbin/userdel", alice}},
		{"set-group-members", privproto.OpSetGroupMembers, func(fx *fixture) any {
			fx.accounts.mu.Lock()
			fx.accounts.groups["omo-p-pppppppppp"] = 21000
			fx.accounts.mu.Unlock()
			return privproto.SetGroupMembersArgs{Group: "omo-p-pppppppppp", Usernames: []string{alice, bob}}
		}, []string{"/usr/bin/gpasswd", "-M", alice + "," + bob, "omo-p-pppppppppp"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx := newFixture(t)
			args := tc.args(fx)
			if tc.op == privproto.OpEnsureUser {
				requireRoot(t)
				home := filepath.Join(fx.homes, newUser)
				tc.want = []string{"/usr/sbin/useradd", "-M", "-s", "/bin/bash", "-u", "21001", "-g", "21001", "-d", home, newUser}
				fx.ok(t, tc.op, args)
				info, err := os.Stat(home)
				if err != nil || info.Mode().Perm() != 0o700 || !info.IsDir() {
					t.Fatalf("home = %v, %v; want a 0700 directory", info, err)
				}
				if uid := ownerUID(t, home); uid != 21001 {
					t.Fatalf("home owner = %d, want 21001", uid)
				}
				tmp := filepath.Join(home, ".tmp")
				info, err = os.Stat(tmp)
				if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
					t.Fatalf("engine temp dir = %v, %v; want a 0700 directory", info, err)
				}
				if uid := ownerUID(t, tmp); uid != 21001 {
					t.Fatalf("engine temp dir owner = %d, want 21001", uid)
				}
			} else {
				fx.ok(t, tc.op, args)
			}
			commands := fx.runner.recorded()
			if len(commands) != 1 || !slices.Equal(append([]string{commands[0].Path}, commands[0].Args...), tc.want) {
				t.Fatalf("commands = %+v, want %q", commands, tc.want)
			}
		})
	}
}

func Test_delete_group_succeeds_when_the_managed_group_is_already_absent(t *testing.T) {
	fx := newFixture(t)
	fx.ok(t, privproto.OpDeleteGroup, privproto.DeleteGroupArgs{Name: "omo-p-pppppppppp"})
	if commands := fx.runner.recorded(); len(commands) != 0 {
		t.Fatalf("commands for an absent group = %+v, want none", commands)
	}
}

func Test_account_ops_reject_collisions_and_unmanaged_accounts_without_commands(t *testing.T) {
	fx := newFixture(t)
	fx.accounts.mu.Lock()
	fx.accounts.users["omo-u-ssssssssss"] = account{Name: "omo-u-ssssssssss", UID: 999, GID: 999}
	fx.accounts.groups["omo-p-pppppppppp"] = 21000
	fx.accounts.groups["omo-t-tttttttttt"] = 100
	fx.accounts.mu.Unlock()
	cases := map[string]struct {
		op   privproto.Op
		args any
	}{
		"group gid out of range":       {privproto.OpEnsureGroup, privproto.EnsureGroupArgs{Name: "omo-p-qqqqqqqqqq", GID: 500}},
		"group exists with other gid":  {privproto.OpEnsureGroup, privproto.EnsureGroupArgs{Name: "omo-p-pppppppppp", GID: 21005}},
		"gid owned by other group":     {privproto.OpEnsureGroup, privproto.EnsureGroupArgs{Name: "omo-p-qqqqqqqqqq", GID: 21000}},
		"user exists with other uid":   {privproto.OpEnsureUser, privproto.EnsureUserArgs{Username: alice, UID: 20009, GID: 20009, Home: filepath.Join(fx.homes, alice)}},
		"uid owned by another user":    {privproto.OpEnsureUser, privproto.EnsureUserArgs{Username: "omo-u-nnnnnnnnnn", UID: 20001, GID: 20001, Home: filepath.Join(fx.homes, "omo-u-nnnnnnnnnn")}},
		"home outside homesDir":        {privproto.OpEnsureUser, privproto.EnsureUserArgs{Username: "omo-u-nnnnnnnnnn", UID: 21001, GID: 21001, Home: "/root"}},
		"primary group missing":        {privproto.OpEnsureUser, privproto.EnsureUserArgs{Username: "omo-u-nnnnnnnnnn", UID: 21001, GID: 21001, Home: filepath.Join(fx.homes, "omo-u-nnnnnnnnnn")}},
		"gid owned by another group":   {privproto.OpEnsureUser, privproto.EnsureUserArgs{Username: "omo-u-nnnnnnnnnn", UID: 21001, GID: 21000, Home: filepath.Join(fx.homes, "omo-u-nnnnnnnnnn")}},
		"uid below range":              {privproto.OpEnsureUser, privproto.EnsureUserArgs{Username: "omo-u-nnnnnnnnnn", UID: 0 + 1, GID: 21001, Home: filepath.Join(fx.homes, "omo-u-nnnnnnnnnn")}},
		"lock unknown user":            {privproto.OpLockUser, privproto.UserArgs{Username: "omo-u-zzzzzzzzzz"}},
		"delete system-range user":     {privproto.OpDeleteUser, privproto.DeleteUserArgs{Username: "omo-u-ssssssssss", RemoveHome: true}},
		"members of unmanaged group":   {privproto.OpSetGroupMembers, privproto.SetGroupMembersArgs{Group: "omo-t-tttttttttt", Usernames: []string{alice}}},
		"members include unknown user": {privproto.OpSetGroupMembers, privproto.SetGroupMembersArgs{Group: "omo-p-pppppppppp", Usernames: []string{"omo-u-zzzzzzzzzz"}}},
		"kill system-range user":       {privproto.OpKillUserProcesses, privproto.UserArgs{Username: "omo-u-ssssssssss"}},
		"bad username":                 {privproto.OpLockUser, map[string]string{"username": "root"}},
		"unknown field":                {privproto.OpLockUser, map[string]string{"username": alice, "shell": "/bin/sh"}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, rpcErr := fx.call(t, tc.op, tc.args)
			mustCode(t, rpcErr, privproto.CodeRejected)
		})
	}
	if commands := fx.runner.recorded(); len(commands) != 0 {
		t.Fatalf("rejected requests executed commands: %+v", commands)
	}
}

func Test_deleteUser_removeHome_never_follows_symlinks_out_of_the_home(t *testing.T) {
	requireRoot(t)
	fx := newFixture(t)
	home := fx.makeHome(t, victim)
	keep := filepath.Join(fx.outside, "keep")
	os.MkdirAll(keep, 0o755)
	os.WriteFile(filepath.Join(keep, "precious"), []byte("x"), 0o644)
	os.Symlink(keep, filepath.Join(home, "link-to-outside"))
	os.MkdirAll(filepath.Join(home, "a", "b"), 0o755)
	os.WriteFile(filepath.Join(home, "a", "b", "c"), nil, 0o644)
	fx.ok(t, privproto.OpDeleteUser, privproto.DeleteUserArgs{Username: victim, RemoveHome: true})
	if _, err := os.Lstat(home); !os.IsNotExist(err) {
		t.Fatalf("home still exists: %v", err)
	}
	if _, err := os.Stat(filepath.Join(keep, "precious")); err != nil {
		t.Fatalf("removal followed a symlink out of the home: %v", err)
	}
}

func Test_ensureHome_rejects_symlinked_engine_temp_dir(t *testing.T) {
	requireRoot(t)
	fx := newFixture(t)
	home := fx.makeHome(t, victim)
	if err := os.Symlink(fx.outside, filepath.Join(home, ".tmp")); err != nil {
		t.Fatal(err)
	}

	err := fx.server.ensureHome(victim, 20002, 20002)
	if err == nil {
		t.Fatal("ensureHome accepted a symlinked engine temp directory")
	}
	if uid := ownerUID(t, fx.outside); uid == 20002 {
		t.Fatalf("ensureHome changed the symlink target owner to uid %d", uid)
	}
}

func ownerUID(t *testing.T, path string) int {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return int(info.Sys().(*syscall.Stat_t).Uid)
}
