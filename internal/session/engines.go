package session

import (
	"context"
	"strconv"

	"github.com/DevNewbie1826/omo-webchat/internal/omorpc"
)

// engineFor resolves the engine that runs chatID and records it for the
// chat's later provider calls. A per-user engine gets its own event loop the
// first time a chat resolves to it.
func (m *Manager) engineFor(ctx context.Context, chatID string) (Engine, error) {
	if m.cfg.EngineFor == nil {
		return Engine{Client: m.cfg.Client, DialAttach: m.cfg.DialAttach}, nil
	}
	engine, err := m.cfg.EngineFor(ctx, chatID)
	if err != nil {
		return Engine{}, err
	}
	m.mu.Lock()
	m.chatEngines[chatID] = engine.Client
	_, watched := m.engines[engine.Client]
	watch := !watched && !m.closed && engine.Client != m.cfg.Client
	if watch {
		m.engineTags++
		m.engines[engine.Client] = "engine-" + strconv.FormatUint(m.engineTags, 10) + "/"
		m.eventWG.Add(1)
	}
	m.mu.Unlock()
	if watch {
		go m.engineEventLoop(engine.Client, engine.Done)
		m.observeEpochChanges(engine.Client)
	}
	return engine, nil
}

func (e Engine) release() {
	if e.Release != nil {
		e.Release()
	}
}

// retireEngine forgets a retired engine; its sessions lose their epochs and
// are invalidated like any other provider loss.
func (m *Manager) retireEngine(client *omorpc.Client) {
	m.mu.Lock()
	delete(m.engines, client)
	m.mu.Unlock()
	m.invalidateDisconnectedEpochs()
}

// routeKeyLocked qualifies a provider route with its engine: every engine
// mints its own epoch-local handles, so two engines hand out the same ones.
// The default engine keeps unqualified keys. Manager.mu is held.
func (m *Manager) routeKeyLocked(engine *omorpc.Client, route string) string {
	return m.engines[engine] + route
}

// engineForEpochLocked names the per-user engine whose live connection is
// token, or the default client. Manager.mu is held.
func (m *Manager) engineForEpochLocked(token omorpc.EpochToken) *omorpc.Client {
	for engine := range m.engines {
		if engine.EpochCurrent(token) {
			return engine
		}
	}
	return m.cfg.Client
}

func (m *Manager) clientForEpoch(token omorpc.EpochToken) *omorpc.Client {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.engineForEpochLocked(token)
}

func (m *Manager) engineForChat(chatID string) *omorpc.Client {
	m.mu.Lock()
	defer m.mu.Unlock()
	if engine := m.chatEngines[chatID]; engine != nil {
		return engine
	}
	return m.cfg.Client
}

func (m *Manager) engineTag(engine *omorpc.Client) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.engines[engine]
}

// routeKey is the session's byRoute and routeCleanup key.
func (s *Session) routeKey() string { return s.engineTag + s.routingID }

// EngineActive reports whether any chat on engine still needs it: an attached
// subscriber, a running turn, compaction or unresolved send, messages queued
// in the engine or in backlog, or running task children.
func (m *Manager) EngineActive(engine *omorpc.Client, backlog func(chatID string) bool) bool {
	m.mu.Lock()
	chats := make([]string, 0, len(m.chatEngines))
	for chatID, bound := range m.chatEngines {
		if bound == engine {
			chats = append(chats, chatID)
		}
	}
	sessions := make([]*Session, 0, len(chats))
	for _, s := range m.byChat {
		if s.engine == engine {
			sessions = append(sessions, s)
		}
	}
	m.mu.Unlock()
	for _, chatID := range chats {
		if backlog(chatID) {
			return true
		}
	}
	for _, s := range sessions {
		s.lifecycleMu.Lock()
		active := !s.closed && (s.broadcast.count() != 0 || s.activeLocked() || s.recoveryWorkLocked() ||
			s.engineQueue.PendingMessageCount > 0 || s.childWorkRunningLocked() ||
			(s.sendOwner != nil && s.sendOwner.activeDetached.Load() != 0))
		s.lifecycleMu.Unlock()
		if active {
			return true
		}
	}
	return false
}

func (s *Session) childWorkRunningLocked() bool {
	task, dag := s.taskDigest, s.dagDigest
	return (task != nil && (task.RunningCount > 0 || task.AgentRunningCount > 0)) ||
		(dag != nil && (dag.RunningCount > 0 || dag.AgentRunningCount > 0))
}

// RouteCleanupDone is Manager.RouteCleanupDone for this session's route.
func (s *Session) RouteCleanupDone() <-chan struct{} {
	return s.manager.RouteCleanupDone(s.routeKey())
}
