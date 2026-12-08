//go:build linux

package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

// command is one fixed-argv invocation; File, when set, becomes the child's
// fd 3 and is the only descriptor the child inherits beyond stdio.
type command struct {
	Path string
	Args []string
	File *os.File
}

// commandRunner executes commands; tests record instead of executing.
type commandRunner interface {
	Run(ctx context.Context, cmd command) ([]byte, error)
}

// commandWaitDelay bounds how long Wait lingers on output pipes that a
// grandchild may still hold after the process group was killed.
const commandWaitDelay = 2 * time.Second

type execRunner struct{}

// Run starts cmd in its own process group; cancelling ctx kills the whole
// group, and WaitDelay bounds any pipe a surviving grandchild keeps open.
func (execRunner) Run(ctx context.Context, c command) ([]byte, error) {
	cmd := exec.CommandContext(ctx, c.Path, c.Args...)
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LANG=C"}
	cmd.Dir = "/"
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = commandWaitDelay
	if c.File != nil {
		cmd.ExtraFiles = []*os.File{c.File}
	}
	var output bytes.Buffer
	cmd.Stdout = &limitedBuffer{buf: &output, limit: 64 << 10}
	cmd.Stderr = cmd.Stdout
	err := cmd.Run()
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return output.Bytes(), fmt.Errorf("%s: %w (%w)", c.Path, err, ctxErr)
		}
		return output.Bytes(), fmt.Errorf("%s: %w: %s", c.Path, err, strings.TrimSpace(output.String()))
	}
	return output.Bytes(), nil
}

// limitedBuffer keeps the first limit bytes and discards the rest without
// failing the writer.
type limitedBuffer struct {
	buf   *bytes.Buffer
	limit int
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	if room := l.limit - l.buf.Len(); room > 0 {
		l.buf.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}
