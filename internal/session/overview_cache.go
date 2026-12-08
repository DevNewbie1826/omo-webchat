package session

import (
	"encoding/json"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/omorpc"
)

const (
	maxOverviewCacheEntries = 256
	overviewSubscriberQueue = 64
)

type overviewCacheEntry struct {
	liveRevision    liveRevision
	epoch           omorpc.EpochToken
	retired         bool
	snapshots       map[string]json.RawMessage
	activityContent activityContentCache
	oversized       map[string]bool
	task            *TaskDigest
	dag             *DagDigest
	dagSnapshots    dagSnapshotCache
	taskSnapshots   taskSnapshotCache
	used            uint64
}

type overviewUpdate struct {
	summary  Summary
	overflow bool
}

type overviewSubscriber struct {
	onSnapshot func(Summary, bool)
	visible    func(Summary) bool
	// lostHidden carries an overflow flag from a filtered-out update to the
	// next visible one. Only run touches it.
	lostHidden bool
	allLive    bool
	sessionIDs map[string]struct{}
	queue      chan overviewUpdate
	stop       chan struct{}
	mu         sync.Mutex
	published  overviewPublications
}

func (s *overviewSubscriber) run() {
	for {
		select {
		case <-s.stop:
			return
		default:
		}
		select {
		case <-s.stop:
			return
		case update := <-s.queue:
			if !s.visible(update.summary) {
				s.lostHidden = s.lostHidden || update.overflow
				continue
			}
			s.onSnapshot(update.summary, update.overflow || s.lostHidden)
			s.lostHidden = false
		}
	}
}

// SubscribeActivity atomically registers an activity observer and captures
// its filtered initial snapshot. Delivery is serialized per observer through
// a bounded latest-value queue, so subscriber code never runs on the manager
// event loop. overflow reports loss at this manager hand-off queue.
//
// visible decides, for the initial snapshot and every update, whether the
// observer may see a summary; a nil visible shows nothing. It is called
// without any manager lock held, so it may consult other stores.
func (m *Manager) SubscribeActivity(allLive bool, sessionIDs []string, visible func(Summary) bool, onSnapshot func(Summary, bool)) ([]Summary, func()) {
	if onSnapshot == nil {
		return nil, func() {}
	}
	if visible == nil {
		visible = func(Summary) bool { return false }
	}
	ids := make(map[string]struct{}, len(sessionIDs))
	for _, id := range sessionIDs {
		ids[id] = struct{}{}
	}
	sub := &overviewSubscriber{onSnapshot: onSnapshot, visible: visible, allLive: allLive, sessionIDs: ids, queue: make(chan overviewUpdate, overviewSubscriberQueue), stop: make(chan struct{})}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		close(sub.stop)
		return nil, func() {}
	}
	initial := make([]Summary, 0, len(m.overviewCurrent))
	for _, snapshot := range m.projectedOverviewLocked() {
		if sub.matches(snapshot) {
			if m.overviewDurableLiveLocked(snapshot.DurableSessionID) {
				sub.published.ids.Pin(snapshot.DurableSessionID)
			}
			sub.published.project(snapshot)
			initial = append(initial, snapshot)
		}
	}
	m.overviewSubscriberID++
	id := m.overviewSubscriberID
	m.overviewSubscribers[id] = sub
	m.mu.Unlock()

	initial = slices.DeleteFunc(initial, func(snapshot Summary) bool { return !visible(snapshot) })
	for i := range initial {
		initial[i] = cloneSummary(initial[i])
	}
	sort.Slice(initial, func(i, j int) bool { return initial[i].ChatID < initial[j].ChatID })
	go sub.run()

	var once bool
	return initial, func() {
		m.mu.Lock()
		if !once {
			once = true
			if m.overviewSubscribers[id] == sub {
				delete(m.overviewSubscribers, id)
				close(sub.stop)
			}
		}
		m.mu.Unlock()
	}
}

// SubscribeOverview registers an observer for all subsequent snapshots.
func (m *Manager) SubscribeOverview(onSnapshot func(Summary)) func() {
	_, unsubscribe := m.SubscribeActivity(true, nil, func(Summary) bool { return true }, func(snapshot Summary, _ bool) { onSnapshot(snapshot) })
	return unsubscribe
}

func (s *overviewSubscriber) matches(snapshot Summary) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.allLive {
		return true
	}
	if _, observed := s.published.ids.Get(snapshot.DurableSessionID); observed {
		return true
	}
	for _, id := range [...]string{snapshot.ChatID, snapshot.DurableSessionID, snapshot.ReplacesSessionID} {
		if _, ok := s.sessionIDs[id]; ok && id != "" {
			return true
		}
	}
	return false
}

// updateOverviewLocked stores immutable current state and evaluates filters.
// Delivery only enqueues bounded hand-offs; subscriber callbacks run separately.
func (m *Manager) updateOverviewLocked(snapshot *Summary) []*overviewSubscriber {
	*snapshot = m.projectOverviewLocked(*snapshot)
	if snapshot.ChatID == "" {
		return nil
	}
	m.syncOverviewEvidenceLocked(snapshot.DurableSessionID)
	*snapshot = m.overviewPrevious.project(*snapshot)
	if snapshot.ReplacesSessionID != "" &&
		m.overviewRemapUnverifiedLocked(snapshot.ReplacesSessionID, snapshot.DurableSessionID) {
		snapshot.ReplacesSessionID = ""
	}
	for id, previous := range m.overviewCurrent {
		if snapshot.DurableSessionID != "" && previous.DurableSessionID == snapshot.DurableSessionID {
			if id != snapshot.ChatID {
				delete(m.overviewCurrent, id)
			}
		}
	}
	if m.overviewCurrent == nil {
		m.overviewCurrent = make(map[string]Summary)
	}
	m.overviewCurrent[snapshot.ChatID] = *snapshot
	matched := make([]*overviewSubscriber, 0, len(m.overviewSubscribers))
	for _, sub := range m.overviewSubscribers {
		if sub.matches(*snapshot) {
			// Capture the exposed owner while Manager.mu is held. Delivery from
			// the event loop may occur later, after another projection.
			sub.mu.Lock()
			previous, known := sub.published.ids.Get(snapshot.DurableSessionID)
			if known && previous != snapshot.ChatID &&
				m.overviewRemapUnverifiedLocked(previous, snapshot.DurableSessionID) {
				if snapshot.invalidRemaps == nil {
					snapshot.invalidRemaps = make(map[string]bool)
				}
				snapshot.invalidRemaps[previous] = true
			}
			sub.mu.Unlock()
			matched = append(matched, sub)
		}
	}
	return matched
}

func deliverOverview(subscribers []*overviewSubscriber, snapshot Summary) {
	for _, sub := range subscribers {
		sub.mu.Lock()
		update := overviewUpdate{summary: cloneSummary(sub.published.project(snapshot))}
		if snapshot.invalidRemaps[update.summary.ReplacesSessionID] {
			update.summary.ReplacesSessionID = ""
		}
		sub.mu.Unlock()
		select {
		case sub.queue <- update:
			continue
		default:
		}
		select {
		case <-sub.queue:
		default:
		}
		update.overflow = true
		select {
		case sub.queue <- update:
		default:
		}
	}
}

func (m *Manager) notifySessionOverviewLocked(s *Session) {
	m.notifySessionOverviewUpdateLocked(s, false)
}

func (m *Manager) notifySessionActivityLocked(s *Session) {
	m.notifySessionOverviewUpdateLocked(s, true)
}

func (m *Manager) notifySessionOverviewUpdateLocked(s *Session, activityOnly bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	// Route removal is the epoch invalidation barrier. Because the caller holds
	// lifecycleMu, this check and publication preserve the global lock order and
	// cannot race a completed detach back into overviewCurrent.
	registered := m.byRoute[s.routeKey()] == s
	if _, dead := m.invalidatedEpochs[s.epoch]; dead {
		registered = false
	}
	if !registered {
		return
	}
	if previous := m.overviewCurrent[s.chatID]; activityOnly && previous.Active == s.activeLocked() {
		return
	}
	snapshot := cloneSummary(s.summaryLocked())
	// Keep enqueueing inside the route barrier: a delayed active hand-off must
	// never follow the inactive hand-off from epoch/session retirement.
	subscribers := m.updateOverviewLocked(&snapshot)
	m.syncBoundOverviewRevisionLocked(s, snapshot)
	deliverOverview(subscribers, snapshot)
}

// removeOverviewLocked clears the running indicator before retiring its row.
// Manager.mu serializes this bounded enqueue with replacement publication.
func (m *Manager) removeOverviewLocked(chatID string) {
	if snapshot, ok := m.overviewCurrent[chatID]; ok && snapshot.Active {
		revision := liveRevision{values: snapshot.LiveValues(), active: snapshot.Active, title: snapshot.Title, initialized: true}
		snapshot.Active = false
		snapshot = revision.project(snapshot, time.Now().UnixMilli())
		subscribers := m.updateOverviewLocked(&snapshot)
		deliverOverview(subscribers, snapshot)
	}
	delete(m.overviewCurrent, chatID)
}

func cloneSummary(snapshot Summary) Summary {
	snapshot.ActivityPair.Task = append(json.RawMessage(nil), snapshot.ActivityPair.Task...)
	snapshot.ActivityPair.Dag = append(json.RawMessage(nil), snapshot.ActivityPair.Dag...)
	snapshot.TaskDigest = cloneTaskDigest(snapshot.TaskDigest)
	snapshot.DagDigest = cloneDagDigest(snapshot.DagDigest)
	return snapshot
}

func decodeOverviewEvent(ev *omorpc.Event) (string, string, json.RawMessage, bool) {
	if ev == nil || ev.Type != "extension_event" {
		return "", "", nil, false
	}
	var raw struct {
		Name string          `json:"name"`
		Data json.RawMessage `json:"data"`
	}
	if json.Unmarshal(ev.Raw, &raw) != nil || (raw.Name != activitySnapshotOrder[0] && raw.Name != activitySnapshotOrder[1]) || len(raw.Data) == 0 {
		return "", "", nil, false
	}
	var parent struct {
		ParentSessionID string `json:"parent_session_id"`
	}
	_ = json.Unmarshal(raw.Data, &parent)
	durableID := parent.ParentSessionID
	if durableID == "" {
		durableID = ev.SessionID
	}
	if durableID == "" {
		return "", "", nil, false
	}
	return durableID, raw.Name, raw.Data, true
}

// ingestEpochEvent resolves direct routes first, then durable identity. The
// latter keeps delayed events from retired routing handles attached to the one
// stable chat row. A token that crossed detachEpoch's barrier is rejected.
func (m *Manager) ingestEpochEvent(epoch omorpc.EpochToken, ev *omorpc.Event) (*Session, Summary, []*overviewSubscriber) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, dead := m.invalidatedEpochs[epoch]; dead {
		return nil, Summary{}, nil
	}
	if durableID, _, _, ok := decodeOverviewEvent(ev); ok && m.deletingDurable[durableID] != 0 {
		return nil, Summary{}, nil
	}
	if s := m.byRoute[m.routeKeyLocked(m.engineForEpochLocked(epoch), ev.SessionID)]; s != nil && s.epoch == epoch {
		return s, Summary{}, nil
	}
	if durableID, _, _, ok := decodeOverviewEvent(ev); ok {
		if byDurable := m.byDurableEpoch[epoch]; byDurable != nil {
			if binding := byDurable[durableID]; binding != nil && binding.session != nil {
				return binding.session, Summary{}, nil
			}
		}
	}
	snapshot, subscribers := m.ingestUnboundOverviewLocked(epoch, ev)
	// Acquisition publishes the replacement under this same mutex. Enqueue
	// the provisional snapshot before releasing it, not in the event loop's
	// later hand-off, which may resume after an active replacement is sent.
	deliverOverview(subscribers, snapshot)
	return nil, snapshot, nil
}

// ingestUnboundOverviewLocked records one unbound task/dag snapshot. The
// caller holds Manager.mu and has already proved no route is bound in epoch.
func (m *Manager) ingestUnboundOverviewLocked(epoch omorpc.EpochToken, ev *omorpc.Event) (Summary, []*overviewSubscriber) {
	durableID, name, data, ok := decodeOverviewEvent(ev)
	if !ok {
		return Summary{}, nil
	}
	if m.deletingDurable[durableID] != 0 {
		return Summary{}, nil
	}
	entry := m.overviewCache[durableID]
	if entry == nil || entry.epoch != epoch {
		retired := entry != nil && entry.retired
		entry = &overviewCacheEntry{epoch: epoch, snapshots: make(map[string]json.RawMessage), oversized: make(map[string]bool), retired: retired}
		m.overviewCache[durableID] = entry
		m.syncOverviewEvidenceLocked(durableID)
	}
	m.overviewClock++
	entry.used = m.overviewClock
	if _, retired := m.retirement.Get(durableID); retired {
		entry.retired = true
		m.retirement.Pin(durableID)
	}
	switch name {
	case activitySnapshotOrder[0]:
		accepted := entry.taskSnapshots.merge(data, entry.snapshots[name], entry.task)
		entry.snapshots[name] = accepted.replay
		entry.oversized[name] = accepted.oversized
		entry.task = accepted.digest
	case activitySnapshotOrder[1]:
		accepted, err := entry.dagSnapshots.merge(data, entry.snapshots[name], entry.dag)
		if err != nil {
			return Summary{}, nil
		}
		entry.snapshots[name] = accepted.replay
		entry.oversized[name] = accepted.oversized
		entry.dag = accepted.digest
		entry.taskSnapshots.observe(accepted.accepted)
		reconcileOverviewEntry(entry)
	}
	refreshOverviewExactCounts(entry)
	entry.activityContent.refresh(m, entry.snapshots, entry.oversized, &entry.taskSnapshots, &entry.dagSnapshots)
	m.evictOverviewLRULocked()
	snapshot := Summary{ChatID: durableID, DurableSessionID: durableID}
	subscribers := m.updateOverviewLocked(&snapshot)
	return snapshot, subscribers
}

// ApplyChatTitle republishes cached unbound rows under a stored chat's new
// name, so a rename is visible to REST and to a new WS subscription's
// initial snapshot without waiting for the next engine snapshot. The title
// is projected like any activity change and therefore advances the freshness
// revision. Rows owned by a live session are skipped: SetSessionName owns
// their title and its own publication.
func (m *Manager) ApplyChatTitle(chatID, _ string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return
	}
	owner := m.byChat[chatID]
	if owner != nil && m.byRoute[owner.routeKey()] == owner {
		return
	}
	for durableID := range m.overviewCache {
		snapshot := m.projectOverviewLocked(Summary{ChatID: durableID, DurableSessionID: durableID})
		if snapshot.ChatID != chatID {
			continue
		}
		subscribers := m.updateOverviewLocked(&snapshot)
		deliverOverview(subscribers, snapshot)
	}
}

func reconcileOverviewEntry(entry *overviewCacheEntry) {
	name := activitySnapshotOrder[0]
	raw, digest, changed := entry.taskSnapshots.reconcile(entry.snapshots[name], entry.task)
	if !changed {
		return
	}
	entry.task = digest
	if len(raw) > maxActivitySnapshotBytes {
		entry.taskSnapshots.oversized = true
		entry.oversized[name] = true
		raw = nil
	}
	entry.snapshots[name] = raw
}

func (m *Manager) evictOverviewLRULocked() {
	for len(m.overviewCache) > maxOverviewCacheEntries {
		var oldestID string
		var oldest uint64
		for id, entry := range m.overviewCache {
			if oldestID == "" || entry.used < oldest {
				oldestID, oldest = id, entry.used
			}
		}
		if m.overviewCache[oldestID].retired {
			m.recordRetirementLocked(oldestID)
		}
		delete(m.overviewCache, oldestID)
		m.syncOverviewEvidenceLocked(oldestID)
		m.syncRetirementResidencyLocked(oldestID)
		m.removeDurableOverviewLocked(oldestID)
	}
}

// mergeOverviewIntoSessionLocked transfers cached child state while the
// caller holds Session.lifecycleMu followed by Manager.mu. That ordering makes
// route publication and cache eviction one atomic event-loop transition.
// Both production callers in acquire pass a fresh newSession, before releasing
// its route publication lock. Even checked initialization is still unpublished:
// provider DAG events reach the overview cache, not this destination. Therefore
// transfer has no destination incumbent to compare and moves the accepted state
// together with its freshness; subsequent bound dispatch uses the shared policy.
func (m *Manager) mergeOverviewIntoSessionLocked(s *Session) (Summary, []*overviewSubscriber) {
	delete(m.overviewCurrent, s.chatID)
	m.activateIdentityLocked(s)

	entry := m.overviewCache[s.durableID]
	if entry == nil {
		// Establish incarnation authority even for an idle same-durable rebind.
		// No task or run event is required to announce the replacement.
		snapshot := cloneSummary(s.summaryLocked())
		subscribers := m.updateOverviewLocked(&snapshot)
		m.syncBoundOverviewRevisionLocked(s, snapshot)
		return snapshot, subscribers
	}
	delete(m.overviewCache, s.durableID)
	m.syncOverviewEvidenceLocked(s.durableID)
	m.syncRetirementResidencyLocked(s.durableID)
	if entry.epoch == s.epoch {
		s.liveRevision = entry.liveRevision
		s.taskDigest = cloneTaskDigest(entry.task)
		s.dagDigest = cloneDagDigest(entry.dag)
		s.dagSnapshots = entry.dagSnapshots
		s.taskSnapshots = entry.taskSnapshots
		s.activityContent = entry.activityContent
		for _, name := range activitySnapshotOrder {
			s.activityOversized[name] = entry.oversized[name]
			if data := entry.snapshots[name]; len(data) > 0 {
				s.activitySnapshots[name] = append(json.RawMessage(nil), data...)
				s.publishLocked(s.replayActivityFrameLocked(name, data))
			}
		}
		if entry.oversized[activitySnapshotOrder[1]] {
			delete(s.activitySnapshots, activitySnapshotOrder[1])
		}
	}
	// This replacement is the remap signal for subscribers that observed the
	// provisional durable-keyed row before its stable chat identity was known.
	snapshot := cloneSummary(s.summaryLocked())
	subscribers := m.updateOverviewLocked(&snapshot)
	m.syncBoundOverviewRevisionLocked(s, snapshot)
	return snapshot, subscribers
}
