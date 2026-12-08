package engines

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

// DirLister lists a directory as an OS account. privhelper.Client is the
// production implementation: the supervisor runs list-dir-as with the
// account's credentials, so the server never reads engine files itself.
type DirLister interface {
	ListDirAs(ctx context.Context, args privproto.ListDirAsArgs) (privproto.ListDirResult, error)
}

// SupervisorSchedules reports whether an account has scheduled prompts that
// keep its engine busy. The pinned omo has no schedule-state RPC; its
// documented on-disk state (docs/schedule.md, "Files") keeps waiting jobs in
// <agentDir>/schedule/pending and occurrences being delivered in
// <agentDir>/schedule/firing. A missing or empty directory holds no work;
// cancelled tombstones and failed records do not count. Each parent is listed
// before its child, so a missing directory is told apart from a failed
// listing, which is returned for the pool to treat as busy.
func SupervisorSchedules(lister DirLister) func(context.Context, identity.Account) (bool, error) {
	return func(ctx context.Context, account identity.Account) (bool, error) {
		probe := scheduleProbe{lister: lister, username: account.Username}
		agentDir := filepath.Join(account.Home, ".omo", "agent")
		present, err := probe.hasDir(ctx, agentDir, "schedule")
		if err != nil || !present {
			return false, err
		}
		scheduleDir := filepath.Join(agentDir, "schedule")
		for _, state := range []string{"pending", "firing"} {
			present, err := probe.hasDir(ctx, scheduleDir, state)
			if err != nil {
				return false, err
			}
			if !present {
				continue
			}
			jobs, err := probe.list(ctx, filepath.Join(scheduleDir, state))
			if err != nil {
				return false, err
			}
			if len(jobs) > 0 {
				return true, nil
			}
		}
		return false, nil
	}
}

type scheduleProbe struct {
	lister   DirLister
	username string
}

func (p scheduleProbe) list(ctx context.Context, dir string) ([]privproto.DirEntry, error) {
	result, err := p.lister.ListDirAs(ctx, privproto.ListDirAsArgs{Username: p.username, Path: dir})
	if err != nil {
		return nil, fmt.Errorf("engines: list %s as %s: %w", dir, p.username, err)
	}
	return result.Entries, nil
}

func (p scheduleProbe) hasDir(ctx context.Context, dir, name string) (bool, error) {
	entries, err := p.list(ctx, dir)
	if err != nil {
		return false, err
	}
	for _, entry := range entries {
		if entry.Name != name {
			continue
		}
		if entry.Type != "dir" {
			return false, fmt.Errorf("engines: %s is a %s, not a directory", filepath.Join(dir, name), entry.Type)
		}
		return true, nil
	}
	return false, nil
}
