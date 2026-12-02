//go:build linux

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
	"golang.org/x/sys/unix"
)

// setfacl operands: only the kernel procfd alias of the descriptor the child
// inherited as fd 3. Directories use -P on "<alias>/." (not a symlink, so -P
// semantics hold); a non-directory alias is itself a magic link, which -P
// would silently skip, so -L dereferences that kernel alias and nothing else.
const (
	setfaclDirOperand  = "/proc/self/fd/3/."
	setfaclFileOperand = "/proc/self/fd/3"
)

type aclRoot struct {
	dir   string
	homes bool
}

func (s *Server) aclRoots() []aclRoot {
	return []aclRoot{{dir: s.cfg.RootDir}, {dir: s.cfg.HomesDir, homes: true}, {dir: s.cfg.StateDir}}
}

// aclTarget confines path strictly beneath rootDir, homesDir or stateDir and
// refuses engine rpc directories.
func (s *Server) aclTarget(path string) (aclRoot, string, error) {
	for _, root := range s.aclRoots() {
		rel, ok := beneath(root.dir, path)
		if !ok {
			continue
		}
		if root.homes && isEngineRPCPath(rel) {
			return aclRoot{}, "", reject("ACLs are never applied to engine rpc directories")
		}
		return root, rel, nil
	}
	return aclRoot{}, "", reject("path %s is outside the ACL roots", path)
}

type aclPlan struct {
	access, defaults string
	withDefault      bool
}

func newACLPlan(a privproto.ApplyACLArgs) aclPlan {
	access := make([]string, 0, len(a.Entries))
	defaults := make([]string, 0, len(a.Entries))
	for _, entry := range a.Entries {
		qualifier := ""
		if entry.ID != nil {
			qualifier = strconv.Itoa(*entry.ID)
		}
		spec := fmt.Sprintf("%c:%s:%s", entry.Kind[0], qualifier, entry.Perms)
		access = append(access, spec)
		defaults = append(defaults, "d:"+spec)
	}
	return aclPlan{access: strings.Join(access, ","), defaults: strings.Join(defaults, ","), withDefault: a.Default}
}

func (p aclPlan) argv(isDir bool) []string {
	switch {
	case !isDir:
		return []string{"-L", "--set", p.access, "--", setfaclFileOperand}
	case p.withDefault:
		return []string{"-P", "--set", p.access + "," + p.defaults, "--", setfaclDirOperand}
	default:
		return []string{"-P", "-k", "--set", p.access, "--", setfaclDirOperand}
	}
}

func (s *Server) applyACL(ctx context.Context, a privproto.ApplyACLArgs) (any, error) {
	root, rel, err := s.aclTarget(a.Path)
	if err != nil {
		return nil, err
	}
	rootFD, err := openTrustedDir(root.dir)
	if err != nil {
		return nil, err
	}
	defer unix.Close(rootFD)
	target, isDir, err := openACLTarget(rootFD, rel)
	if err != nil {
		return nil, err
	}
	defer target.Close()
	if a.Default && !isDir {
		return nil, reject("default ACL requires a directory")
	}
	plan := newACLPlan(a)
	if err := s.setfacl(ctx, target, plan.argv(isDir)); err != nil {
		return nil, err
	}
	applied := 1
	if a.Recursive && isDir {
		walker := aclWalker{s: s, plan: plan, homes: root.homes}
		if err := walker.walk(ctx, int(target.Fd()), rel); err != nil {
			return nil, err
		}
		applied += walker.applied
	}
	return map[string]int{"applied": applied}, nil
}

// openACLTarget pins the inode with O_PATH beneath dirFD; a symlink anywhere
// in rel, the final component included, fails resolution with ELOOP.
func openACLTarget(dirFD int, rel string) (*os.File, bool, error) {
	fd, err := openBeneath(dirFD, rel, unix.O_PATH)
	if err != nil {
		if errors.Is(err, unix.ELOOP) || errors.Is(err, unix.EXDEV) {
			return nil, false, reject("ACL target %q crosses a symlink", rel)
		}
		return nil, false, err
	}
	var stat unix.Stat_t
	if err := unix.Fstat(fd, &stat); err != nil {
		unix.Close(fd)
		return nil, false, fmt.Errorf("stat ACL target: %w", err)
	}
	if stat.Mode&unix.S_IFMT == unix.S_IFLNK {
		unix.Close(fd)
		return nil, false, reject("ACL target %q is a symlink", rel)
	}
	return fileFromFD(fd, rel), stat.Mode&unix.S_IFMT == unix.S_IFDIR, nil
}

func (s *Server) setfacl(ctx context.Context, target *os.File, args []string) error {
	_, err := s.run.Run(ctx, command{Path: s.tools.setfacl, Args: args, File: target})
	return err
}

type aclWalker struct {
	s       *Server
	plan    aclPlan
	homes   bool
	applied int
}

// walk applies the plan to every entry beneath dirFD, re-pinning each child
// beneath its already-pinned parent. Symlinks and names that vanish or turn
// into symlinks mid-walk are skipped, never followed.
func (w *aclWalker) walk(ctx context.Context, dirFD int, rel string) error {
	names, err := readDirNames(dirFD)
	if err != nil {
		return err
	}
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return err
		}
		childRel := rel + "/" + name
		if w.homes && isEngineRPCPath(childRel) {
			continue
		}
		child, isDir, err := openACLTarget(dirFD, name)
		if errors.Is(err, privproto.ErrRejected) || errors.Is(err, unix.ENOENT) {
			continue
		}
		if err != nil {
			return err
		}
		err = w.s.setfacl(ctx, child, w.plan.argv(isDir))
		if err == nil {
			w.applied++
			if isDir {
				err = w.walk(ctx, int(child.Fd()), childRel)
			}
		}
		child.Close()
		if err != nil {
			return err
		}
	}
	return nil
}
