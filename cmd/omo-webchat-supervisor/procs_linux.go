//go:build linux

package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

const killPasses = 10

// killUserProcesses SIGKILLs every live process whose real uid is the user's,
// rescanning so children forked (or setsid'd) between passes are caught too.
func (s *Server) killUserProcesses(ctx context.Context, a privproto.UserArgs) (any, error) {
	acct, err := s.managedAccount(a.Username)
	if err != nil {
		return nil, err
	}
	killed := 0
	for range killPasses {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		pids, err := s.processesOf(acct.UID)
		if err != nil {
			return nil, err
		}
		if len(pids) == 0 {
			return privproto.KillUserProcessesResult{Killed: killed}, nil
		}
		for _, pid := range pids {
			if err := s.signal(pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
				return nil, fmt.Errorf("kill %d: %w", pid, err)
			}
			killed++
		}
	}
	return nil, fmt.Errorf("processes of %s survived %d kill passes", a.Username, killPasses)
}

// processesOf lists non-zombie pids whose real uid is uid.
func (s *Server) processesOf(uid int) ([]int, error) {
	entries, err := os.ReadDir(s.procRoot)
	if err != nil {
		return nil, fmt.Errorf("scan %s: %w", s.procRoot, err)
	}
	var pids []int
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid == os.Getpid() {
			continue
		}
		status, err := os.ReadFile(filepath.Join(s.procRoot, entry.Name(), "status"))
		if err != nil {
			continue
		}
		realUID, zombie := parseProcStatus(status)
		if realUID == uid && !zombie {
			pids = append(pids, pid)
		}
	}
	return pids, nil
}

func parseProcStatus(status []byte) (realUID int, zombie bool) {
	realUID = -1
	scanner := bufio.NewScanner(bytes.NewReader(status))
	for scanner.Scan() {
		key, value, found := strings.Cut(scanner.Text(), ":")
		if !found {
			continue
		}
		fields := strings.Fields(value)
		switch {
		case key == "Uid" && len(fields) > 0:
			if parsed, err := strconv.Atoi(fields[0]); err == nil {
				realUID = parsed
			}
		case key == "State" && len(fields) > 0:
			zombie = fields[0] == "Z" || fields[0] == "X"
		}
	}
	return realUID, zombie
}
