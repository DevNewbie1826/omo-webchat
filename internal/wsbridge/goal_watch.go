package wsbridge

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/cursorstore"
	"github.com/DevNewbie1826/omo-webchat/internal/fileid"
	"github.com/DevNewbie1826/omo-webchat/internal/session"
	"github.com/DevNewbie1826/omo-webchat/internal/wscontract"
)

// goalWatchInterval bounds the goal-file metadata watch. Every tick is one
// cheap Lstat; the bounded read happens only when existence, identity, size,
// or mtime changes. No filesystem-event dependency is available, so the
// metadata ticker is the change signal - never a full-state poll on the wire.
const goalWatchInterval = 2 * time.Second

type goalFileStamp struct {
	info os.FileInfo
	size int64
	mod  time.Time
}

func (s goalFileStamp) equal(other goalFileStamp) bool {
	return s.size == other.size && s.mod.Equal(other.mod) && os.SameFile(s.info, other.info)
}

type goalWatchState struct {
	last         *session.GoalState
	lastStamp    goalFileStamp
	hadStamp     bool
	acknowledged bool
}

func (s *goalWatchState) needsRead(stamp goalFileStamp, present bool) bool {
	return !s.acknowledged || present != s.hadStamp || (present && !stamp.equal(s.lastStamp))
}

func (s *goalWatchState) accept(goal *session.GoalState, info os.FileInfo) bool {
	changed := !s.acknowledged || !session.EqualGoalState(goal, s.last)
	s.last = goal
	s.lastStamp, s.hadStamp = goalStampFromInfo(info)
	s.acknowledged = true
	return changed
}

func (s *goalWatchState) refresh(read func() (*session.GoalState, os.FileInfo, error)) (*session.GoalState, bool) {
	goal, info, err := read()
	if err != nil {
		return nil, false
	}
	return goal, s.accept(goal, info)
}

// startGoalWatch pushes chat.goal frames while this socket's chat is bound.
// The watcher sends an explicit initial snapshot (including goal:null) and
// then reads again whenever the goal document's existence or identity changes,
// until the socket unbinds or shuts down.
func (c *connection) startGoalWatch(chat cursorstore.Chat) {
	if c.bridge == nil {
		return
	}
	if c.bridge.cfg.AgentDirFor == nil {
		if c.bridge.cfg.MultiUser {
			c.logger().Error("resolving chat owner agent directory failed", "chat_id", chat.ID, "err", errors.New("agent directory resolver is unavailable"))
		}
		return
	}
	agentDir, err := c.bridge.cfg.AgentDirFor(chat)
	if err != nil {
		c.logger().Error("resolving chat owner agent directory failed", "chat_id", chat.ID, "err", err)
		return
	}
	if _, ok := session.GoalStatePath(agentDir, chat.CWD, chat.DurableSessionID); !ok {
		return
	}
	scope := session.AgentDirScope{AgentDir: agentDir, CWD: chat.CWD, DurableSessionID: chat.DurableSessionID}
	ctx, cancel := context.WithCancel(c.ctx)
	c.stateMu.Lock()
	if c.closed.Load() || c.chatID != chat.ID || c.goalCancel != nil {
		c.stateMu.Unlock()
		cancel()
		return
	}
	c.goalCancel = cancel
	c.stateMu.Unlock()
	go c.runGoalWatch(ctx, chat.ID, scope)
}

func (c *connection) stopGoalWatch() {
	c.stateMu.Lock()
	cancel := c.goalCancel
	c.goalCancel = nil
	c.stateMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (c *connection) runGoalWatch(ctx context.Context, chatID string, scope session.AgentDirScope) {
	ticker := time.NewTicker(goalWatchInterval)
	defer ticker.Stop()
	var state goalWatchState
	readAndPush := func() {
		goal, push := state.refresh(func() (*session.GoalState, os.FileInfo, error) {
			return session.ReadGoalStateSnapshot(ctx, scope)
		})
		if !push {
			return // transient reads are retried without clearing or acknowledging
		}
		frame := wscontract.ChatGoalFrame{Type: "chat.goal", SessionID: chatID}
		if goal != nil {
			frame.Goal = goalToWire(goal)
		}
		if err := c.write(frame); err != nil {
			// The socket is gone; shutdown cancels the context shortly.
			c.stopGoalWatch()
		}
	}
	readAndPush()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			stamp, present, err := goalStamp(ctx, scope)
			if err == nil && state.needsRead(stamp, present) {
				readAndPush()
			}
		}
	}
}

// goalStamp reports the goal document's current identity/size/mtime signature.
// Absence is distinct from a transient stat or file-type error.
func goalStamp(ctx context.Context, scope session.AgentDirScope) (goalFileStamp, bool, error) {
	if err := ctx.Err(); err != nil {
		return goalFileStamp{}, false, err
	}
	path, ok := session.GoalStatePath(scope.AgentDir, scope.CWD, scope.DurableSessionID)
	if !ok {
		return goalFileStamp{}, false, nil
	}
	info, err := fileid.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return goalFileStamp{}, false, nil
	}
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return goalFileStamp{}, false, errGoalStampTransient
	}
	stamp, _ := goalStampFromInfo(info)
	return stamp, true, nil
}

var errGoalStampTransient = errors.New("goal file identity unavailable")

// goalStampFromInfo retains the exact file identity captured by fileid.Lstat
// or the stable reader's f.Stat, including the Windows volume/file index.
func goalStampFromInfo(info os.FileInfo) (goalFileStamp, bool) {
	if info == nil {
		return goalFileStamp{}, false
	}
	return goalFileStamp{
		info: info,
		size: info.Size(),
		mod:  info.ModTime(),
	}, true
}

func goalToWire(goal *session.GoalState) *wscontract.ChatGoalState {
	wire := &wscontract.ChatGoalState{
		Objective: goal.Objective,
		Status:    goal.Status,
	}
	if goal.ObjectiveTruncated {
		truncated := goal.ObjectiveTruncated
		wire.ObjectiveTruncated = &truncated
	}
	if goal.BlockedReason != "" {
		wire.BlockedReason = &goal.BlockedReason
	}
	wire.CreatedAt = goal.CreatedAt
	wire.UpdatedAt = goal.UpdatedAt
	wire.CompletedAt = goal.CompletedAt
	return wire
}
