//go:build linux

package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
	"golang.org/x/sys/unix"
)

func (s *Server) inRange(id int) bool { return id >= s.cfg.UIDMin && id <= s.cfg.UIDMax }

// managedAccount resolves an existing account whose uid lies in the managed
// range; system accounts are never touched.
func (s *Server) managedAccount(username string) (account, error) {
	acct, found, err := s.accounts.UserByName(username)
	if err != nil {
		return account{}, err
	}
	if !found {
		return account{}, reject("user %s does not exist", username)
	}
	if !s.inRange(acct.UID) {
		return account{}, reject("user %s is outside the managed uid range", username)
	}
	return acct, nil
}

func (s *Server) ensureGroup(ctx context.Context, a privproto.EnsureGroupArgs) (any, error) {
	if !s.inRange(a.GID) {
		return nil, reject("gid %d outside managed range", a.GID)
	}
	gid, found, err := s.accounts.GroupByName(a.Name)
	if err != nil {
		return nil, err
	}
	if found {
		if gid != a.GID {
			return nil, reject("group %s exists with gid %d", a.Name, gid)
		}
		return map[string]bool{"created": false}, nil
	}
	if owner, taken, err := s.accounts.GroupByID(a.GID); err != nil || taken {
		return nil, errors.Join(err, reject("gid %d already belongs to %s", a.GID, owner))
	}
	if _, err := s.run.Run(ctx, command{Path: s.tools.groupadd, Args: []string{"-g", strconv.Itoa(a.GID), a.Name}}); err != nil {
		return nil, err
	}
	return map[string]bool{"created": true}, nil
}

func (s *Server) deleteGroup(ctx context.Context, a privproto.DeleteGroupArgs) (any, error) {
	gid, found, err := s.accounts.GroupByName(a.Name)
	if err != nil {
		return nil, err
	}
	if !found {
		return map[string]bool{"deleted": false}, nil
	}
	if !s.inRange(gid) {
		return nil, reject("group %s is not a managed group", a.Name)
	}
	_, err = s.run.Run(ctx, command{Path: s.tools.groupdel, Args: []string{a.Name}})
	return map[string]bool{"deleted": err == nil}, err
}

func (s *Server) ensureUser(ctx context.Context, a privproto.EnsureUserArgs) (any, error) {
	if !s.inRange(a.UID) || !s.inRange(a.GID) {
		return nil, reject("uid/gid outside managed range")
	}
	if a.Home != filepath.Join(s.cfg.HomesDir, a.Username) {
		return nil, reject("home must be %s", filepath.Join(s.cfg.HomesDir, a.Username))
	}
	existing, found, err := s.accounts.UserByName(a.Username)
	if err != nil {
		return nil, err
	}
	created := false
	switch {
	case found && (existing.UID != a.UID || existing.GID != a.GID):
		return nil, reject("user %s exists with uid %d gid %d", a.Username, existing.UID, existing.GID)
	case !found:
		if err := s.checkNewUserIDs(a); err != nil {
			return nil, err
		}
		args := []string{"-M", "-s", "/bin/bash", "-u", strconv.Itoa(a.UID), "-g", strconv.Itoa(a.GID), "-d", a.Home, a.Username}
		if _, err := s.run.Run(ctx, command{Path: s.tools.useradd, Args: args}); err != nil {
			return nil, err
		}
		created = true
	}
	if err := s.ensureHome(a.Username, a.UID, a.GID); err != nil {
		return nil, err
	}
	return map[string]bool{"created": created}, nil
}

func (s *Server) checkNewUserIDs(a privproto.EnsureUserArgs) error {
	if owner, taken, err := s.accounts.UserByID(a.UID); err != nil || taken {
		return errors.Join(err, reject("uid %d already belongs to %s", a.UID, owner.Name))
	}
	group, exists, err := s.accounts.GroupByID(a.GID)
	if err != nil || !exists {
		return errors.Join(err, reject("primary group %d does not exist", a.GID))
	}
	if group != a.Username {
		return reject("gid %d belongs to %s, not the private group %s", a.GID, group, a.Username)
	}
	return nil
}

// ensureHome creates <homesDir>/<username> 0700 owned by the user, fixing
// ownership and mode through a descriptor that never followed a symlink.
func (s *Server) ensureHome(username string, uid, gid int) error {
	homesFD, err := openTrustedDir(s.cfg.HomesDir)
	if err != nil {
		return err
	}
	defer unix.Close(homesFD)
	if err := unix.Mkdirat(homesFD, username, 0o700); err != nil && !errors.Is(err, unix.EEXIST) {
		return fmt.Errorf("create home: %w", err)
	}
	homeFD, err := openBeneath(homesFD, username, unix.O_RDONLY|unix.O_DIRECTORY)
	if err != nil {
		return err
	}
	defer unix.Close(homeFD)
	if err := unix.Fchown(homeFD, uid, gid); err != nil {
		return fmt.Errorf("chown home: %w", err)
	}
	if err := unix.Fchmod(homeFD, 0o700); err != nil {
		return fmt.Errorf("chmod home: %w", err)
	}
	if err := unix.Mkdirat(homeFD, ".tmp", 0o700); err != nil && !errors.Is(err, unix.EEXIST) {
		return fmt.Errorf("create engine temp dir: %w", err)
	}
	tmpFD, err := openBeneath(homeFD, ".tmp", unix.O_RDONLY|unix.O_DIRECTORY)
	if err != nil {
		return fmt.Errorf("open engine temp dir: %w", err)
	}
	defer unix.Close(tmpFD)
	if err := unix.Fchown(tmpFD, uid, gid); err != nil {
		return fmt.Errorf("chown engine temp dir: %w", err)
	}
	if err := unix.Fchmod(tmpFD, 0o700); err != nil {
		return fmt.Errorf("chmod engine temp dir: %w", err)
	}
	return nil
}

func (s *Server) lockUser(ctx context.Context, a privproto.UserArgs) (any, error) {
	return s.setExpiry(ctx, a.Username, "1")
}

func (s *Server) unlockUser(ctx context.Context, a privproto.UserArgs) (any, error) {
	return s.setExpiry(ctx, a.Username, "")
}

func (s *Server) setExpiry(ctx context.Context, username, expiry string) (any, error) {
	if _, err := s.managedAccount(username); err != nil {
		return nil, err
	}
	_, err := s.run.Run(ctx, command{Path: s.tools.usermod, Args: []string{"--expiredate", expiry, username}})
	return map[string]bool{"done": err == nil}, err
}

func (s *Server) deleteUser(ctx context.Context, a privproto.DeleteUserArgs) (any, error) {
	if _, err := s.managedAccount(a.Username); err != nil {
		return nil, err
	}
	if _, err := s.run.Run(ctx, command{Path: s.tools.userdel, Args: []string{a.Username}}); err != nil {
		return nil, err
	}
	if !a.RemoveHome {
		return map[string]bool{"homeRemoved": false}, nil
	}
	homesFD, err := openTrustedDir(s.cfg.HomesDir)
	if err != nil {
		return nil, err
	}
	defer unix.Close(homesFD)
	if err := removeEntry(homesFD, a.Username, true); err != nil && !errors.Is(err, unix.ENOENT) {
		return nil, err
	}
	return map[string]bool{"homeRemoved": true}, nil
}

func (s *Server) setGroupMembers(ctx context.Context, a privproto.SetGroupMembersArgs) (any, error) {
	gid, found, err := s.accounts.GroupByName(a.Group)
	if err != nil {
		return nil, err
	}
	if !found || !s.inRange(gid) {
		return nil, reject("group %s is not a managed group", a.Group)
	}
	for _, name := range a.Usernames {
		if _, err := s.managedAccount(name); err != nil {
			return nil, err
		}
	}
	args := []string{"-M", strings.Join(a.Usernames, ","), a.Group}
	_, err = s.run.Run(ctx, command{Path: s.tools.gpasswd, Args: args})
	return map[string]int{"members": len(a.Usernames)}, err
}
