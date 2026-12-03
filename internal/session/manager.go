package session

// Lock order: Session.lifecycleMu -> Manager.mu -> broadcaster.mu.
// No mutex in that order is held across RPC or cursor-store I/O. Per-chat
// work is serialized by an independent single-flight permit.

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/fileid"
	"github.com/DevNewbie1826/omo-webchat/internal/omorpc"
)

type keyedFlight struct {
	mu      sync.Mutex
	flights map[string]*chatFlight
	// Optional observer for deterministic FIFO interleaving tests, under mu.
	onQueued func(string)
}
type chatFlight struct {
	owned   bool
	waiters []*chatWaiter
}

type chatWaiter struct {
	ready   chan struct{}
	granted bool
}

// enter serializes operations for one chat in explicit FIFO order. Waiting is
// cancellable, and enqueue can reserve recovery's position before the current
// owner hands the chat to another transport operation.
func (k *keyedFlight) enter(ctx context.Context, key string) (func(), error) {
	waiter := &chatWaiter{ready: make(chan struct{})}
	k.mu.Lock()
	if k.flights == nil {
		k.flights = make(map[string]*chatFlight)
	}
	x := k.flights[key]
	if x == nil {
		x = &chatFlight{}
		k.flights[key] = x
	}
	if !x.owned && len(x.waiters) == 0 {
		x.owned = true
		waiter.granted = true
		close(waiter.ready)
	} else {
		x.waiters = append(x.waiters, waiter)
		if k.onQueued != nil {
			k.onQueued(key)
		}
	}
	k.mu.Unlock()

	select {
	case <-waiter.ready:
		var once sync.Once
		return func() { once.Do(func() { k.release(key, x) }) }, nil
	case <-ctx.Done():
		k.mu.Lock()
		if waiter.granted {
			k.mu.Unlock()
			k.release(key, x)
		} else {
			for i, queued := range x.waiters {
				if queued == waiter {
					x.waiters = append(x.waiters[:i], x.waiters[i+1:]...)
					break
				}
			}
			if !x.owned && len(x.waiters) == 0 {
				delete(k.flights, key)
			}
			k.mu.Unlock()
		}
		return nil, ctx.Err()
	}
}

func (k *keyedFlight) release(key string, x *chatFlight) {
	k.mu.Lock()
	if len(x.waiters) == 0 {
		x.owned = false
		delete(k.flights, key)
		k.mu.Unlock()
		return
	}
	next := x.waiters[0]
	x.waiters = x.waiters[1:]
	next.granted = true
	close(next.ready)
	k.mu.Unlock()
}

func (k *keyedFlight) enqueue(key string, run func()) {
	waiter := &chatWaiter{ready: make(chan struct{})}
	k.mu.Lock()
	if k.flights == nil {
		k.flights = make(map[string]*chatFlight)
	}
	x := k.flights[key]
	if x == nil {
		x = &chatFlight{}
		k.flights[key] = x
	}
	if !x.owned && len(x.waiters) == 0 {
		x.owned = true
		waiter.granted = true
		close(waiter.ready)
	} else {
		x.waiters = append(x.waiters, waiter)
	}
	k.mu.Unlock()
	go func() {
		<-waiter.ready
		defer k.release(key, x)
		run()
	}()
}

const (
	maxSlotGenerations    = 1024
	maxRetiringRoutes     = 1024
	maxIdentityTombstones = 256
	cleanupDrainTimeout   = 5 * time.Second
)

type generationRecord struct {
	chatID     string
	generation uint64
}

type retiringRecord struct {
	chatID string
	route  retiringRoute
}

type retiringRoute struct {
	route string
	epoch omorpc.EpochToken
}

type durableEpochBinding struct {
	session *Session
	chatID  string
}

// SetQueueCallbacks connects the server-owned queue lifecycle before sessions are acquired.
func (m *Manager) SetQueueCallbacks(onSettled, onQueueUpdate func(string, *Session)) {
	m.cfg.OnRunSettled = onSettled
	m.cfg.OnQueueUpdate = onQueueUpdate
}

// SetSessionReconciler installs the transport hook invoked once per chat
// after a recovered connection epoch is established, for every session the
// manager still owns whose route died with the lost epoch and that still
// holds a live subscriber or in-flight work. The callback runs while the
// manager holds that chat's per-chat flight, so a transparent recovery
// acquisition may preserve its FIFO position
// (ResumeInitializedCheckedAndRunInFlight). Durable identities retired
// through RetireIdentity are never offered.
func (m *Manager) SetSessionReconciler(reconcile func(chatID string, stale *Session)) {
	m.mu.Lock()
	m.sessionReconciler = reconcile
	m.mu.Unlock()
}

type durableTombstoneRecord struct {
	epoch   omorpc.EpochToken
	durable string
	binding *durableEpochBinding
}

type Manager struct {
	cfg        Config
	instanceID string

	durableChatResolver   DurableChatResolver
	chats                 keyedFlight
	mu                    sync.Mutex
	byChat                map[string]*Session
	byRoute               map[string]*Session
	routeCleanup          map[string]chan struct{}
	operationOwners       map[string]*sendOperationOwner
	byDurableEpoch        map[omorpc.EpochToken]map[string]*durableEpochBinding
	durableTombstones     []durableTombstoneRecord
	durableToChat         map[string]string
	retiredDurable        map[string]struct{} // view of retirement.values for existing package readers
	retirement            residencyLRU[struct{}]
	deletingDurable       map[string]int
	invalidatedEpochs     map[omorpc.EpochToken]struct{}
	epochIngestions       map[omorpc.EpochToken]int
	attachClients         map[omorpc.EpochToken]*omorpc.Client
	engines               map[*omorpc.Client]string // per-user engine clients with an event loop -> route-key tag; never the default Client
	engineTags            uint64
	chatEngines           map[string]*omorpc.Client // engine each chat was last acquired on
	mainAttachedResiduals map[retiringRoute]struct{}
	retiringByChat        map[string]map[retiringRoute]struct{}
	retiringFIFO          []retiringRecord
	slotGeneration        map[string]uint64
	slotGenerationFIFO    []generationRecord
	generation            uint64
	closed                bool
	done                  chan struct{}
	shutdownCtx           context.Context
	shutdownCancel        context.CancelFunc
	closeOnce             sync.Once
	acquireWG             sync.WaitGroup
	cleanupWG             sync.WaitGroup
	eventWG               sync.WaitGroup
	sessionReconciler     func(chatID string, stale *Session)
	openCleanupExpired    chan struct{}
	// retiredRoutes records provider route handles retired by open
	// recovery, scoped to the connection epoch that minted them.
	// Publication of a retired handle is refused even after its
	// epoch-bound close settles: an acquire that already issued its open
	// before recovery won admission must never publish the retired route.
	// Handles are only unique within one provider process lifetime, so the
	// epoch scope keeps a restarted provider's reused handle from
	// inheriting the dead epoch's retirement, and epoch death drops the
	// dead epoch's entries. The registry is admission-bounded
	// (Config.RetiredRouteLimit): at the bound recovery refuses new
	// retirements rather than evicting protection a publisher may need.
	retiredRoutes map[retiringRoute]struct{}
	// noticeJournals retains each chat's durable notices for attach-time
	// replay. Journals are keyed by chat ID and deliberately outlive the
	// Session (including idle provider eviction); only identity retirement
	// (chat deletion) drops them.
	noticeJournals map[string]*noticeJournal
	// nidGeneration qualifies every stamped notice nid with this manager
	// instance's lifetime, so an identity issued here is never re-issued by
	// a later instance over the same directory, even after a failed save.
	nidGeneration int64
	pendingOpen   map[string]chan struct{}
	openSlots     chan struct{}
	// openSettled broadcasts detached-open settlement: the channel is
	// closed and replaced under m.mu each time a retained detached open
	// releases its slot, so waiters observe settlement without polling.
	openSettled           chan struct{}
	overviewCache         map[string]*overviewCacheEntry
	daemonSessions        map[string]daemonSession
	overviewCurrent       map[string]Summary
	overviewOwners        residencyLRU[string]
	overviewExposed       residencyLRU[overviewExposure]
	overviewPrevious      overviewPublications
	overviewClock         uint64
	overviewRevisionClock int64
	overviewSubscribers   map[uint64]*overviewSubscriber
	overviewSubscriberID  uint64
}

func NewManager(cfg Config) *Manager {
	if cfg.IdleAfter == 0 {
		cfg.IdleAfter = DefaultIdleAfter
	}
	if cfg.QueueSize == 0 {
		cfg.QueueSize = DefaultQueueSize
	}
	if cfg.RetryAttempts == 0 {
		cfg.RetryAttempts = DefaultRetryAttempt
	}
	if cfg.RetryBackoff == 0 {
		cfg.RetryBackoff = DefaultRetryBackoff
	}
	if cfg.CloseTimeout == 0 {
		cfg.CloseTimeout = DefaultCloseTimeout
	}
	if cfg.ConnectionWait == 0 {
		cfg.ConnectionWait = DefaultConnectionWait
	}
	if cfg.OpenRecoveryAfter == 0 {
		cfg.OpenRecoveryAfter = DefaultOpenRecoveryAfter
	}
	if cfg.OpenRecoveryAfter > 0 && cfg.OpenRecoveryAfter <= cfg.CloseTimeout {
		cfg.OpenRecoveryAfter = cfg.CloseTimeout + time.Second
	}
	if cfg.DetachedOpenLimit == 0 {
		cfg.DetachedOpenLimit = DefaultDetachedOpenLimit
	}
	if cfg.RetiredRouteLimit <= 0 {
		cfg.RetiredRouteLimit = DefaultRetiredRouteLimit
	}
	shutdownCtx, shutdownCancel := context.WithCancel(context.Background())
	m := &Manager{cfg: cfg, instanceID: rand.Text(), nidGeneration: time.Now().UnixNano(), byChat: make(map[string]*Session), byRoute: make(map[string]*Session), routeCleanup: make(map[string]chan struct{}), operationOwners: make(map[string]*sendOperationOwner), byDurableEpoch: make(map[omorpc.EpochToken]map[string]*durableEpochBinding), durableToChat: make(map[string]string), invalidatedEpochs: make(map[omorpc.EpochToken]struct{}), epochIngestions: make(map[omorpc.EpochToken]int), retiringByChat: make(map[string]map[retiringRoute]struct{}), slotGeneration: make(map[string]uint64), done: make(chan struct{}), shutdownCtx: shutdownCtx, shutdownCancel: shutdownCancel, openCleanupExpired: make(chan struct{}, 64), retiredRoutes: make(map[retiringRoute]struct{}), noticeJournals: make(map[string]*noticeJournal), pendingOpen: make(map[string]chan struct{}), openSlots: make(chan struct{}, cfg.DetachedOpenLimit), openSettled: make(chan struct{}), overviewCache: make(map[string]*overviewCacheEntry), overviewCurrent: make(map[string]Summary), overviewSubscribers: make(map[uint64]*overviewSubscriber)}
	m.attachClients = make(map[omorpc.EpochToken]*omorpc.Client)
	m.engines = make(map[*omorpc.Client]string)
	m.chatEngines = make(map[string]*omorpc.Client)
	m.mainAttachedResiduals = make(map[retiringRoute]struct{})
	m.retirement = newResidencyLRU[struct{}](maxIdentityTombstones)
	m.retiredDurable = m.retirement.values
	m.overviewOwners = newResidencyLRU[string](maxIdentityTombstones)
	m.overviewExposed = newResidencyLRU[overviewExposure](maxIdentityTombstones)
	m.overviewPrevious = overviewPublications{ids: newResidencyLRU[string](maxOverviewPublications)}
	m.durableChatResolver, _ = cfg.Store.(DurableChatResolver)
	if cfg.Client != nil {
		m.eventWG.Add(1)
		go m.eventLoop()
		m.observeEpochChanges(cfg.Client)
	}
	return m
}

// InstanceID identifies this manager for its lifetime.
func (m *Manager) InstanceID() string { return m.instanceID }

func (m *Manager) eventLoop() { m.engineEventLoop(m.cfg.Client, nil) }

// engineEventLoop ingests one engine client's events until the manager
// closes or the engine is retired.
func (m *Manager) engineEventLoop(client *omorpc.Client, retired <-chan struct{}) {
	defer m.eventWG.Done()
	backoff := time.Millisecond
	for {
		token, ch := client.CurrentEpoch()
		m.invalidateDisconnectedEpochs()
		m.observeEpoch(token)
		select {
		case <-m.done:
			return
		case <-retired:
			m.retireEngine(client)
			return
		case ev, ok := <-ch:
			if !ok {
				m.invalidateEpoch(token)
				// Epoch loss itself is reported through the client's epoch-change
				// notification, which owns proactive recovery. This loop still
				// discovers successors for reconciliation; exponential
				// closed-channel backoff avoids polling hot while still noticing
				// an epoch established by the next RPC within 250ms.
				timer := time.NewTimer(backoff)
				select {
				case <-m.done:
					timer.Stop()
					return
				case <-retired:
					timer.Stop()
					m.retireEngine(client)
					return
				case <-timer.C:
				}
				backoff *= 2
				if backoff > 250*time.Millisecond {
					backoff = 250 * time.Millisecond
				}
				continue
			}
			backoff = time.Millisecond
			m.ingestClientEvent(client, token, ev)
		}
	}
}

// observeEpochChanges subscribes the manager to the client's epoch
// transitions so a silent transport loss (one that fails no in-flight
// request) still reaches the recovery path. Loss triggers one proactive
// reconnect flight; establishment reconciles the tracked sessions the loss
// orphaned.
func (m *Manager) observeEpochChanges(client *omorpc.Client) {
	client.SetEpochChangeObserver(func(prev, next omorpc.EpochToken) {
		if next != (omorpc.EpochToken{}) {
			m.scheduleSessionReconciliation()
			return
		}
		m.triggerProactiveReconnect(client, prev)
	})
}

// scheduleSessionReconciliation offers every tracked session whose provider
// route died with a lost transport epoch — and that still holds a live
// subscriber or in-flight work — to the registered transport reconciler once
// a successor epoch is established. The reconciler transparently reopens the
// SAME durable session through the existing recovery acquisitions and rebinds
// its browser connection; a fresh session is never substituted, and identities
// retired through RetireIdentity are never resurrected. Each chat reconciles
// through its existing per-chat FIFO position, so automatic reconciliation,
// in-flight send recovery, and user requests share one recovery open per chat.
func (m *Manager) scheduleSessionReconciliation() {
	m.mu.Lock()
	retained := make([]*Session, 0, len(m.byChat))
	for _, s := range m.byChat {
		retained = append(retained, s)
	}
	m.mu.Unlock()
	candidates := make([]*Session, 0, 4)
	for _, s := range retained {
		// Tokens never become live again, so only dead-epoch routes need
		// reconciliation; a session invalidated on the live epoch (engine-side
		// eviction) keeps its existing user-query-driven recovery path.
		if s.epoch == (omorpc.EpochToken{}) || m.epochCurrent(s.epoch) {
			continue
		}
		// Never nest lifecycleMu under Manager.mu.
		s.lifecycleMu.Lock()
		worthy := !s.closed && (s.broadcast.count() != 0 || s.activeLocked() || s.recoveryWorkLocked() ||
			(s.sendOwner != nil && s.sendOwner.activeDetached.Load() != 0))
		resumable := !s.closed && s.resumable
		s.lifecycleMu.Unlock()
		if !worthy {
			continue
		}
		if !resumable {
			// The event observer may not have reconciled this epoch's loss
			// before the successor epoch was established. Drive the same
			// invalidation barrier it uses so this recovery window is not
			// missed; sessions already invalidated are untouched.
			m.invalidateEpoch(s.epoch)
			s.lifecycleMu.Lock()
			resumable = !s.closed && s.resumable
			s.lifecycleMu.Unlock()
			if !resumable {
				continue
			}
		}
		m.mu.Lock()
		retired := m.durableRetiredLocked(s.durableID)
		m.mu.Unlock()
		if retired {
			continue
		}
		candidates = append(candidates, s)
	}
	for _, s := range candidates {
		m.enqueueReconciliation(s.chatID, s)
	}
}

// enqueueReconciliation reserves the chat's FIFO position and revalidates the
// candidate while holding it: a user action, an in-flight send recovery, or a
// delete that acquired the flight first may have already settled the outcome.
func (m *Manager) enqueueReconciliation(chatID string, stale *Session) {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.cleanupWG.Add(1)
	m.mu.Unlock()
	m.chats.enqueue(chatID, func() {
		defer m.cleanupWG.Done()
		m.mu.Lock()
		reconcile := m.sessionReconciler
		current := m.byChat[chatID] == stale
		retired := m.durableRetiredLocked(stale.durableID)
		closed := m.closed
		m.mu.Unlock()
		if reconcile == nil || retired || closed || !current {
			return
		}
		stale.lifecycleMu.Lock()
		resumable := !stale.closed && stale.resumable
		stale.lifecycleMu.Unlock()
		// A recovery ahead of this flight may have already reopened the
		// durable session; only a still-resumable route needs the reconciler.
		if !resumable {
			return
		}
		reconcile(chatID, stale)
	})
}

// triggerProactiveReconnect re-establishes the transport after an epoch
// loss without waiting for the next user request, but only when the manager
// owns sessions worth recovering: retained sessions on the dead epoch that
// still hold live subscribers or in-flight work. Those sessions become
// resumable once the event observer reconciles the loss; a manager with
// nothing to recover stays passive and lets the next request drive
// reconnection.
func (m *Manager) triggerProactiveReconnect(client *omorpc.Client, lost omorpc.EpochToken) {
	if lost == (omorpc.EpochToken{}) {
		return
	}
	m.mu.Lock()
	retained := make([]*Session, 0, len(m.byChat))
	for _, s := range m.byChat {
		retained = append(retained, s)
	}
	m.mu.Unlock()
	worthy := false
	for _, s := range retained {
		if s.epoch != lost {
			continue
		}
		// Never nest lifecycleMu under Manager.mu.
		s.lifecycleMu.Lock()
		worthy = !s.closed && (s.broadcast.count() != 0 || s.activeLocked() || s.recoveryWorkLocked() ||
			(s.sendOwner != nil && s.sendOwner.activeDetached.Load() != 0))
		s.lifecycleMu.Unlock()
		if worthy {
			break
		}
	}
	if !worthy {
		return
	}
	// Register under Manager.mu so CloseAll either observes this goroutine
	// in its cleanup drain or has already flipped m.closed for the check
	// above to reject a later loss.
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.cleanupWG.Add(1)
	m.mu.Unlock()
	go func() {
		defer m.cleanupWG.Done()
		// One flight per loss; the client's single-flight reconnect bounds
		// the dial budget, and manager shutdown cancels the wait.
		if err := client.EnsureConnected(m.shutdownCtx); err != nil && !errors.Is(err, context.Canceled) {
			slog.Warn("proactive transport recovery failed", "error", err)
			// Establish the loss publication barrier first, even if the event
			// observer has not drained this epoch yet. Terminal failure must
			// follow provider_disconnected, never precede it.
			m.invalidateEpoch(lost)
			for _, s := range retained {
				if s.epoch != lost {
					continue
				}
				m.mu.Lock()
				current := m.byChat[s.chatID] == s && !m.closed
				retired := m.durableRetiredLocked(s.durableID)
				m.mu.Unlock()
				if !current || retired {
					continue
				}
				s.lifecycleMu.Lock()
				if !s.closed && s.resumable {
					s.publishLocked(Frame{Kind: FrameError, SessionID: s.durableID, Data: ErrorInfo{
						Code: "reconnect_exhausted", Message: "provider reconnection failed; please retry",
					}})
				}
				s.lifecycleMu.Unlock()
			}
		}
	}()
}

// invalidateDisconnectedEpochs reconciles retained ownership, not just the
// client's latest snapshot: CurrentEpoch can already be zero (or a successor)
// when the observer first starts or returns from dispatch. Snapshot the stream
// before reconciliation so a disconnect after these checks still closes the
// stream selected by this iteration.
func (m *Manager) invalidateDisconnectedEpochs() {
	m.mu.Lock()
	epochs := make(map[omorpc.EpochToken]struct{})
	// A restarted daemon can overwrite a route with another chat's holder.
	// byChat retains ownership even when that routing index no longer does.
	retained := make([]*Session, 0, len(m.byChat))
	for _, s := range m.byChat {
		retained = append(retained, s)
	}
	for _, s := range m.byRoute {
		epochs[s.epoch] = struct{}{}
	}
	for _, entry := range m.overviewCache {
		epochs[entry.epoch] = struct{}{}
	}
	m.mu.Unlock()
	for _, s := range retained {
		// Never nest lifecycleMu under Manager.mu. Resumable sessions remain
		// in byChat, but must not recreate an already-drained epoch barrier.
		s.lifecycleMu.Lock()
		if !s.closed && !s.resumable {
			epochs[s.epoch] = struct{}{}
		}
		s.lifecycleMu.Unlock()
	}
	for epoch := range epochs {
		// Do not compare against the earlier snapshot: acquisition may have
		// registered a live successor since then. Tokens never become live again.
		if !m.epochCurrent(epoch) {
			m.invalidateEpoch(epoch)
		}
	}
}

// invalidateEpoch only retires sessions opened on the token that died. A
// delayed failure from an older request therefore cannot invalidate sessions
// registered after reconnect.
func (m *Manager) invalidateEpoch(token omorpc.EpochToken) {
	all := m.detachEpoch(token)
	for _, s := range all {
		s.invalidate("provider_disconnected", "provider connection lost")
	}
}

// detachEpoch establishes the ingestion/publication barrier before session
// lifecycle invalidation. It deliberately does not take lifecycleMu, preserving
// the lifecycleMu -> Manager.mu lock order used by bound publication.
func (m *Manager) detachEpoch(token omorpc.EpochToken) []*Session {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.invalidatedEpochs[token] = struct{}{}
	all := make([]*Session, 0, len(m.byChat))
	for _, s := range m.byChat {
		if s.epoch == token {
			all = append(all, s)
			if m.byRoute[s.routeKey()] == s {
				delete(m.byRoute, s.routeKey())
			}
		}
	}
	delete(m.byDurableEpoch, token)
	// A dead epoch's retired routes can never match a handle minted by a
	// successor epoch; drop them so they cannot consume the admission bound.
	for route := range m.retiredRoutes {
		if route.epoch == token {
			delete(m.retiredRoutes, route)
		}
	}
	for route := range m.mainAttachedResiduals {
		if route.epoch == token {
			delete(m.mainAttachedResiduals, route)
		}
	}
	m.pruneDurableTombstonesLocked(token)
	for id, entry := range m.overviewCache {
		if entry.epoch == token {
			if entry.retired {
				m.recordRetirementLocked(id)
			}
			delete(m.overviewCache, id)
			m.syncOverviewEvidenceLocked(id)
			m.syncRetirementResidencyLocked(id)
			m.removeDurableOverviewLocked(id)
		}
	}
	for _, s := range all {
		m.syncOverviewEvidenceLocked(s.durableID)
		m.removeOverviewLocked(s.chatID)
	}
	return all
}

func (m *Manager) observeEpoch(token omorpc.EpochToken) {
	if token == (omorpc.EpochToken{}) {
		return
	}
	m.mu.Lock()
	for invalidated := range m.invalidatedEpochs {
		// Another engine's live epoch keeps its marker until that engine moves on.
		if invalidated != token && m.epochIngestions[invalidated] == 0 && m.engineForEpochLocked(invalidated) == m.cfg.Client {
			delete(m.invalidatedEpochs, invalidated)
		}
	}
	m.mu.Unlock()
}

func (m *Manager) beginEpochIngestion(token omorpc.EpochToken) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, invalidated := m.invalidatedEpochs[token]; invalidated {
		return false
	}
	m.epochIngestions[token]++
	return true
}

func (m *Manager) endEpochIngestion(token omorpc.EpochToken) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.epochIngestions[token] <= 1 {
		delete(m.epochIngestions, token)
		delete(m.invalidatedEpochs, token)
		return
	}
	m.epochIngestions[token]--
}

// bindIdentityLocked publishes one live durable identity and retires any old
// durable identity previously associated with the same chat. It deliberately
// cannot revive a permanently retired durable; only a validated session
// activation may do that. Manager.mu is held.
func (m *Manager) bindIdentityLocked(s *Session) {
	if m.durableRetiredLocked(s.durableID) {
		return
	}
	for durable, chatID := range m.durableToChat {
		if chatID == s.chatID && durable != s.durableID {
			m.retireDurableLocked(durable, chatID)
		}
	}
	m.durableToChat[s.durableID] = s.chatID
	m.syncOverviewEvidenceLocked(s.durableID)
	byDurable := m.byDurableEpoch[s.epoch]
	if byDurable == nil {
		byDurable = make(map[string]*durableEpochBinding)
		m.byDurableEpoch[s.epoch] = byDurable
	}
	byDurable[s.durableID] = &durableEpochBinding{session: s, chatID: s.chatID}
}

// activateIdentityLocked revives an identity only for a session whose acquire
// has passed the chat-generation and epoch checks and published its live route.
// Epoch invalidation removes that route before touching Session lifecycle state,
// so a stale invalidation-side publication cannot clear permanent retirement.
func (m *Manager) activateIdentityLocked(s *Session) {
	if m.byChat[s.chatID] == s && m.byRoute[s.routeKey()] == s {
		if _, invalidated := m.invalidatedEpochs[s.epoch]; !invalidated {
			m.retirement.Delete(s.durableID)
			if entry := m.overviewCache[s.durableID]; entry != nil {
				entry.retired = false
			}
		}
	}
	m.bindIdentityLocked(s)
}

// tombstoneSessionIdentityLocked drops the full Session reference while
// retaining a bounded same-epoch barrier against late child events.
func (m *Manager) tombstoneSessionIdentityLocked(s *Session) {
	byDurable := m.byDurableEpoch[s.epoch]
	if byDurable == nil {
		return
	}
	binding := byDurable[s.durableID]
	if binding == nil || binding.session != s {
		return
	}
	tombstone := &durableEpochBinding{chatID: s.chatID}
	byDurable[s.durableID] = tombstone
	m.durableTombstones = append(m.durableTombstones, durableTombstoneRecord{epoch: s.epoch, durable: s.durableID, binding: tombstone})
	for len(m.durableTombstones) > maxIdentityTombstones {
		old := m.durableTombstones[0]
		m.durableTombstones = m.durableTombstones[1:]
		if entries := m.byDurableEpoch[old.epoch]; entries != nil && entries[old.durable] == old.binding {
			delete(entries, old.durable)
			if len(entries) == 0 {
				delete(m.byDurableEpoch, old.epoch)
			}
		}
	}
}

func (m *Manager) pruneDurableTombstonesLocked(epoch omorpc.EpochToken) {
	kept := m.durableTombstones[:0]
	for _, record := range m.durableTombstones {
		if record.epoch != epoch {
			kept = append(kept, record)
		}
	}
	m.durableTombstones = kept
}

func (m *Manager) retireDurableLocked(durable, chatID string) {
	// A stale alias or duplicate stored cursor cannot retire another chat's
	// current activity or route. Ownership has the same precedence as reads.
	if current, _ := m.currentOverviewOwnerLocked(durable, ""); current != "" && current != chatID {
		if m.durableToChat[durable] == chatID {
			delete(m.durableToChat, durable)
			m.syncOverviewEvidenceLocked(durable)
		}
		return
	}
	delete(m.durableToChat, durable)
	m.removeDurableOverviewLocked(durable)
	delete(m.overviewCache, durable)
	m.syncOverviewEvidenceLocked(durable)
	for epoch, entries := range m.byDurableEpoch {
		if binding := entries[durable]; binding != nil && binding.chatID == chatID {
			delete(entries, durable)
			if len(entries) == 0 {
				delete(m.byDurableEpoch, epoch)
			}
		}
	}
	m.recordRetirementLocked(durable)
}

// durableRetiredLocked checks the resident cache before the non-resident
// retirement history. Both are protected by Manager.mu.
func (m *Manager) durableRetiredLocked(durable string) bool {
	if entry := m.overviewCache[durable]; entry != nil && entry.retired {
		return true
	}
	_, retired := m.retirement.Get(durable)
	return retired
}

// syncRetirementResidencyLocked protects cached or bound identities without
// charging them against the non-resident history.
func (m *Manager) syncRetirementResidencyLocked(durable string) {
	if _, recorded := m.retirement.Get(durable); !recorded {
		return
	}
	if m.overviewCache[durable] != nil {
		m.retirement.Pin(durable)
		return
	}
	for _, s := range m.byChat {
		if s.durableID == durable {
			m.retirement.Pin(durable)
			return
		}
	}
	m.retirement.Unpin(durable)
}

// Evidence outside residency and the latest distinct non-resident window may expire.
func (m *Manager) recordRetirementLocked(durable string) {
	if m.overviewCache[durable] != nil {
		m.retirement.Pin(durable)
		m.retirement.Put(durable, struct{}{})
		return
	}
	for _, s := range m.byChat {
		if s.durableID == durable {
			m.retirement.Pin(durable)
			m.retirement.Put(durable, struct{}{})
			return
		}
	}
	m.retirement.Unpin(durable)
	m.retirement.Put(durable, struct{}{})
}

func (m *Manager) retireChatIdentityLocked(chatID string) {
	delete(m.overviewCurrent, chatID)
	m.overviewExposed.Delete(chatID)
	for durable, mappedChat := range m.durableToChat {
		if mappedChat == chatID {
			m.retireDurableLocked(durable, chatID)
		}
	}
	var owned []string
	m.overviewOwners.Range(func(durable, owner string) {
		if owner == chatID {
			owned = append(owned, durable)
		}
	})
	for _, durable := range owned {
		m.retireDurableLocked(durable, chatID)
	}
}

func (m *Manager) retireSessionIdentityLocked(s *Session, bumpGeneration bool) {
	if m.byChat[s.chatID] == s {
		delete(m.byChat, s.chatID)
		m.syncOverviewEvidenceLocked(s.durableID)
		m.syncRetirementResidencyLocked(s.durableID)
		m.removeOverviewLocked(s.chatID)
		if bumpGeneration {
			m.bumpSlotGenerationLocked(s.chatID)
		}
	}
	if m.byRoute[s.routeKey()] == s {
		delete(m.byRoute, s.routeKey())
		m.syncOverviewEvidenceLocked(s.durableID)
	}
	m.tombstoneSessionIdentityLocked(s)
}

// RetireIdentity permanently forgets aliases for deleted chat metadata.
// The chat's notice journal is not detached from the map: it is transitioned
// to a terminal retired state and left installed as a tombstone, so every
// later lookup - from a publisher racing this retirement or holding the old
// pointer - lands on the dead journal and is refused, and no second journal
// can ever be created for the same pathname within this manager instance.
func (m *Manager) RetireIdentity(chatID string, durableIDs ...string) {
	m.mu.Lock()
	m.retireChatIdentityLocked(chatID)
	for _, durable := range durableIDs {
		if !m.durableRetiredLocked(durable) {
			m.retireDurableLocked(durable, chatID)
		}
	}
	delete(m.operationOwners, chatID)
	delete(m.chatEngines, chatID)
	journal := m.noticeJournals[chatID]
	if journal == nil {
		journal = &noticeJournal{dir: m.cfg.NoticeDir, chatID: chatID, loaded: true, retired: true}
		m.noticeJournals[chatID] = journal
	}
	m.mu.Unlock()
	// Retirement barrier: draining the writer and unlinking under the same
	// journal mutex means an in-flight save either renames before this
	// unlink, or is refused by the retired flag afterwards - it can never
	// resurrect the file. The map keeps the tombstone under m.mu, so an
	// admission cannot race this transition into a second live journal.
	journal.mu.Lock()
	journal.retired = true
	journal.ring = nil
	journal.sessions = nil
	if journal.dir != "" {
		if err := removeNoticeJournal(journal.dir, journal.chatID); err != nil {
			slog.Warn("failed to remove persisted notice journal", "chat_id", journal.chatID, "error", err)
		}
	}
	journal.mu.Unlock()
}

// ReplayBackpressureSubscriber lets a transport apply replay-specific write
// deadlines. EndReplay is called only after the terminal frame is delivered,
// or when the subscription stops.
type ReplayBackpressureSubscriber interface {
	BeginReplay()
	EndReplay()
}

type hydrationAttemptResetter interface {
	DiscardHydrationAttempt()
}

func hydrateForSubscriber(ctx context.Context, s *Session, path string, target *subscription, onValidated func() error) error {
	if target == nil {
		if onValidated != nil {
			return onValidated()
		}
		return nil
	}
	// Installed before the gate opens so the pendingLive drain can always
	// consult them; suppression is id-confirmed and occurrence-bound, so
	// without the pair every drained frame delivers as before.
	target.setReplayDedup(s.recentMessageEntryIDs)
	target.setMessageSeqSource(s.messageSeq.Load)
	target.beginReplay()
	return s.hydrateEntriesValidated(ctx, path, target, onValidated)
}

func discardHydrationAttempt(sub Subscriber) {
	if resetter, ok := sub.(hydrationAttemptResetter); ok {
		resetter.DiscardHydrationAttempt()
	}
}

// WaitForConnection waits for the shared RPC transport to become live, bounded
// by ConnectionWait so callers ride out an engine replacement without hanging
// behind a dead engine. A caller deadline shorter than the budget still wins.
func (m *Manager) WaitForConnection(ctx context.Context) error {
	waitCtx, cancel := context.WithTimeout(ctx, m.cfg.ConnectionWait)
	defer cancel()
	return m.cfg.Client.EnsureConnected(waitCtx)
}

func (m *Manager) Acquire(ctx context.Context, chat ChatRef, sub Subscriber) (*Session, bool, func(), error) {
	return m.acquire(ctx, chat, sub, nil, nil, nil, nil, false, false, false)
}

// AcquireInitialized keeps the per-chat flight through initialize, allowing a
// transport to publish its binding and complete initial state/history queries
// without cross-socket controls interleaving.
func (m *Manager) AcquireInitialized(ctx context.Context, chat ChatRef, sub Subscriber, initialize func(*Session, bool, func())) (*Session, bool, func(), error) {
	return m.acquire(ctx, chat, sub, initialize, nil, nil, nil, false, false, false)
}

// AcquireInitializedWithRecovery is AcquireInitialized with explicit authority
// to replace a quarantined in-place provider route.
func (m *Manager) AcquireInitializedWithRecovery(ctx context.Context, chat ChatRef, sub Subscriber, initialize func(*Session, bool, func())) (*Session, bool, func(), error) {
	return m.acquire(ctx, chat, sub, initialize, nil, nil, nil, true, false, false)
}

// AcquireInitializedChecked validates its caller's metadata generation before
// provider work and again after initialize, immediately before publication.
// validate must not acquire a lock that nests outside the manager's per-chat
// flight.
func (m *Manager) AcquireInitializedChecked(ctx context.Context, chat ChatRef, sub Subscriber, initialize func(*Session, bool, func()), validate func() error) (*Session, bool, func(), error) {
	return m.acquire(ctx, chat, sub, initialize, validate, nil, nil, false, false, false)
}

// AcquireInitializedCheckedWithRecovery combines checked publication with
// explicit authority to replace a quarantined in-place provider route.
func (m *Manager) AcquireInitializedCheckedWithRecovery(ctx context.Context, chat ChatRef, sub Subscriber, initialize func(*Session, bool, func()), validate func() error) (*Session, bool, func(), error) {
	return m.acquire(ctx, chat, sub, initialize, validate, nil, nil, true, false, false)
}

// AcquireInitializedCheckedAndRun invokes run only after checked manager
// publication, while retaining the per-chat owner through the callback.
func (m *Manager) AcquireInitializedCheckedAndRun(ctx context.Context, chat ChatRef, sub Subscriber, initialize func(*Session, bool, func()), validate func() error, run func(*Session) error) (*Session, bool, func(), error) {
	return m.acquire(ctx, chat, sub, initialize, validate, run, nil, false, false, false)
}

// AcquireInitializedCheckedWithRecoveryAndRun is the explicit-recovery form of
// AcquireInitializedCheckedAndRun.
func (m *Manager) AcquireInitializedCheckedWithRecoveryAndRun(ctx context.Context, chat ChatRef, sub Subscriber, initialize func(*Session, bool, func()), validate func() error, run func(*Session) error) (*Session, bool, func(), error) {
	return m.acquire(ctx, chat, sub, initialize, validate, run, nil, true, false, false)
}

// ResumeInitialized resumes a durable cursor through the ordinary acquisition
// checks but never falls back to a fresh session when that cursor is unusable.
func (m *Manager) ResumeInitialized(ctx context.Context, chat ChatRef, sub Subscriber, initialize func(*Session, bool, func())) (*Session, bool, func(), error) {
	return m.acquire(ctx, chat, sub, initialize, nil, nil, nil, false, true, false)
}

// ResumeInitializedChecked is ResumeInitialized with metadata-generation
// validation before and after provider acquisition.
func (m *Manager) ResumeInitializedChecked(ctx context.Context, chat ChatRef, sub Subscriber, initialize func(*Session, bool, func()), validate func() error) (*Session, bool, func(), error) {
	return m.acquire(ctx, chat, sub, initialize, validate, nil, nil, false, true, false)
}

// ResumeInitializedCheckedAndRun keeps the per-chat permit through acquisition
// and run. It is used by transports that must preserve ordering between a
// resume and the mutation that caused it.
func (m *Manager) ResumeInitializedCheckedAndRun(ctx context.Context, chat ChatRef, sub Subscriber, initialize func(*Session, bool, func()), validate func() error, run func(*Session) error) (*Session, bool, func(), error) {
	return m.acquire(ctx, chat, sub, initialize, validate, run, nil, false, true, false)
}

// ResumeInitializedCheckedAndRunInFlight is the queued-recovery form. The
// caller already owns the chat through EnqueueChat and the acquire therefore
// preserves that exact FIFO position instead of waiting on itself. published
// runs after route publication so transports can bind before replay; run waits
// until replay has finished and the route has been revalidated.
func (m *Manager) ResumeInitializedCheckedAndRunInFlight(ctx context.Context, chat ChatRef, sub Subscriber, initialize func(*Session, bool, func()), validate func() error, published func(*Session) error, run func(*Session) error) (*Session, bool, func(), error) {
	return m.acquire(ctx, chat, sub, initialize, validate, published, run, false, true, true)
}

// AcquireInitializedCheckedAndRunRecovering keeps one per-chat flight across
// one bounded replacement when terminal hydration proves the route absent.
func (m *Manager) AcquireInitializedCheckedAndRunRecovering(ctx context.Context, chat ChatRef, sub Subscriber, initialize func(*Session, bool, func()), validate func() error, run func(*Session) error) (*Session, bool, func(), error) {
	if chat == nil || chat.ChatID() == "" {
		return nil, false, nil, errors.New("session: empty chat id")
	}
	unlock, err := m.chats.enter(ctx, chat.ChatID())
	if err != nil {
		return nil, false, nil, err
	}
	defer unlock()
	resumeOnly := false
	if m.cfg.Store != nil {
		cur, err := m.cfg.Store.CursorFor(ctx, chat.ChatID())
		if err != nil {
			return nil, false, nil, err
		}
		resumeOnly = cur.SessionFile != ""
	}
	for attempt := 0; attempt < 2; attempt++ {
		s, started, detach, acquireErr := m.acquire(ctx, chat, sub, initialize, validate, run, nil, false, resumeOnly, true)
		retryable := errors.Is(acquireErr, ErrSessionResumable) || errors.Is(acquireErr, ErrSubscriberOverflow)
		if !retryable || attempt == 1 {
			return s, started, detach, acquireErr
		}
		if detach != nil {
			detach()
		}
		discardHydrationAttempt(sub)
		if errors.Is(acquireErr, ErrSessionResumable) {
			resumeOnly = true
		}
	}
	return nil, false, nil, ErrSessionResumable
}

func (m *Manager) acquire(ctx context.Context, chat ChatRef, sub Subscriber, initialize func(*Session, bool, func()), validate func() error, after func(*Session) error, afterHydration func(*Session) error, recoveryAuthorized, resumeOnly, permitHeld bool) (*Session, bool, func(), error) {
	if chat == nil || chat.ChatID() == "" {
		return nil, false, nil, errors.New("session: empty chat id")
	}
	if m.cfg.Client == nil {
		return nil, false, nil, errors.New("session: nil rpc client")
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil, false, nil, ErrManagerClosed
	}
	m.acquireWG.Add(1)
	m.mu.Unlock()
	defer m.acquireWG.Done()

	ctx, cancel := context.WithCancel(ctx)
	stopShutdownCancel := context.AfterFunc(m.shutdownCtx, cancel)
	defer func() { stopShutdownCancel(); cancel() }()

	chatID := chat.ChatID()
	var err error
	if !permitHeld {
		unlock, err := m.chats.enter(ctx, chatID)
		if err != nil {
			if m.isClosed() {
				return nil, false, nil, ErrManagerClosed
			}
			return nil, false, nil, err
		}
		defer unlock()
	}

	// A delete that acquired the flight first has already invalidated callers
	// prepared against its prior metadata generation. Reject them before they
	// can open a route that would appear after the delete's retiring-set drain.
	if validate != nil {
		if err := validate(); err != nil {
			return nil, false, nil, err
		}
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil, false, nil, ErrManagerClosed
	}
	managerGeneration := m.generation
	slotGeneration := m.slotGeneration[chatID]
	existing := m.byChat[chatID]
	replaced := existing
	if m.operationOwners == nil {
		m.operationOwners = make(map[string]*sendOperationOwner)
	}
	sendOwner := m.operationOwners[chatID]
	if sendOwner == nil {
		sendOwner = &sendOperationOwner{operations: make(map[string]sendOperation), sessions: make(map[*Session]struct{})}
		m.operationOwners[chatID] = sendOwner
	}
	m.mu.Unlock()
	revalidateMutation := func(s *Session) error {
		if validate != nil {
			if err := validate(); err != nil {
				return err
			}
		}
		if err := s.acquisitionError(); err != nil {
			return err
		}
		m.mu.Lock()
		valid := !m.closed && m.generation == managerGeneration && m.slotGeneration[chatID] == slotGeneration && m.byChat[chatID] == s
		epochLive := m.epochCurrentLocked(s.epoch)
		if _, invalidated := m.invalidatedEpochs[s.epoch]; invalidated {
			epochLive = false
		}
		m.mu.Unlock()
		if !valid {
			return ErrManagerClosed
		}
		if !epochLive {
			return ErrSessionResumable
		}
		return nil
	}
	if existing != nil {
		// The event observer may still be dispatching when the transport dies.
		// Reconcile its loss before deciding whether this route can be reused.
		if !m.epochCurrent(existing.epoch) {
			m.invalidateEpoch(existing.epoch)
		}
		routeErr := existing.acquisitionError()
		if routeErr == nil {
			var detach func()
			var target *subscription
			var attachErr error
			if existing.sessionFile != "" {
				detach, target, attachErr = existing.attachCheckedReplayTarget(sub)
			} else {
				detach, target, attachErr = existing.attachCheckedTarget(sub)
			}
			if attachErr == nil {
				if initialize != nil {
					initialize(existing, false, detach)
				}
				if validate != nil {
					if err := validate(); err != nil {
						detach()
						return nil, false, nil, err
					}
				}
				validated := func() error {
					if after == nil {
						return nil
					}
					return after(existing)
				}
				if existing.sessionFile != "" {
					if err := hydrateForSubscriber(ctx, existing, existing.sessionFile, target, validated); err != nil {
						return existing, false, detach, err
					}
				} else if err := validated(); err != nil {
					return existing, false, detach, err
				}
				if afterHydration != nil {
					if err := revalidateMutation(existing); err != nil {
						return existing, false, detach, err
					}
					if err := afterHydration(existing); err != nil {
						return existing, false, detach, err
					}
				}
				return existing, false, detach, nil
			}
			routeErr = attachErr
		}
		var drift *ExternalWriteError
		if errors.As(routeErr, &drift) {
			if !recoveryAuthorized {
				return nil, false, nil, drift
			}
			// Explicit recovery stops the quarantined route before reopening the
			// stored path, so the provider never sees two owners for one file.
			if err := existing.closeContext(ctx); err != nil {
				return nil, false, nil, err
			}
			m.mu.Lock()
			slotGeneration = m.slotGeneration[chatID]
			existing = m.byChat[chatID]
			m.mu.Unlock()
		} else if !errors.Is(routeErr, ErrSessionClosed) && !errors.Is(routeErr, ErrSessionResumable) {
			return nil, false, nil, routeErr
		}
	}

	cur := Cursor{}
	if m.cfg.Store != nil {
		cur, err = m.cfg.Store.CursorForOpen(ctx, chatID)
		if err != nil {
			return nil, false, nil, err
		}
	}

	resumed := cur.SessionFile != ""
	if resumeOnly && !resumed {
		return nil, false, nil, ErrNoDurableCursor
	}
	engine, err := m.engineFor(ctx, chatID)
	if err != nil {
		return nil, false, nil, err
	}
	defer engine.release()
	var data omorpc.OpenSessionData
	var epoch omorpc.EpochToken
	var openErr error
	var attachClient *omorpc.Client
	var attachEvents <-chan *omorpc.Event
	var attachSession *Session
	defer func() {
		if attachClient == nil {
			return
		}
		m.mu.Lock()
		published := attachSession != nil && m.byChat[chatID] == attachSession
		m.mu.Unlock()
		if !published {
			if attachSession != nil {
				attachSession.releaseAttach()
			} else {
				m.releaseAttachClient(epoch, attachClient)
			}
		}
	}()
	attached := false
	// Enrolled external sessions are discovered on the default engine only.
	if cur.AutoEnrolled && resumed && engine.Client == m.cfg.Client {
		data, epoch, attached, openErr = m.attachEnrolled(ctx, cur)
		if openErr != nil {
			return nil, false, nil, openErr
		}
		if attached && m.cfg.DialAttach != nil {
			data, attachClient, epoch, attachEvents, openErr = m.openEnrolled(ctx, chat.CWD(), cur, data)
			if openErr != nil {
				return nil, false, nil, openErr
			}
			attached = data.Attached
		}
	}
	var sessionFileIdentity os.FileInfo
	if resumed && cur.InPlace {
		sessionFileIdentity, err = fileid.Lstat(cur.SessionFile)
		if err != nil && !(attached && errors.Is(err, os.ErrNotExist)) {
			return nil, false, nil, externalIdentityReadError(err)
		}
	}
	if !attached {
		if cur.AutoEnrolled {
			if preparer, ok := m.cfg.Store.(WritePreparer); ok {
				if err := preparer.PrepareWrite(ctx, chatID); err != nil {
					return nil, false, nil, err
				}
				cur.WritePrepared = true
			}
		}
		data, epoch, openErr = m.open(ctx, chatID, chat.CWD(), cur.SessionFile, cur.AutoEnrolled)
	}
	// Dedicated routes never enter the main client's retiring family.
	// Main attached responses are residuals rather than owned opens.
	discardOpened := func() {
		if attachClient == nil && !data.Attached {
			m.discardRouting(chatID, data.SessionID, epoch)
		}
	}
	if openErr == nil {
		openErr = validateOpen(data, cur, resumed)
	}
	if openErr != nil && data.SessionID != "" {
		discardOpened()
	}
	if openErr != nil && m.isClosed() {
		return nil, false, nil, ErrManagerClosed
	}
	var recovery *ErrorInfo
	preserveCursor := false
	if openErr != nil && resumed {
		slog.Warn("failed to resume provider session", "chat_id", chatID, "error", openErr)
		info := ErrorInfo{Code: "resume_failed", Message: "could not resume the saved session", StoredIdentity: cur, Dangling: danglingResume(openErr)}
		recovery = &info
		if resumeOnly {
			return nil, false, nil, &ResumeError{Info: info, Cause: openErr}
		}
		if cur.InPlace {
			// An in-place cursor names the user's original file. Opening without
			// that path would create launch debris and then mislabel it in-place.
			// Preserve the typed provider error (notably session_path_in_use) and
			// leave the cursor untouched for a later explicit recovery.
			if replaced != nil {
				replaced.publishError(info)
			}
			return nil, false, nil, openErr
		}
		if !definitiveResumeFailure(openErr) {
			if replaced != nil {
				replaced.publishError(info)
			}
			return nil, false, nil, openErr
		}
		data, epoch, err = m.open(ctx, chatID, chat.CWD(), "", cur.AutoEnrolled)
		if err == nil {
			err = validateOpen(data, Cursor{}, false)
		}
		if err != nil {
			if data.SessionID != "" {
				discardOpened()
			}
			return nil, false, nil, fmt.Errorf("resume failed (%v), fallback open failed: %w", openErr, err)
		}
		resumed = false
		preserveCursor = true
	} else if openErr != nil {
		if m.isClosed() {
			return nil, false, nil, ErrManagerClosed
		}
		return nil, false, nil, openErr
	}

	// Only an explicitly marked creation-time default is replaceable. Empty
	// names also derive naturally; every other auto/provider name is established,
	// regardless of which durable identity fields happen to be available.
	name := cur.Name
	if cur.TitleIsPlaceholder && cur.NameSource != NameSourceUser {
		name = ""
	}
	if providerName := strings.TrimSpace(data.State.SessionName); providerName != "" && name == "" && cur.NameSource != NameSourceUser {
		name = providerName
	}
	s := newSession(m, chatID, chat.CWD(), data, resumed, epoch, name, cur.NameSource)
	s.client, s.engine, s.engineTag = engine.Client, engine.Client, m.engineTag(engine.Client)
	if attachClient != nil {
		s.client, s.attachClient, s.attachStop = attachClient, attachClient, make(chan struct{})
		attachSession = s
	}
	s.restoreTranscriptNoticesLocked()
	s.inheritWork(replaced, data.State)
	s.inheritQuestions(replaced, data.State)
	s.inheritSendOperationOwner(sendOwner)
	sendOwnerAdopted := false
	defer func() {
		if !sendOwnerAdopted {
			s.releaseSendOperations()
		}
	}()
	s.inPlace = cur.InPlace
	s.enrolledAttached = attached || data.Attached
	s.mainAttached = data.Attached && attachClient == nil
	s.writePrepared = cur.WritePrepared
	s.sessionFileIdentity = sessionFileIdentity
	identityChanged := cur.SessionFile != data.State.SessionFile || cur.DurableSessionID != data.State.SessionID
	if m.cfg.Store != nil && !preserveCursor && identityChanged {
		if err := m.cfg.Store.UpdateIdentity(ctx, chatID, data.State.SessionFile, data.State.SessionID); err != nil {
			discardOpened()
			return nil, false, nil, err
		}
	}

	// The checked bridge path initializes an unpublished route first. This lets
	// API deletion finish its metadata flush while initialization is in flight,
	// then reject the stale generation without ever exposing it in byChat.
	if validate != nil {
		m.mu.Lock()
		valid := !m.closed && m.generation == managerGeneration && m.slotGeneration[chatID] == slotGeneration && m.byChat[chatID] == existing
		m.mu.Unlock()
		if !valid {
			discardOpened()
			return nil, false, nil, ErrManagerClosed
		}
		if !m.epochCurrent(epoch) {
			discardOpened()
			return nil, false, nil, ErrSessionResumable
		}
		var detach func()
		var target *subscription
		var attachErr error
		if resumed {
			initial := make([]Frame, 0, 2)
			if recovery != nil {
				initial = append(initial, Frame{Kind: FrameError, SessionID: s.ID(), Data: *recovery})
			}
			initial = append(initial, Frame{Kind: FrameReady, SessionID: s.ID(), Resumed: true})
			detach, target, attachErr = s.attachCheckedReplayTarget(sub, initial...)
		} else {
			detach, target, attachErr = s.attachCheckedTarget(sub)
		}
		if attachErr != nil {
			discardOpened()
			return nil, false, nil, attachErr
		}
		if !resumed {
			s.lifecycleMu.Lock()
			if recovery != nil {
				s.publishLocked(Frame{Kind: FrameError, SessionID: s.ID(), Data: *recovery})
			}
			s.publishLocked(Frame{Kind: FrameReady, SessionID: s.ID()})
			s.lifecycleMu.Unlock()
		}
		if initialize != nil {
			initialize(s, true, detach)
		}
		if err := validate(); err != nil {
			detach()
			s.retireReplaced()
			discardOpened()
			return nil, false, nil, err
		}
		var overviewSnapshot Summary
		var overviewSubscribers []*overviewSubscriber
		s.lifecycleMu.Lock()
		m.mu.Lock()
		valid = !m.closed && m.generation == managerGeneration && m.slotGeneration[chatID] == slotGeneration && m.byChat[chatID] == existing
		epochLive := m.epochCurrentLocked(epoch)
		if _, invalidated := m.invalidatedEpochs[epoch]; invalidated {
			epochLive = false
		}
		_, cleanupInFlight := m.routeCleanup[s.routeKey()]
		_, retiredRoute := m.retiredRoutes[retiringRoute{route: data.SessionID, epoch: epoch}]
		if valid && epochLive && !cleanupInFlight && !retiredRoute {
			sendOwnerAdopted = true
			if existing != nil && m.byRoute[existing.routeKey()] == existing {
				delete(m.byRoute, existing.routeKey())
			}
			m.byChat[chatID] = s
			if existing != nil && existing.durableID != s.durableID {
				m.syncOverviewEvidenceLocked(existing.durableID)
				m.syncRetirementResidencyLocked(existing.durableID)
			}
			m.byRoute[s.routeKey()] = s
			overviewSnapshot, overviewSubscribers = m.mergeOverviewIntoSessionLocked(s)
		}
		deliverOverview(overviewSubscribers, overviewSnapshot)
		m.mu.Unlock()
		s.lifecycleMu.Unlock()
		if !valid || !epochLive || cleanupInFlight || retiredRoute {
			detach()
			if (cleanupInFlight || retiredRoute) && valid {
				s.invalidate("provider_disconnected", "provider route cleanup or retirement was already in progress")
			} else {
				s.retireReplaced()
				discardOpened()
			}
			if !valid {
				return nil, false, nil, ErrManagerClosed
			}
			return nil, false, nil, ErrSessionResumable
		}
		s.startAttachPump(attachEvents)
		validated := func() error {
			if after == nil {
				return nil
			}
			return after(s)
		}
		if resumed {
			if err := hydrateForSubscriber(ctx, s, cur.SessionFile, target, validated); err != nil {
				return s, true, detach, err
			}
		} else if err := validated(); err != nil {
			if replaced != nil {
				replaced.retireReplaced()
			}
			return s, true, detach, err
		}
		if afterHydration != nil {
			if err := revalidateMutation(s); err != nil {
				if replaced != nil {
					replaced.retireReplaced()
				}
				return s, true, detach, err
			}
			if err := afterHydration(s); err != nil {
				if replaced != nil {
					replaced.retireReplaced()
				}
				return s, true, detach, err
			}
		}
		if replaced != nil {
			replaced.retireReplaced()
		}
		return s, true, detach, nil
	}

	var overviewSnapshot Summary
	var overviewSubscribers []*overviewSubscriber
	s.lifecycleMu.Lock()
	m.mu.Lock()
	valid := !m.closed && m.generation == managerGeneration && m.slotGeneration[chatID] == slotGeneration && m.byChat[chatID] == existing
	epochLive := m.epochCurrentLocked(epoch)
	if _, invalidated := m.invalidatedEpochs[epoch]; invalidated {
		epochLive = false
	}
	_, cleanupInFlight := m.routeCleanup[s.routeKey()]
	_, retiredRoute := m.retiredRoutes[retiringRoute{route: data.SessionID, epoch: epoch}]
	if valid {
		sendOwnerAdopted = true
		if existing != nil && m.byRoute[existing.routeKey()] == existing {
			delete(m.byRoute, existing.routeKey())
		}
		m.byChat[chatID] = s
		if existing != nil && existing.durableID != s.durableID {
			m.syncOverviewEvidenceLocked(existing.durableID)
			m.syncRetirementResidencyLocked(existing.durableID)
		}
		if epochLive && !cleanupInFlight && !retiredRoute {
			m.byRoute[s.routeKey()] = s
			overviewSnapshot, overviewSubscribers = m.mergeOverviewIntoSessionLocked(s)
		} else {
			delete(m.overviewCurrent, chatID)
		}
	}
	deliverOverview(overviewSubscribers, overviewSnapshot)
	m.mu.Unlock()
	s.lifecycleMu.Unlock()
	if !valid {
		discardOpened()
		return nil, false, nil, ErrManagerClosed
	}
	if !epochLive || cleanupInFlight || retiredRoute {
		message := "provider connection changed while opening session"
		if cleanupInFlight || retiredRoute {
			message = "provider route cleanup or retirement was already in progress"
		}
		s.invalidate("provider_disconnected", message)
		if existing != nil {
			existing.retireReplaced()
		}
		return s, true, nil, ErrSessionResumable
	}

	var detach func()
	var target *subscription
	var attachErr error
	if resumed {
		initial := make([]Frame, 0, 2)
		if recovery != nil {
			initial = append(initial, Frame{Kind: FrameError, SessionID: s.ID(), Data: *recovery})
		}
		initial = append(initial, Frame{Kind: FrameReady, SessionID: s.ID(), Resumed: true})
		detach, target, attachErr = s.attachCheckedReplayTarget(sub, initial...)
	} else {
		detach, target, attachErr = s.attachCheckedTarget(sub)
	}
	if attachErr != nil {
		m.mu.Lock()
		m.retireSessionIdentityLocked(s, true)
		m.mu.Unlock()
		discardOpened()
		return nil, false, nil, attachErr
	}
	if !resumed {
		s.lifecycleMu.Lock()
		if recovery != nil {
			s.publishLocked(Frame{Kind: FrameError, SessionID: s.ID(), Data: *recovery})
		}
		s.publishLocked(Frame{Kind: FrameReady, SessionID: s.ID()})
		s.lifecycleMu.Unlock()
	}
	if replaced != nil {
		replaced.retireReplaced()
	}
	if initialize != nil {
		initialize(s, true, detach)
	}
	s.startAttachPump(attachEvents)
	validated := func() error {
		if after == nil {
			return nil
		}
		return after(s)
	}
	if resumed {
		if err := hydrateForSubscriber(ctx, s, cur.SessionFile, target, validated); err != nil {
			return s, true, detach, err
		}
	} else if err := validated(); err != nil {
		return s, true, detach, err
	}
	if afterHydration != nil {
		if err := revalidateMutation(s); err != nil {
			return s, true, detach, err
		}
		if err := afterHydration(s); err != nil {
			return s, true, detach, err
		}
	}
	return s, true, detach, nil
}

func validateOpen(data omorpc.OpenSessionData, cur Cursor, resumed bool) error {
	if data.SessionID == "" {
		return errors.New("session: open_session returned empty routing session id")
	}
	if data.State.SessionID == "" {
		return errors.New("session: open_session returned empty durable session id")
	}
	if data.State.SessionFile == "" {
		return errors.New("session: open_session returned empty sessionFile")
	}
	if resumed && cur.DurableSessionID != "" && data.State.SessionID != cur.DurableSessionID {
		return fmt.Errorf("durable session id mismatch: provider %q, stored %q", data.State.SessionID, cur.DurableSessionID)
	}
	if resumed && cur.InPlace && data.State.SessionFile != cur.SessionFile {
		return fmt.Errorf("in-place session path mismatch: provider %q, stored %q", data.State.SessionFile, cur.SessionFile)
	}
	return nil
}

func definitiveResumeFailure(err error) bool {
	var stable *omorpc.StableError
	if errors.As(err, &stable) {
		return true
	}
	// Validation/decode failures happened after a successful response, so the
	// request definitively landed and its routing handle was discarded.
	return !errors.Is(err, omorpc.ErrDisconnected) && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded)
}

// beginFallbackCleanup fences publication of owner's route while a dead-epoch
// close is sent on the current connection. Ownership inspection and marker
// creation share one critical section, so a colliding open cannot publish
// between them.
func (m *Manager) beginFallbackCleanup(owner *Session) (chan struct{}, bool) {
	if owner.routingID == "" {
		return nil, false
	}
	key := owner.routeKey()
	m.mu.Lock()
	defer m.mu.Unlock()
	if holder := m.byRoute[key]; holder != nil && holder != owner {
		return nil, false
	}
	if _, cleaning := m.routeCleanup[key]; cleaning {
		return nil, false
	}
	done := make(chan struct{})
	m.routeCleanup[key] = done
	return done, true
}

func (m *Manager) endRouteCleanup(key string, expected chan struct{}) {
	m.mu.Lock()
	if done := m.routeCleanup[key]; done == expected {
		delete(m.routeCleanup, key)
		close(done)
	}
	m.mu.Unlock()
}

// RouteCleanupDone returns a channel that closes when the active fallback
// cleanup for a route key (Session.RouteCleanupDone supplies its own)
// definitively settles. It is already closed when the key has no active
// cleanup marker.
func (m *Manager) RouteCleanupDone(key string) <-chan struct{} {
	m.mu.Lock()
	done := m.routeCleanup[key]
	m.mu.Unlock()
	if done != nil {
		return done
	}
	settled := make(chan struct{})
	close(settled)
	return settled
}

// beginRecoveryClose admits one stale-route recovery close atomically.
// Shutdown admission, ownership inspection, and both bookkeeping
// registrations share one critical section: the retiring record registers
// in the same interval the close is admitted, so CloseAll's barrier can
// never cross between an unregistered close and its send, and the
// routeCleanup reservation - the same fence publication checks before
// adopting a route - keeps a colliding open from publishing the route
// underneath the close. A route that gained an owner, a crossed shutdown
// barrier, an already-active cleanup, or a retired-route registry at its
// admission bound each refuse admission; a bound refusal defers the
// route's cleanup entirely rather than evicting a retained retirement.
// A connection epoch that already died - or was already invalidated -
// also refuses admission before any bookkeeping: a recovery holding a
// stale list_sessions result from that epoch must never reinsert the
// retirement detachEpoch already cleared, or consume the admission bound
// a live successor epoch's reconciliation still needs. The close RPC
// itself runs outside m.mu.
func (m *Manager) beginRecoveryClose(chatID, route string, epoch omorpc.EpochToken) (chan struct{}, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := m.routeKeyLocked(m.engineForEpochLocked(epoch), route)
	if m.closed || m.byRoute[key] != nil {
		return nil, false
	}
	if _, residual := m.mainAttachedResiduals[retiringRoute{route: route, epoch: epoch}]; residual {
		return nil, false
	}
	if _, invalidated := m.invalidatedEpochs[epoch]; invalidated {
		// The epoch that minted this stale list result already died and was
		// detached; admitting would reinsert bookkeeping that detachEpoch
		// cleared and let a dead epoch consume the admission bound.
		return nil, false
	}
	if !m.epochCurrentLocked(epoch) {
		// The token died without the invalidation barrier being observable
		// yet; either way this epoch's routes are gone and can never be
		// published, so there is nothing left to protect against.
		return nil, false
	}
	if _, cleaning := m.routeCleanup[key]; cleaning {
		return nil, false
	}
	if !m.rememberRetiredRouteLocked(retiringRoute{route: route, epoch: epoch}) {
		// The retirement registry is at its admission bound: refuse and
		// defer this route's cleanup rather than evicting an existing
		// retirement an outstanding publisher may still need.
		return nil, false
	}
	done := make(chan struct{})
	m.routeCleanup[key] = done
	m.rememberRetiringLocked(chatID, retiringRoute{route: route, epoch: epoch})
	return done, true
}

// closeRetiringRoute sends one already-registered retiring route's
// epoch-bound close and settles its bookkeeping: a definitively settled
// close (or epoch mismatch) is forgotten, anything else stays retained
// for the later Stop/delete retry.
func (m *Manager) closeRetiringRoute(chatID string, retiring retiringRoute) {
	if m.mainAttached(retiring.route, retiring.epoch) {
		m.mu.Lock()
		m.removeRetiringLocked(chatID, retiring)
		m.mu.Unlock()
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), m.cfg.CloseTimeout)
	defer cancel()
	_, _, err := m.clientForEpoch(retiring.epoch).CallInEpochToken(ctx, retiring.epoch, omorpc.CloseSession{SessionID: retiring.route})
	if definitiveCloseFailure(err) || errors.Is(err, omorpc.ErrEpochMismatch) {
		m.mu.Lock()
		m.removeRetiringLocked(chatID, retiring)
		m.mu.Unlock()
		return
	}
	slog.Warn("failed to discard provider routing handle; retaining for delete retry", "chat_id", chatID, "routing_id", retiring.route, "error", err)
}

func (m *Manager) discardRouting(chatID, route string, epoch omorpc.EpochToken) {
	if route == "" || m.mainAttached(route, epoch) {
		return
	}
	retiring := retiringRoute{route: route, epoch: epoch}
	m.mu.Lock()
	m.rememberRetiringLocked(chatID, retiring)
	m.mu.Unlock()
	m.closeRetiringRoute(chatID, retiring)
}

func (m *Manager) rememberRetiringLocked(chatID string, route retiringRoute) {
	routes := m.retiringByChat[chatID]
	if routes == nil {
		routes = make(map[retiringRoute]struct{})
		m.retiringByChat[chatID] = routes
	}
	if _, exists := routes[route]; exists {
		return
	}
	routes[route] = struct{}{}
	m.retiringFIFO = append(m.retiringFIFO, retiringRecord{chatID: chatID, route: route})
	for len(m.retiringFIFO) > maxRetiringRoutes {
		old := m.retiringFIFO[0]
		m.retiringFIFO = m.retiringFIFO[1:]
		m.removeRetiringLocked(old.chatID, old.route)
	}
}

// rememberRetiredRouteLocked records a route handle retired by open
// recovery so publication of that handle on the same connection epoch is
// refused even after its close settles and its cleanup reservation is
// gone. The registry is admission-bounded: once Config.RetiredRouteLimit
// entries are retained it reports false instead of evicting an existing
// retirement. Manager.mu is held.
func (m *Manager) rememberRetiredRouteLocked(route retiringRoute) bool {
	if _, exists := m.retiredRoutes[route]; exists {
		return true
	}
	if len(m.retiredRoutes) >= m.cfg.RetiredRouteLimit {
		return false
	}
	m.retiredRoutes[route] = struct{}{}
	return true
}

func (m *Manager) removeRetiringLocked(chatID string, route retiringRoute) {
	routes := m.retiringByChat[chatID]
	delete(routes, route)
	if len(routes) == 0 {
		delete(m.retiringByChat, chatID)
	}
}

func (m *Manager) drainRetiring(ctx context.Context, chatID string) error {
	m.mu.Lock()
	routes := make([]retiringRoute, 0, len(m.retiringByChat[chatID]))
	for route := range m.retiringByChat[chatID] {
		routes = append(routes, route)
	}
	m.mu.Unlock()
	var first error
	for _, route := range routes {
		if m.mainAttached(route.route, route.epoch) {
			m.mu.Lock()
			m.removeRetiringLocked(chatID, route)
			m.mu.Unlock()
			continue
		}
		_, _, err := m.clientForEpoch(route.epoch).CallInEpochToken(ctx, route.epoch, omorpc.CloseSession{SessionID: route.route})
		if definitiveCloseFailure(err) || errors.Is(err, omorpc.ErrEpochMismatch) {
			m.mu.Lock()
			m.removeRetiringLocked(chatID, route)
			m.mu.Unlock()
		} else if first == nil {
			first = err
		}
	}
	return first
}

type openResult struct {
	data     omorpc.OpenSessionData
	response *omorpc.Response
	epoch    omorpc.EpochToken
	err      error
	detached bool
}

// open keeps transport ownership after its caller stops waiting. The manager
// tracks that ownership until the response or epoch death is observed and any
// a late owned route has been closed or an attached external route remembered.
func (m *Manager) open(ctx context.Context, chatID, cwd, path string, autoEnrolled bool) (omorpc.OpenSessionData, omorpc.EpochToken, error) {
	var marker chan struct{}
	for {
		select {
		case m.openSlots <- struct{}{}:
		default:
			return omorpc.OpenSessionData{}, omorpc.EpochToken{}, ErrOpenBusy
		}
		m.mu.Lock()
		pending := m.pendingOpen[chatID]
		if pending == nil {
			marker = make(chan struct{})
			m.pendingOpen[chatID] = marker
			m.mu.Unlock()
			break
		}
		m.mu.Unlock()
		<-m.openSlots
		select {
		case <-pending:
			if err := ctx.Err(); err != nil {
				return omorpc.OpenSessionData{}, omorpc.EpochToken{}, fmt.Errorf("session: waiting for in-flight open: %w", err)
			}
		case <-ctx.Done():
			return omorpc.OpenSessionData{}, omorpc.EpochToken{}, fmt.Errorf("session: waiting for in-flight open: %w", ctx.Err())
		}
	}
	opCtx, cancel := context.WithCancel(context.Background())
	result := make(chan openResult, 1)
	m.cleanupWG.Add(1)
	go func() {
		data, epoch, detached, err := m.openCall(opCtx, chatID, cwd, path, marker, autoEnrolled)
		result <- openResult{data: data, epoch: epoch, err: err, detached: detached}
	}()

	select {
	case got := <-result:
		cancel()
		if !got.detached {
			m.clearPendingOpenMarker(chatID, marker)
		}
		m.cleanupWG.Done()
		return got.data, got.epoch, got.err
	case <-ctx.Done():
		timer := time.NewTimer(m.cfg.CloseTimeout)
		select {
		case got := <-result:
			timer.Stop()
			cancel()
			if !got.detached {
				m.clearPendingOpenMarker(chatID, marker)
			}
			if got.data.SessionID != "" && !got.data.Attached {
				m.discardRouting(chatID, got.data.SessionID, got.epoch)
			}
			m.cleanupWG.Done()
		case <-timer.C:
			cancel()
			select {
			case m.openCleanupExpired <- struct{}{}:
			default:
			}
			got := <-result
			if !got.detached {
				m.clearPendingOpenMarker(chatID, marker)
			}
			if got.data.SessionID != "" && !got.data.Attached {
				m.discardRouting(chatID, got.data.SessionID, got.epoch)
			}
			m.cleanupWG.Done()
		}
		return omorpc.OpenSessionData{}, omorpc.EpochToken{}, ctx.Err()
	}
}

func (m *Manager) clearPendingOpen(chatID string) {
	m.mu.Lock()
	if pending := m.pendingOpen[chatID]; pending != nil {
		delete(m.pendingOpen, chatID)
		<-m.openSlots
		close(pending)
	}
	m.mu.Unlock()
}

// clearPendingOpenMarker releases the pending-open fence only while marker
// still owns it, together with the detached-open slot it admitted. It
// reports whether the fence was cleared: false means either a successor
// took over or this open's fence was already recovered - in the recovered
// case the slot stayed held and settlement releases it separately. A
// detached open whose fence was already recovered must never clear a
// successor's registration or steal its detached-open slot.
func (m *Manager) clearPendingOpenMarker(chatID string, marker chan struct{}) bool {
	m.mu.Lock()
	if marker != nil && m.pendingOpen[chatID] == marker {
		delete(m.pendingOpen, chatID)
		m.releaseOpenSlotLocked()
		close(marker)
		m.mu.Unlock()
		return true
	}
	m.mu.Unlock()
	return false
}

// releaseOpenSlotLocked releases one detached-open slot and broadcasts the
// settlement to openSettled waiters. It requires m.mu held and a slot
// actually held by the caller's detached open.
func (m *Manager) releaseOpenSlotLocked() {
	<-m.openSlots
	close(m.openSettled)
	m.openSettled = make(chan struct{})
}

// recoverOpenFence performs the open-fence recovery transition atomically:
// the fence is released only while marker still owns it AND CloseAll's
// shutdown barrier has not been crossed. Unlike clearPendingOpenMarker it
// keeps the detached-open slot held: the retaining owner keeps RPC-ownership
// accounting until the correlation settles, so repeated recovered attempts
// under silence exhaust DetachedOpenLimit instead of accumulating retained
// correlations without bound.
func (m *Manager) recoverOpenFence(chatID string, marker chan struct{}) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || marker == nil || m.pendingOpen[chatID] != marker {
		return false
	}
	delete(m.pendingOpen, chatID)
	close(marker)
	return true
}

func (m *Manager) openCall(ctx context.Context, chatID, cwd, path string, marker chan struct{}, autoEnrolled bool) (omorpc.OpenSessionData, omorpc.EpochToken, bool, error) {
	cmd := omorpc.OpenSession{CWD: cwd, SessionPath: path}
	var last error
	var epoch omorpc.EpochToken
	for attempt := 0; attempt < m.cfg.RetryAttempts; attempt++ {
		completion := make(chan openResult, 1)
		err := m.engineForChat(chatID).CallDetached(ctx, cmd, func(resp *omorpc.Response, responseEpoch omorpc.EpochToken, err error) {
			completion <- openResult{epoch: responseEpoch, err: err, response: resp}
		})
		var resp *omorpc.Response
		if err == nil {
			select {
			case got := <-completion:
				resp, epoch, err = got.response, got.epoch, got.err
			case <-ctx.Done():
				// The caller stops waiting now, but detached correlation ownership
				// remains until the response or epoch settles. A late success is
				// closed so cancellation can never orphan a provider route; the
				// wait itself is recovered on the OpenRecoveryAfter budget.
				m.cleanupWG.Add(1)
				go func() {
					defer m.cleanupWG.Done()
					m.awaitDetachedCompletion(chatID, path, marker, completion, autoEnrolled)
				}()
				return omorpc.OpenSessionData{}, epoch, true, ctx.Err()
			}
		}
		if err == nil {
			var out omorpc.OpenSessionData
			if err := json.Unmarshal(resp.Data, &out); err != nil {
				return out, epoch, false, fmt.Errorf("session: decode open_session: %w", err)
			}
			m.rememberMainAttached(out, epoch)
			return out, epoch, false, nil
		}
		last = err
		var stable *omorpc.StableError
		if !errors.As(err, &stable) || stable.Code != omorpc.ErrCodeSessionPathInUse || attempt+1 >= m.cfg.RetryAttempts {
			break
		}
		t := time.NewTimer(m.cfg.RetryBackoff)
		select {
		case <-t.C:
		case <-ctx.Done():
			t.Stop()
			return omorpc.OpenSessionData{}, epoch, false, ctx.Err()
		}
	}
	return omorpc.OpenSessionData{}, epoch, false, last
}

// awaitDetachedCompletion owns one cancelled open_session's detached
// correlation after the caller's cleanup budget expired. Bounded recovery:
// after cfg.OpenRecoveryAfter of continued silence the per-chat fence is
// released (atomically, never past the shutdown barrier) so the next
// acquire for that chat can issue its own open_session, while the
// detached-open slot stays held until settlement, bounding retained RPC
// ownership to DetachedOpenLimit. After one final OpenRecoveryAfter grace
// the manager stops WAITING, but a residual owner keeps the epoch-bound
// cleanup until the response or connection-epoch death settles it, so a
// late success is never published, even after shutdown: owned routes close,
// attached external routes remain until the main connection disconnects.
// The omorpc client correlation itself persists until the response or the
// connection-epoch death settles it, per CallDetached's existing contract.
func (m *Manager) awaitDetachedCompletion(chatID, path string, marker chan struct{}, completion chan openResult, autoEnrolled bool) {
	settle := func(got openResult) {
		// An owned late route is closed BEFORE the fence or slot is released: a
		// successor open admitted the moment the fence clears can reach the
		// provider while the route this open minted is only addressable by
		// its original handle, so the successor's open could supersede that
		// handle and strand the late route. Reacquisition waits for the
		// retained completion - including its epoch-bound close - exactly as
		// the pre-recovery cleanup path always ordered it.
		if got.err == nil && got.response != nil {
			var late omorpc.OpenSessionData
			if json.Unmarshal(got.response.Data, &late) == nil && late.SessionID != "" {
				m.rememberMainAttached(late, got.epoch)
				if !late.Attached {
					m.discardRouting(chatID, late.SessionID, got.epoch)
				}
			}
		}
		if !m.clearPendingOpenMarker(chatID, marker) {
			// The fence was recovered earlier: its detached-open slot stayed
			// held, and settlement of the correlation is what releases it.
			m.mu.Lock()
			m.releaseOpenSlotLocked()
			m.mu.Unlock()
		}
	}
	if m.cfg.OpenRecoveryAfter <= 0 {
		settle(<-completion)
		return
	}
	timer := time.NewTimer(m.cfg.OpenRecoveryAfter)
	select {
	case got := <-completion:
		timer.Stop()
		settle(got)
		return
	case <-timer.C:
	}
	// Reconcile while the fence is still held: no successor open for this
	// chat can register yet, so the reconciliation can only ever observe
	// routes that predate recovery, never the successor's. Every route close
	// and the fence release revalidate shutdown state and ownership under
	// the manager lock immediately before acting.
	// Enrolled opens may attach an external retained route before replying.
	// Until the response identifies ownership, disconnect-only residual
	// handling is safer than the native orphan reconciliation.
	if path != "" && !autoEnrolled {
		m.reconcileStaleRoutes(chatID, path)
	}
	m.recoverOpenFence(chatID, marker)
	final := time.NewTimer(m.cfg.OpenRecoveryAfter)
	defer final.Stop()
	select {
	case got := <-completion:
		settle(got)
	case <-final.C:
		slog.Warn("open recovery stopped waiting for the detached open_session", "chat_id", chatID)
		// The final grace stops the manager's bounded WAIT, not its cleanup
		// ownership: a residual owner settles the correlation whenever it
		// completes - even during or after shutdown - so a late success is
		// settled epoch-bound and never published.
		go func() { settle(<-completion) }()
	}
}

// staleRoute is one live route reported by list_sessions. The observed
// engine names the durable session file sessionPath; the shared omorpctest
// mock reports sessionFile, so both spellings are accepted.
type staleRoute struct {
	SessionID        string `json:"sessionId"`
	DurableSessionID string `json:"durableSessionId"`
	SessionPath      string `json:"sessionPath"`
	CWD              string `json:"cwd"`
	Status           string `json:"status"`
	SessionFile      string `json:"sessionFile"`
}

func (r staleRoute) durablePath() string {
	if r.SessionPath != "" {
		return r.SessionPath
	}
	return r.SessionFile
}

// reconcileStaleRoutes closes live provider routes serving the targeted
// session path. The engine may have accepted the unanswered open_session
// and minted a route nobody owns anymore; list_sessions is a control
// command that always answers, and every unowned match is closed with an
// epoch-bound close_session through the ordinary retiring machinery, so a
// later Stop still retries any close that did not definitively settle. A
// route this manager currently owns and publishes - typically another
// chat's live session on a shared path - is never this recovery's to close.
// Each per-route decision is admitted atomically (beginRecoveryClose):
// ownership and shutdown are revalidated under the manager lock in the
// same critical section that registers the close and reserves the cleanup
// fence publication honors, so a route published after the check is
// skipped instead of destroyed, and a barrier crossed after the check
// refuses the close entirely.
func (m *Manager) reconcileStaleRoutes(chatID, path string) {
	ctx, cancel := context.WithTimeout(context.Background(), m.cfg.CloseTimeout)
	client := m.engineForChat(chatID)
	resp, epoch, err := client.CallInEpoch(ctx, omorpc.ListSessions{})
	cancel()
	if err != nil || resp == nil || !resp.Success || len(resp.Data) == 0 {
		slog.Warn("open recovery could not list provider routes; stale routes on the targeted path may persist", "chat_id", chatID, "session_path", path, "error", err)
		return
	}
	var listed struct {
		Sessions []staleRoute `json:"sessions"`
	}
	if err := json.Unmarshal(resp.Data, &listed); err != nil {
		slog.Warn("open recovery could not decode list_sessions", "chat_id", chatID, "session_path", path, "error", err)
		return
	}
	for _, route := range listed.Sessions {
		if route.SessionID == "" || route.durablePath() != path {
			continue
		}
		m.mu.Lock()
		key := m.routeKeyLocked(client, route.SessionID)
		owned := m.byRoute[key] != nil
		closed := m.closed
		m.mu.Unlock()
		if owned {
			slog.Warn("open recovery skipped live provider route owned by this manager", "chat_id", chatID, "session_path", path, "routing_id", route.SessionID)
			continue
		}
		if closed {
			// The shutdown barrier was crossed mid-reconciliation; recovery
			// must not act after CloseAll.
			return
		}
		slog.Warn("open recovery closing stale provider route on targeted path", "chat_id", chatID, "session_path", path, "routing_id", route.SessionID)
		cleanup, ok := m.beginRecoveryClose(chatID, route.SessionID, epoch)
		if !ok {
			// Ownership or shutdown changed between the decision above and
			// this admission: the route is no longer this recovery's to
			// close. A publisher either won the race - the route now has an
			// owner - or observes the cleanup reservation and refuses to
			// adopt the route; a crossed shutdown barrier admits no close.
			continue
		}
		m.closeRetiringRoute(chatID, retiringRoute{route: route.SessionID, epoch: epoch})
		m.endRouteCleanup(key, cleanup)
	}
}

func danglingResume(err error) bool {
	var stable *omorpc.StableError
	if !errors.As(err, &stable) {
		return false
	}
	return stable.Code == omorpc.ErrCodeInvalidPath || (stable.Code == omorpc.ErrCodeOpenFailed && strings.Contains(strings.ToLower(stable.Detail), "no such"))
}

func (m *Manager) isClosed() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.closed
}

func (m *Manager) bumpSlotGenerationLocked(chatID string) {
	m.slotGeneration[chatID]++
	record := generationRecord{chatID: chatID, generation: m.slotGeneration[chatID]}
	m.slotGenerationFIFO = append(m.slotGenerationFIFO, record)
	for len(m.slotGenerationFIFO) > maxSlotGenerations {
		old := m.slotGenerationFIFO[0]
		m.slotGenerationFIFO = m.slotGenerationFIFO[1:]
		if m.slotGeneration[old.chatID] == old.generation {
			if _, live := m.byChat[old.chatID]; !live {
				delete(m.slotGeneration, old.chatID)
			}
		}
	}
}

// EnterChat serializes transport work for a chat. The returned release must be
// called exactly once; waiting respects ctx cancellation.
func (m *Manager) EnterChat(ctx context.Context, chatID string) (func(), error) {
	return m.chats.enter(ctx, chatID)
}

// EnqueueChat reserves a FIFO chat-owner position before returning. run is
// invoked asynchronously while that position is owned.
func (m *Manager) EnqueueChat(chatID string, run func()) {
	m.chats.enqueue(chatID, run)
}

func (m *Manager) Get(chatID string) (*Session, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.byChat[chatID]
	return s, ok
}

// Live reports whether chatID has a published provider route on a current
// epoch that an acquisition would join as-is, without opening, resuming or
// replacing a route.
func (m *Manager) Live(chatID string) bool {
	m.mu.Lock()
	s := m.byChat[chatID]
	published := s != nil && m.byRoute[s.routeKey()] == s && m.epochCurrentLocked(s.epoch)
	if published {
		_, invalidated := m.invalidatedEpochs[s.epoch]
		published = !invalidated
	}
	m.mu.Unlock()
	return published && s.acquisitionError() == nil
}

func (m *Manager) LiveSummaries() []Summary {
	m.mu.Lock()
	all := make([]*Session, 0, len(m.byChat))
	for _, s := range m.byChat {
		if m.byRoute[s.routeKey()] == s {
			all = append(all, s)
		}
	}
	cached := m.projectedOverviewLocked()
	m.mu.Unlock()
	out := make([]Summary, 0, len(all)+len(cached))
	emitted := make(map[string]struct{}, len(all))
	for _, s := range all {
		s.lifecycleMu.Lock()
		if !s.closed && !s.closing && !s.resumable {
			sum := s.summaryLocked()
			m.mu.Lock()
			if m.byRoute[s.routeKey()] == s {
				sum = m.projectOverviewLocked(sum)
				if sum.ChatID != "" {
					m.syncBoundOverviewRevisionLocked(s, sum)
					out = append(out, sum)
					emitted[sum.ChatID] = struct{}{}
				}
			}
			m.mu.Unlock()
		}
		s.lifecycleMu.Unlock()
	}
	for _, snapshot := range cached {
		if _, exists := emitted[snapshot.ChatID]; !exists {
			out = append(out, snapshot)
			emitted[snapshot.ChatID] = struct{}{}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ChatID < out[j].ChatID })
	return out
}

func (m *Manager) Stop(chatID string) error { return m.stopContext(context.Background(), chatID) }

// StopContext is the cancellable form used by request-bound transports.
func (m *Manager) StopContext(ctx context.Context, chatID string) error {
	return m.stopContext(ctx, chatID)
}

// StopAndMutateContext retires every provider route for chatID and runs mutate
// while holding the same per-chat permit used by Acquire. A later acquire
// therefore cannot observe metadata from before mutate.
func (m *Manager) StopAndMutateContext(ctx context.Context, chatID string, mutate func() error) error {
	unlock, err := m.chats.enter(ctx, chatID)
	if err != nil {
		return err
	}
	defer unlock()
	if err := m.stopChatInFlight(ctx, chatID); err != nil {
		return err
	}
	if mutate == nil {
		return nil
	}
	return mutate()
}

func (m *Manager) stopContext(ctx context.Context, chatID string) error {
	unlock, err := m.chats.enter(ctx, chatID)
	if err != nil {
		return err
	}
	defer unlock()
	return m.stopChatInFlight(ctx, chatID)
}

func (m *Manager) stopChatInFlight(ctx context.Context, chatID string) error {
	m.mu.Lock()
	m.bumpSlotGenerationLocked(chatID)
	s := m.byChat[chatID]
	m.mu.Unlock()
	if s != nil {
		if err := s.closeContext(ctx); err != nil {
			return err
		}
	}
	return m.drainRetiring(ctx, chatID)
}

func (m *Manager) CloseAll(ctx context.Context) error {
	m.mu.Lock()
	if !m.closed {
		m.closed = true
		m.generation++
		m.closeOnce.Do(func() {
			m.shutdownCancel()
			close(m.done)
		})
	}
	m.mu.Unlock()

	acquiresDone := make(chan struct{})
	go func() { m.acquireWG.Wait(); close(acquiresDone) }()
	select {
	case <-acquiresDone:
	case <-ctx.Done():
		return ctx.Err()
	}
	m.eventWG.Wait()

	cleanupsDone := make(chan struct{})
	go func() { m.cleanupWG.Wait(); close(cleanupsDone) }()
	drainTimer := time.NewTimer(cleanupDrainTimeout)
	defer drainTimer.Stop()
	select {
	case <-cleanupsDone:
	case <-ctx.Done():
		return ctx.Err()
	case <-drainTimer.C:
		return errors.New("session: timed out draining detached cleanup")
	}

	m.mu.Lock()
	all := make([]*Session, 0, len(m.byChat))
	for _, s := range m.byChat {
		all = append(all, s)
	}
	m.byChat = make(map[string]*Session)
	m.byRoute = make(map[string]*Session)
	m.operationOwners = make(map[string]*sendOperationOwner)
	m.byDurableEpoch = make(map[omorpc.EpochToken]map[string]*durableEpochBinding)
	m.durableTombstones = nil
	m.durableToChat = make(map[string]string)
	m.retirement = newResidencyLRU[struct{}](maxIdentityTombstones)
	m.retiredDurable = m.retirement.values
	m.invalidatedEpochs = make(map[omorpc.EpochToken]struct{})
	m.epochIngestions = make(map[omorpc.EpochToken]int)
	m.slotGeneration = make(map[string]uint64)
	m.slotGenerationFIFO = nil
	m.overviewCache = make(map[string]*overviewCacheEntry)
	m.overviewCurrent = make(map[string]Summary)
	m.overviewOwners = newResidencyLRU[string](maxIdentityTombstones)
	m.overviewExposed = newResidencyLRU[overviewExposure](maxIdentityTombstones)
	m.overviewPrevious = overviewPublications{ids: newResidencyLRU[string](maxOverviewPublications)}
	for id, sub := range m.overviewSubscribers {
		delete(m.overviewSubscribers, id)
		close(sub.stop)
	}
	m.mu.Unlock()
	var first error
	for _, s := range all {
		if err := s.closeContext(ctx); err != nil && first == nil {
			first = err
		}
	}
	m.mu.Lock()
	retiringChats := make([]string, 0, len(m.retiringByChat))
	for chatID := range m.retiringByChat {
		retiringChats = append(retiringChats, chatID)
	}
	m.mu.Unlock()
	for _, chatID := range retiringChats {
		if err := m.drainRetiring(ctx, chatID); err != nil && first == nil {
			first = err
		}
	}
	return first
}

func (m *Manager) evict(s *Session) {
	unlock, err := m.chats.enter(context.Background(), s.chatID)
	if err != nil {
		return
	}
	defer unlock()
	s.lifecycleMu.Lock()
	if s.closed || s.closing || s.resumable || s.activeLocked() || s.recoveryWorkLocked() || s.broadcast.count() != 0 ||
		(s.sendOwner != nil && s.sendOwner.activeDetached.Load() != 0) {
		s.lifecycleMu.Unlock()
		return
	}
	m.mu.Lock()
	current := m.byChat[s.chatID] == s
	m.mu.Unlock()
	if !current {
		s.lifecycleMu.Unlock()
		return
	}
	txn := s.beginCloseLocked(true)
	s.lifecycleMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), m.cfg.CloseTimeout)
	err = s.executeClose(ctx, txn)
	cancel()
	if err != nil {
		slog.Warn("idle session close pending or rejected; retaining session", "chat_id", s.chatID, "error", err)
	}
}
