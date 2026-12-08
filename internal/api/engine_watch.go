package api

import (
	"context"
	"path/filepath"
	"sort"
	"strings"

	"github.com/DevNewbie1826/omo-webchat/internal/cursorstore"
	"github.com/DevNewbie1826/omo-webchat/internal/engines"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/rpcwatch"
)

type engineWatcher struct {
	watcher *rpcwatch.Watcher
	cancel  context.CancelFunc
	done    chan struct{}
}

func (s *Server) engineChanged(userID string, engine *engines.Engine) {
	s.engineWatchMu.Lock()
	if s.engineWatchers == nil {
		s.engineWatchers = make(map[string]*engineWatcher)
	}
	if s.engineSnapshots == nil {
		s.engineSnapshots = make(map[string][]rpcwatch.Session)
	}
	previous := s.engineWatchers[userID]
	if engine == nil {
		delete(s.engineWatchers, userID)
		delete(s.engineSnapshots, userID)
		s.engineWatchMu.Unlock()
		if previous != nil {
			previous.cancel()
			<-previous.done
		}
		s.applyEngineSnapshots(s.ctx)
		return
	}
	ctx, cancel := context.WithCancel(s.ctx)
	entry := &engineWatcher{cancel: cancel, done: make(chan struct{})}
	delete(s.engineSnapshots, userID)
	entry.watcher = rpcwatch.New(engine.Client, rpcwatch.WithSnapshot(func(snapshot []rpcwatch.Session) {
		if err := s.reconcileEnrollmentFor(userID, snapshot); err != nil {
			s.logger.Error("enrolling user engine sessions", "user_id", userID, "err", err)
		}
		s.engineWatchMu.Lock()
		if s.engineWatchers[userID] == entry {
			s.engineSnapshots[userID] = snapshot
		}
		s.engineWatchMu.Unlock()
		s.applyEngineSnapshots(ctx)
	}))
	s.engineWatchers[userID] = entry
	s.engineWatchMu.Unlock()
	if previous != nil {
		previous.cancel()
		<-previous.done
	}
	go func() {
		defer close(entry.done)
		entry.watcher.Run(ctx)
	}()
}

func (s *Server) stopEngineWatchers() {
	s.engineWatchMu.Lock()
	watchers := make([]*engineWatcher, 0, len(s.engineWatchers))
	for userID, entry := range s.engineWatchers {
		watchers = append(watchers, entry)
		delete(s.engineWatchers, userID)
	}
	s.engineSnapshots = make(map[string][]rpcwatch.Session)
	s.engineWatchMu.Unlock()
	for _, entry := range watchers {
		entry.cancel()
		<-entry.done
	}
}

func (s *Server) applyEngineSnapshots(ctx context.Context) {
	s.engineWatchMu.Lock()
	sessions := make([]rpcwatch.Session, 0)
	owners := make(map[string]string)
	users := make([]string, 0, len(s.engineSnapshots))
	for userID := range s.engineSnapshots {
		users = append(users, userID)
	}
	sort.Strings(users)
	for _, userID := range users {
		snapshot := s.engineSnapshots[userID]
		sessions = append(sessions, snapshot...)
		for _, live := range snapshot {
			owners[live.DurableSessionID] = userID
		}
	}
	s.engineWatchMu.Unlock()
	s.applyEnrollmentLiveOwned(ctx, sessions, owners)
}

func (s *Server) enrollmentProjectFor(userID, cwd string) (cursorstore.Workspace, bool, error) {
	var selected cursorstore.Workspace
	longest := -1
	for _, candidate := range s.cursors.ListWorkspaces() {
		if s.authorizer == nil || s.authorizer.ProjectRole(userID, candidate.ID) < identity.RoleEditor {
			continue
		}
		path, err := enrollmentPath(candidate.Path)
		if err != nil {
			continue
		}
		relative, err := filepath.Rel(path, cwd)
		if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			continue
		}
		if len(path) > longest {
			selected, longest = candidate, len(path)
		}
	}
	return selected, longest >= 0, nil
}

func (s *Server) logUnassignedEnrollment(userID, durableID string) {
	s.engineWatchMu.Lock()
	if s.unassignedLogged == nil {
		s.unassignedLogged = make(map[string]bool)
	}
	key := userID + "\x00" + durableID
	log := !s.unassignedLogged[key]
	s.unassignedLogged[key] = true
	s.engineWatchMu.Unlock()
	if log {
		s.logger.Info("engine session has no accessible project", "user_id", userID, "durable_session_id", durableID)
	}
}
