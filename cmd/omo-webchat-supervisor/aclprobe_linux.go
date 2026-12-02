//go:build linux

package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
	"golang.org/x/sys/unix"
)

// probeACL round-trips a named access ACL (setfacl, then getfacl) on a scratch
// file and a default ACL on a scratch directory inside path, which may be one
// of the ACL roots itself.
func (s *Server) probeACL(ctx context.Context, a privproto.ProbeACLArgs) (any, error) {
	dirFD, err := s.openProbeDir(a.Path)
	if err != nil {
		return nil, err
	}
	defer unix.Close(dirFD)
	name := ".omo-acl-probe-" + randomHex(8)
	fd, err := createBeneath(dirFD, name, unix.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	scratch := fileFromFD(fd, name)
	defer func() {
		scratch.Close()
		_ = unix.Unlinkat(dirFD, name, 0) // scratch cleanup; the probe verdict is already decided
	}()
	named := fmt.Sprintf("u::rw-,u:%d:r--,g::---,m::r--,o::---", s.allowedUID)
	if err := s.setfacl(ctx, scratch, []string{"-L", "--set", named, "--", setfaclFileOperand}); err != nil {
		return privproto.ProbeACLResult{Detail: "setfacl access ACL: " + err.Error()}, nil
	}
	out, err := s.run.Run(ctx, command{Path: s.tools.getfacl, Args: []string{"-n", "--omit-header", "--", setfaclFileOperand}, File: scratch})
	if err != nil {
		return privproto.ProbeACLResult{Detail: "getfacl: " + err.Error()}, nil
	}
	if want := fmt.Sprintf("user:%d:r--", s.allowedUID); !strings.Contains(string(out), want) {
		return privproto.ProbeACLResult{Detail: "getfacl did not report " + want}, nil
	}
	if detail := s.probeDefaultACL(ctx, dirFD, name+"-d"); detail != "" {
		return privproto.ProbeACLResult{Detail: detail}, nil
	}
	return privproto.ProbeACLResult{Supported: true}, nil
}

func (s *Server) probeDefaultACL(ctx context.Context, dirFD int, name string) string {
	if err := unix.Mkdirat(dirFD, name, 0o700); err != nil {
		return "create probe directory: " + err.Error()
	}
	defer unix.Unlinkat(dirFD, name, unix.AT_REMOVEDIR)
	dir, _, err := openACLTarget(dirFD, name)
	if err != nil {
		return "open probe directory: " + err.Error()
	}
	defer dir.Close()
	spec := fmt.Sprintf("u::rwx,g::---,o::---,m::r-x,u:%d:r-x,d:u::rwx,d:g::---,d:o::---,d:m::r-x,d:u:%d:r-x", s.allowedUID, s.allowedUID)
	if err := s.setfacl(ctx, dir, []string{"-P", "--set", spec, "--", setfaclDirOperand}); err != nil {
		return "setfacl default ACL: " + err.Error()
	}
	return ""
}

func (s *Server) openProbeDir(path string) (int, error) {
	for _, root := range s.aclRoots() {
		if path == root.dir {
			return openTrustedDir(root.dir)
		}
	}
	root, rel, err := s.aclTarget(path)
	if err != nil {
		return -1, err
	}
	rootFD, err := openTrustedDir(root.dir)
	if err != nil {
		return -1, err
	}
	defer unix.Close(rootFD)
	return openBeneath(rootFD, rel, unix.O_PATH|unix.O_DIRECTORY)
}

func randomHex(n int) string {
	buf := make([]byte, n)
	_, _ = rand.Read(buf) // crypto/rand.Read never fails on Linux (getrandom)
	return hex.EncodeToString(buf)
}
