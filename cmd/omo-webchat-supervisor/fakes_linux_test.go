//go:build linux

package main

import (
	"context"
	"fmt"
	"sync"

	"golang.org/x/sys/unix"
)

// fakeAccounts is an in-memory account database.
type fakeAccounts struct {
	mu     sync.Mutex
	users  map[string]account
	groups map[string]int
}

func newFakeAccounts() *fakeAccounts {
	return &fakeAccounts{users: map[string]account{}, groups: map[string]int{}}
}

func (f *fakeAccounts) addUser(name string, uid int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.users[name] = account{Name: name, UID: uid, GID: uid}
	f.groups[name] = uid
}

func (f *fakeAccounts) UserByName(name string) (account, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	acct, ok := f.users[name]
	return acct, ok, nil
}

func (f *fakeAccounts) UserByID(uid int) (account, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, acct := range f.users {
		if acct.UID == uid {
			return acct, true, nil
		}
	}
	return account{}, false, nil
}

func (f *fakeAccounts) GroupByName(name string) (int, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	gid, ok := f.groups[name]
	return gid, ok, nil
}

func (f *fakeAccounts) GroupByID(gid int) (string, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for name, id := range f.groups {
		if id == gid {
			return name, true, nil
		}
	}
	return "", false, nil
}

func (f *fakeAccounts) GroupIDs(name string) ([]int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	acct, ok := f.users[name]
	if !ok {
		return nil, fmt.Errorf("unknown user %s", name)
	}
	return []int{acct.GID}, nil
}

// recordingRunner records commands; real, when set, executes matching paths.
type recordingRunner struct {
	mu       sync.Mutex
	commands []recordedCommand
	err      error
	real     map[string]bool
}

type recordedCommand struct {
	Path     string
	Args     []string
	FileStat *unix.Stat_t
}

func (r *recordingRunner) Run(ctx context.Context, c command) ([]byte, error) {
	recorded := recordedCommand{Path: c.Path, Args: append([]string(nil), c.Args...)}
	if c.File != nil {
		var stat unix.Stat_t
		if err := unix.Fstat(int(c.File.Fd()), &stat); err == nil {
			recorded.FileStat = &stat
		}
	}
	r.mu.Lock()
	r.commands = append(r.commands, recorded)
	execute := r.real[c.Path]
	r.mu.Unlock()
	if execute {
		return execRunner{}.Run(ctx, c)
	}
	return nil, r.err
}

func (r *recordingRunner) recorded() []recordedCommand {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]recordedCommand(nil), r.commands...)
}
