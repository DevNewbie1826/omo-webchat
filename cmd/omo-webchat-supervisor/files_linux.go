//go:build linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
	"golang.org/x/sys/unix"
)

func (s *Server) homeRel(username, path string) (string, error) {
	home := filepath.Join(s.cfg.HomesDir, username)
	if path == home {
		return ".", nil
	}
	rel, ok := beneath(home, path)
	if !ok {
		return "", reject("path %s is outside the home of %s", path, username)
	}
	return rel, nil
}

// fileOp resolves the path fields of an *-as request against the user's
// home and runs it in the dropped-uid worker.
func (s *Server) fileOp(ctx context.Context, username string, req *workerRequest, paths map[*string]string, src *os.File) (any, error) {
	for target, path := range paths {
		rel, err := s.homeRel(username, path)
		if err != nil {
			return nil, err
		}
		*target = rel
	}
	return s.runWorker(ctx, username, *req, src)
}

func (s *Server) writeFileAs(ctx context.Context, a privproto.WriteFileAsArgs) (any, error) {
	req := &workerRequest{Op: privproto.OpWriteFileAs, ContentBase64: a.ContentBase64, Mode: a.Mode}
	return s.fileOp(ctx, a.Username, req, map[*string]string{&req.Path: a.Path}, nil)
}

func (s *Server) readFileAs(ctx context.Context, a privproto.ReadFileAsArgs) (any, error) {
	maxBytes := a.MaxBytes
	if maxBytes == 0 {
		maxBytes = privproto.DefaultReadMaxBytes
	}
	req := &workerRequest{Op: privproto.OpReadFileAs, MaxBytes: maxBytes}
	return s.fileOp(ctx, a.Username, req, map[*string]string{&req.Path: a.Path}, nil)
}

func (s *Server) listDirAs(ctx context.Context, a privproto.ListDirAsArgs) (any, error) {
	req := &workerRequest{Op: privproto.OpListDirAs}
	return s.fileOp(ctx, a.Username, req, map[*string]string{&req.Path: a.Path}, nil)
}

func (s *Server) mkdirAs(ctx context.Context, a privproto.MkdirAsArgs) (any, error) {
	req := &workerRequest{Op: privproto.OpMkdirAs, Mode: a.Mode}
	return s.fileOp(ctx, a.Username, req, map[*string]string{&req.Path: a.Path}, nil)
}

func (s *Server) removeAs(ctx context.Context, a privproto.RemoveAsArgs) (any, error) {
	req := &workerRequest{Op: privproto.OpRemoveAs, Recursive: a.Recursive}
	return s.fileOp(ctx, a.Username, req, map[*string]string{&req.Path: a.Path}, nil)
}

func (s *Server) cloneAs(ctx context.Context, a privproto.CloneAsArgs) (any, error) {
	req := &workerRequest{Op: privproto.OpCloneAs, URL: a.URL, GitPath: s.tools.git}
	return s.fileOp(ctx, a.Username, req, map[*string]string{&req.Dst: a.Dst}, nil)
}

// cloneProjectAs confines Dst strictly beneath rootDir; the worker pins it and
// requires it empty.
func (s *Server) cloneProjectAs(ctx context.Context, a privproto.CloneProjectAsArgs) (any, error) {
	rel, ok := beneath(s.cfg.RootDir, a.Dst)
	if !ok {
		return nil, reject("project clone destination %s is outside %s", a.Dst, s.cfg.RootDir)
	}
	req := workerRequest{Op: privproto.OpCloneProjectAs, URL: a.URL, GitPath: s.tools.git, RootDir: s.cfg.RootDir, Dst: rel}
	return s.runWorker(ctx, a.Username, req, nil)
}

func (s *Server) copyFileAs(ctx context.Context, a privproto.CopyFileAsArgs) (any, error) {
	rel, err := s.homeRel(a.Username, a.Dst)
	if err != nil {
		return nil, err
	}
	if a.Mode&0o111 != 0 && filepath.Dir(rel) != ".local/bin" {
		return nil, reject("execute bits require %s/.local/bin", filepath.Join(s.cfg.HomesDir, a.Username))
	}
	src, err := s.openCopySource(a.Src)
	if err != nil {
		return nil, err
	}
	defer src.Close()
	req := &workerRequest{Op: privproto.OpCopyFileAs, SourceFD: true, Mode: a.Mode}
	return s.fileOp(ctx, a.Username, req, map[*string]string{&req.Dst: a.Dst}, src)
}

func (s *Server) extractZipAs(ctx context.Context, a privproto.ExtractZipAsArgs) (any, error) {
	req := &workerRequest{Op: privproto.OpExtractZipAs, ZipBase64: a.ZipBase64}
	if _, err := s.homeRel(a.Username, a.Dst); err != nil {
		return nil, err
	}
	var src *os.File
	if a.SrcPath != "" {
		rel, ok := beneath(s.cfg.StateDir, a.SrcPath)
		if !ok || !strings.HasPrefix(rel, "uploads/") {
			return nil, reject("srcPath must be inside %s/uploads", s.cfg.StateDir)
		}
		file, err := openRegularBeneath(s.cfg.StateDir, rel)
		if err != nil {
			return nil, err
		}
		defer file.Close()
		src, req.SourceFD = file, true
	}
	return s.fileOp(ctx, a.Username, req, map[*string]string{&req.Dst: a.Dst}, src)
}

// openCopySource opens src read-only as root beneath an allowed source root:
// stateDir, legacyAgentDir, or a managed user's <agentDir>/sessions.
func (s *Server) openCopySource(src string) (*os.File, error) {
	for _, root := range []string{s.cfg.StateDir, s.cfg.LegacyAgentDir} {
		if root == "" {
			continue
		}
		if rel, ok := beneath(root, src); ok {
			return openRegularBeneath(root, rel)
		}
	}
	if rel, ok := beneath(s.cfg.HomesDir, src); ok {
		parts := strings.SplitN(rel, "/", 5)
		if len(parts) == 5 && privproto.ValidUsername(parts[0]) && parts[1] == ".omo" && parts[2] == "agent" && parts[3] == "sessions" {
			return openRegularBeneath(s.cfg.HomesDir, rel)
		}
	}
	return nil, reject("copy source %s is outside the allowed source roots", src)
}

func openRegularBeneath(root, rel string) (*os.File, error) {
	rootFD, err := openTrustedDir(root)
	if err != nil {
		return nil, err
	}
	defer unix.Close(rootFD)
	fd, err := openBeneath(rootFD, rel, unix.O_RDONLY|unix.O_NONBLOCK)
	if errors.Is(err, unix.ELOOP) || errors.Is(err, unix.EXDEV) {
		return nil, reject("source %q crosses a symlink", rel)
	}
	if err != nil {
		return nil, err
	}
	file := fileFromFD(fd, rel)
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		file.Close()
		return nil, errors.Join(err, reject("source %q is not a regular file", rel))
	}
	return file, nil
}

// runWorker execs this binary's file-worker role with the user's uid, gid and
// supplementary groups. src, when set, is the worker's only inherited
// descriptor beyond stdio (fd 3).
func (s *Server) runWorker(ctx context.Context, username string, req workerRequest, src *os.File) (any, error) {
	acct, err := s.managedAccount(username)
	if err != nil {
		return nil, err
	}
	groups, err := s.accounts.GroupIDs(username)
	if err != nil {
		return nil, err
	}
	req.HomesDir, req.Username = s.cfg.HomesDir, username
	payload, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, s.helperExe, roleFileWorker)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C", "HOME=" + filepath.Join(s.cfg.HomesDir, username)}
	cmd.Dir = "/"
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setsid:     true,
		Credential: &syscall.Credential{Uid: uint32(acct.UID), Gid: uint32(acct.GID), Groups: toUint32(groups)},
	}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = commandWaitDelay
	cmd.Stdin = bytes.NewReader(payload)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &limitedBuffer{buf: &stdout, limit: privproto.MaxFrameBytes}
	cmd.Stderr = &limitedBuffer{buf: &stderr, limit: 64 << 10}
	if src != nil {
		cmd.ExtraFiles = []*os.File{src}
	}
	runErr := cmd.Run()
	var resp workerResponse
	if err := json.Unmarshal(stdout.Bytes(), &resp); err != nil {
		if runErr == nil && (req.Op == privproto.OpCloneAs || req.Op == privproto.OpCloneProjectAs) {
			return map[string]bool{"cloned": true}, nil
		}
		return nil, fmt.Errorf("file worker: %w: %s", errors.Join(runErr, err), strings.TrimSpace(stderr.String()+" "+stdout.String()))
	}
	switch {
	case resp.OK:
		return resp.Result, nil
	case resp.Rejected:
		return nil, reject("%s", resp.Error)
	default:
		return nil, errors.New(resp.Error)
	}
}
