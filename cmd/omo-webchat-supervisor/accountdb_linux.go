//go:build linux

package main

import (
	"errors"
	"fmt"
	"os/user"
	"strconv"
)

// account is a resolved passwd entry.
type account struct {
	Name string
	UID  int
	GID  int
	Home string
}

// accountDB reads the account database; tests substitute a fake.
type accountDB interface {
	UserByName(name string) (account, bool, error)
	UserByID(uid int) (account, bool, error)
	GroupByName(name string) (int, bool, error)
	GroupByID(gid int) (string, bool, error)
	GroupIDs(name string) ([]int, error)
}

// systemAccounts parses /etc/passwd and /etc/group through os/user (pure Go
// with CGO disabled), so every lookup sees the files as they are now.
type systemAccounts struct{}

func (systemAccounts) UserByName(name string) (account, bool, error) {
	found, err := user.Lookup(name)
	return toAccount(found, err)
}

func (systemAccounts) UserByID(uid int) (account, bool, error) {
	found, err := user.LookupId(strconv.Itoa(uid))
	return toAccount(found, err)
}

func toAccount(found *user.User, err error) (account, bool, error) {
	var unknownName user.UnknownUserError
	var unknownID user.UnknownUserIdError
	if errors.As(err, &unknownName) || errors.As(err, &unknownID) {
		return account{}, false, nil
	}
	if err != nil {
		return account{}, false, fmt.Errorf("look up user: %w", err)
	}
	uid, uidErr := strconv.Atoi(found.Uid)
	gid, gidErr := strconv.Atoi(found.Gid)
	if err := errors.Join(uidErr, gidErr); err != nil {
		return account{}, false, fmt.Errorf("parse user ids: %w", err)
	}
	return account{Name: found.Username, UID: uid, GID: gid, Home: found.HomeDir}, true, nil
}

func (systemAccounts) GroupByName(name string) (int, bool, error) {
	group, err := user.LookupGroup(name)
	var unknown user.UnknownGroupError
	if errors.As(err, &unknown) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("look up group: %w", err)
	}
	gid, err := strconv.Atoi(group.Gid)
	return gid, err == nil, err
}

func (systemAccounts) GroupByID(gid int) (string, bool, error) {
	group, err := user.LookupGroupId(strconv.Itoa(gid))
	var unknown user.UnknownGroupIdError
	if errors.As(err, &unknown) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("look up group id: %w", err)
	}
	return group.Name, true, nil
}

func (systemAccounts) GroupIDs(name string) ([]int, error) {
	found, err := user.Lookup(name)
	if err != nil {
		return nil, fmt.Errorf("look up user groups: %w", err)
	}
	raw, err := found.GroupIds()
	if err != nil {
		return nil, fmt.Errorf("list user groups: %w", err)
	}
	ids := make([]int, 0, len(raw))
	for _, value := range raw {
		gid, err := strconv.Atoi(value)
		if err != nil {
			return nil, fmt.Errorf("parse group id: %w", err)
		}
		ids = append(ids, gid)
	}
	return ids, nil
}
