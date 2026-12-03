package session

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/coldhistory"
	"github.com/DevNewbie1826/omo-webchat/internal/fileid"
	"github.com/DevNewbie1826/omo-webchat/internal/omorpc"
)

const (
	maxCompletedCompactions  = 8
	maxActivitySnapshotBytes = 64 << 10
	entriesPageMaxBytes      = 256 << 10
	entriesPageMaxCount      = 100
	// maxRecentMessageEntries bounds the replay-dedup map's payload keys.
	// Only ids whose entry_appended this session observed live are
	// remembered, so older warm-head history fills can never collide with
	// remembered ids.
	maxRecentMessageEntries = 64
	// maxRecentMessageEntryIDs bounds the appends remembered per identical
	// payload: only the newest occurrences can still be the pendingLive
	// frames of a current replay.
	maxRecentMessageEntryIDs = 8
	// hydrationTailBudget bounds the branch entries streamed before the
	// terminal live-tail page when the client negotiated progressive history.
	hydrationTailBudget = 60
	hydrationTailBytes  = 1 << 20
	// hydrationWarmChunk bounds each backward head page that warms the
	// earlier branch after the terminal page.
	hydrationWarmChunk = 100
	// SendOperationLedgerCapacity bounds request outcomes retained for reconnect replay.
	SendOperationLedgerCapacity = 64
	// busyAgentErrorPrefix is the observed response prefix when a prompt reaches
	// a route that is already processing another run.
	busyAgentErrorPrefix = "Agent is already processing"
)

var (
	activitySnapshotOrder = [2]string{"omo.task.updated", "omo.dag.updated"}
	streamSessionHistory  = coldhistory.Stream
	// streamTailFirstSessionHistory is the progressive seam: tail pages for
	// the bounded budget, then backward head chunks newest-first.
	streamTailFirstSessionHistory = coldhistory.StreamTailFirst
)

type closeTransaction struct {
	done chan struct{}
	err  error
	idle bool
}

type sendOperationPhase uint8

const (
	sendOperationAdmitted sendOperationPhase = iota
	sendOperationRetrying
	sendOperationTerminal
)

type sendOperation struct {
	phase     sendOperationPhase
	outcome   Frame
	err       error
	published bool
}

// A written send can outlive its RPC completion and every activity snapshot.
// Pointer identity also keeps independent sends without request IDs distinct.
type sendWrite struct {
	requestID string
}

type sendOperationOwner struct {
	mu                     sync.Mutex
	operations             map[string]sendOperation
	fifo                   []string
	detachedMutations      int
	retryRunAdmissionToken DetachedSendRetryToken
	nextRetryToken         uint64
	activeDetached         atomic.Int32
	unresolvedWrites       map[*sendWrite]struct{}
	unresolvedWriteCount   atomic.Int32
	detachedSettled        chan struct{}
	sessions               map[*Session]struct{}
}

// DetachedSendRetryToken identifies one recovery attempt's run-admission
// override. Only PrepareDetachedSendRetry can mint a valid token.
type DetachedSendRetryToken struct {
	owner *sendOperationOwner
	value uint64
}

type Session struct {
	manager *Manager
	client  *omorpc.Client
	// engine is the long-lived client of the engine that runs this chat and
	// engineTag qualifies its route keys; both are immutable once published.
	engine    *omorpc.Client
	engineTag string
	// Guarded by lifecycleMu; client and epoch remain immutable after release.
	attachClient                      *omorpc.Client
	attachStop                        chan struct{}
	chatID, cwd                       string
	durableID, routingID, sessionFile string
	// Immutable provider-binding incarnation, assigned before any replay queues.
	bindingID string
	resumed   bool
	queueSize int
	idleAfter time.Duration
	epoch     omorpc.EpochToken

	lifecycleMu                                                             sync.Mutex
	nameMu                                                                  sync.Mutex
	writePrepareMu                                                          sync.Mutex
	writePrepared                                                           bool
	closed, closing, resumable, invalidated                                 bool
	workAtLoss                                                              bool
	runAtLoss, compactionAtLoss                                             bool
	activityHydrationPending                                                bool
	activityRevision                                                        uint64
	quarantineErr                                                           *ExternalWriteError
	readyPublished                                                          bool
	promptInFlight, providerRunActive, compactionActive, localCommandActive bool
	promptResponse                                                          bool
	closeRunSettled                                                         bool
	closeRunReason                                                          string
	promptSeq, localCommandSeq, compactSeq                                  uint64
	compactRPCID, compactProviderID, compactPhase                           string
	completedCompactions                                                    map[string]struct{}
	completedCompactionFIFO                                                 [][]string
	completedUnpaired                                                       []string
	compactionDiagnostics                                                   [][2]string
	recentMessageEntries                                                    map[string][]recentMessageAppend
	recentMessageEntryFIFO                                                  []string
	messageSeq                                                              atomic.Uint64
	abortInFlight                                                           bool
	sendOwner                                                               *sendOperationOwner
	closeTxn                                                                *closeTransaction
	idleTimer                                                               *time.Timer
	activitySnapshots                                                       map[string]json.RawMessage
	activityContent                                                         activityContentCache
	activityLast                                                            [3]activityContentStamp
	activityOversized                                                       map[string]bool
	title, nameSource                                                       string
	// titleChangedAt is the instant the in-memory title last changed, through
	// any path. A daemon snapshot observed before it is stale and must not
	// revert the newer name. Guarded by lifecycleMu.
	titleChangedAt               time.Time
	inPlace, sessionFileObserved bool
	enrolledAttached             bool
	mainAttached                 bool
	sessionFileIdentity          os.FileInfo
	queueFileIdentity            os.FileInfo
	queueFileErr                 error
	queueHistoryEstablished      bool
	liveRevision                 liveRevision
	taskDigest                   *TaskDigest
	dagDigest                    *DagDigest
	dagSnapshots                 dagSnapshotCache
	taskSnapshots                taskSnapshotCache
	engineQueue                  EngineQueueSnapshot
	pendingApprovals             []*pendingApproval

	transcriptNotices transcriptNoticeState
	todoRead          todoReadState

	broadcast broadcaster
}

func newSession(m *Manager, chatID, cwd string, data omorpc.OpenSessionData, resumed bool, epoch omorpc.EpochToken, storedName ...string) *Session {
	var name, nameSource string
	if len(storedName) > 0 {
		name = storedName[0]
	}
	if len(storedName) > 1 {
		nameSource = storedName[1]
	}
	if nameSource == "" {
		nameSource = NameSourceAuto
	}
	s := &Session{
		manager: m, client: m.cfg.Client, engine: m.cfg.Client, chatID: chatID, cwd: cwd,
		bindingID: rand.Text(),
		durableID: data.State.SessionID, routingID: data.SessionID, sessionFile: data.State.SessionFile,
		resumed: resumed, queueSize: m.cfg.QueueSize, idleAfter: m.cfg.IdleAfter, epoch: epoch,
		title: name, nameSource: nameSource,
		engineQueue:          engineQueueFromState(data.State),
		completedCompactions: make(map[string]struct{}), activitySnapshots: make(map[string]json.RawMessage), activityOversized: make(map[string]bool),
	}
	// An open that adopts a name has already changed its title: a snapshot
	// observed before this instant is older than the name it carries.
	if s.title != "" {
		s.titleChangedAt = time.Now()
	}
	s.sendOwner = &sendOperationOwner{operations: make(map[string]sendOperation), sessions: map[*Session]struct{}{s: {}}}
	// Remember even native file identity before the first queue inspection.
	// An initially absent native path is different from later disappearance.
	s.queueFileIdentity, s.queueFileErr = fileid.Lstat(s.sessionFile)
	s.broadcast.onDetach = m.cfg.OnDetach
	s.hydrateActivityLocked(data.State)
	// A recovery query closes the gap between open's snapshot and route
	// publication. Subsequent live lifecycle activity supersedes hydration.
	s.activityHydrationPending = resumed
	return s
}

// inheritWork preserves unconfirmed ownership, not stale client run latches.
// Only explicit engine idle state or a live terminal can settle that ownership.
func (s *Session) inheritWork(prior *Session, state omorpc.SessionState) {
	if prior == nil || prior.durableID != s.durableID || prior.sessionFile != s.sessionFile || prior.cwd != s.cwd {
		return
	}
	prior.lifecycleMu.Lock()
	s.workAtLoss = prior.workAtLoss || prior.activeLocked()
	s.compactionAtLoss = prior.compactionAtLoss || prior.compactionActive
	s.runAtLoss = prior.runAtLoss || prior.promptInFlight || prior.providerRunActive || prior.localCommandActive || (prior.workAtLoss && !s.compactionAtLoss)
	if s.compactionAtLoss {
		s.compactSeq = prior.compactSeq
		s.compactRPCID, s.compactProviderID, s.compactPhase = prior.compactRPCID, prior.compactProviderID, prior.compactPhase
	}
	prior.lifecycleMu.Unlock()
	s.hydrateActivityLocked(state)
}

// Called before publication, or with lifecycleMu held before live activity.
func (s *Session) hydrateActivityLocked(state omorpc.SessionState) {
	if state.IsStreaming != nil {
		s.providerRunActive = *state.IsStreaming
	}
	if state.IsCompacting != nil {
		s.compactionActive = *state.IsCompacting
	}
	if state.IsStreaming == nil || state.IsCompacting == nil {
		// Unknown activity preserves the kind of work lost, including its
		// compaction correlation. It must not invent a prompt run that a
		// later compaction terminal cannot settle.
		s.providerRunActive = s.providerRunActive || s.runAtLoss
		s.compactionActive = s.compactionActive || s.compactionAtLoss
	}
	s.workAtLoss = s.workAtLoss && (s.providerRunActive || s.compactionActive)
	s.runAtLoss = s.workAtLoss && s.providerRunActive
	s.compactionAtLoss = s.workAtLoss && s.compactionActive
	if !s.compactionActive {
		s.compactRPCID, s.compactProviderID = "", ""
	}
}

func (s *Session) ChatID() string      { return s.chatID }
func (s *Session) ID() string          { return s.durableID }
func (s *Session) RoutingID() string   { return s.routingID }
func (s *Session) SessionFile() string { return s.sessionFile }
func (s *Session) BindingID() string   { return s.bindingID }

func (s *Session) prepareWrite(ctx context.Context) error {
	// Cursor preparation may mutate durable state, so it is inside the route's
	// write fence rather than preceding the quarantine check.
	s.lifecycleMu.Lock()
	_, routeErr := s.routeLocked()
	s.lifecycleMu.Unlock()
	if routeErr != nil {
		return routeErr
	}
	// Every provider mutation pays one metadata lookup. Lstat verifies the
	// acquired file identity and read permission without hashing or rereading
	// the transcript at this latency-sensitive fence.
	if err := s.verifySessionFileIdentity(s.sessionFile, ""); err != nil {
		drift := err.(*ExternalWriteError)
		s.quarantineExternalWrite(drift, nil)
		return drift
	}
	preparer, ok := s.manager.cfg.Store.(WritePreparer)
	if !ok {
		return nil
	}
	s.writePrepareMu.Lock()
	defer s.writePrepareMu.Unlock()
	if s.writePrepared {
		return nil
	}
	if err := preparer.PrepareWrite(ctx, s.chatID); err != nil {
		return err
	}
	s.writePrepared = true
	return nil
}

func (s *Session) Resumable() bool {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	return s.resumable
}

// acquisitionError reports route state in the same priority order as writes.
// In particular, quarantine remains terminal even if transport invalidation
// subsequently marks the provider route resumable.
func (s *Session) acquisitionError() error {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	_, err := s.routeLocked()
	return err
}

// HistoryQuarantined reports whether an external write invalidated this route.
func (s *Session) HistoryQuarantined() bool {
	var drift *ExternalWriteError
	return errors.As(s.acquisitionError(), &drift)
}

func (s *Session) operationOwner() *sendOperationOwner {
	if s.sendOwner == nil {
		s.sendOwner = &sendOperationOwner{operations: make(map[string]sendOperation), sessions: map[*Session]struct{}{s: {}}}
	}
	return s.sendOwner
}

func (s *Session) inheritSendOperations(prior *Session) {
	if prior == nil || prior == s {
		return
	}
	s.inheritSendOperationOwner(prior.operationOwner())
}

func (s *Session) inheritSendOperationOwner(owner *sendOperationOwner) {
	if owner == nil || owner == s.sendOwner {
		return
	}
	prior := s.operationOwner()
	prior.mu.Lock()
	delete(prior.sessions, s)
	prior.mu.Unlock()
	owner.mu.Lock()
	s.sendOwner = owner
	owner.sessions[s] = struct{}{}
	owner.mu.Unlock()
}

func (s *Session) releaseSendOperations() {
	if s.sendOwner == nil {
		return
	}
	s.sendOwner.mu.Lock()
	delete(s.sendOwner.sessions, s)
	s.sendOwner.mu.Unlock()
}

func (o *sendOperationOwner) rearmIdle() {
	if o.activeDetached.Load() != 0 {
		return
	}
	o.mu.Lock()
	sessions := make([]*Session, 0, len(o.sessions))
	for s := range o.sessions {
		sessions = append(sessions, s)
	}
	o.mu.Unlock()
	for _, s := range sessions {
		s.lifecycleMu.Lock()
		s.scheduleIdleLocked()
		s.lifecycleMu.Unlock()
	}
}

func (s *Session) routeLocked() (string, error) {
	if s.quarantineErr != nil {
		return "", s.quarantineErr
	}
	if s.closed || s.closing {
		return "", ErrSessionClosed
	}
	if s.resumable {
		return "", ErrSessionResumable
	}
	return s.routingID, nil
}

// RunSnapshot returns the client-visible run latches atomically.
func (s *Session) RunSnapshot() RunSnapshot {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	return RunSnapshot{
		Streaming:  s.promptInFlight || s.providerRunActive || s.localCommandActive,
		Compacting: s.compactionActive,
	}
}

func (s *Session) EngineQueueSnapshot() EngineQueueSnapshot {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	return cloneEngineQueue(s.engineQueue)
}

func engineQueueFromState(state omorpc.SessionState) EngineQueueSnapshot {
	return EngineQueueSnapshot{PendingMessageCount: state.PendingMessageCount, Ordered: append([]omorpc.QueuedMessage(nil), state.Ordered...)}
}

func cloneEngineQueue(snapshot EngineQueueSnapshot) EngineQueueSnapshot {
	snapshot.Ordered = append([]omorpc.QueuedMessage(nil), snapshot.Ordered...)
	return snapshot
}

func (s *Session) notifyRunSettledLocked() {
	if s.manager != nil {
		if callback := s.manager.cfg.OnRunSettled; callback != nil {
			callback(s.chatID, s)
		}
	}
}

func (s *Session) SendPrompt(ctx context.Context, msg string, images []map[string]string) error {
	return s.sendPrompt(ctx, msg, images, false, "")
}

// SendPromptDetached admits a prompt through the provider write and leaves
// response completion to the session callback.
func (s *Session) SendPromptDetached(ctx context.Context, msg string, images []map[string]string) error {
	return s.SendPromptDetachedWithRequestID(ctx, msg, images, "")
}

// SendPromptDetachedWithRequestID preserves browser operation identity through
// detached response completion.
func (s *Session) SendPromptDetachedWithRequestID(ctx context.Context, msg string, images []map[string]string, requestID string) error {
	return s.SendPromptDetachedWithRequestIDAndCompletion(ctx, msg, images, requestID, nil)
}

// SendPromptDetachedWithRequestIDAndCompletion transfers terminal outcome
// ownership to complete while retaining the ordinary admission ledger entry.
func (s *Session) SendPromptDetachedWithRequestIDAndCompletion(ctx context.Context, msg string, images []map[string]string, requestID string, complete func(error)) error {
	if prior, duplicate := s.beginSendOperation(requestID); duplicate {
		return prior
	}
	err := s.sendPrompt(ctx, msg, images, true, requestID, complete)
	s.recordSendOperation(requestID, err)
	return err
}

func (s *Session) sendPrompt(ctx context.Context, msg string, images []map[string]string, detached bool, requestID string, detachedComplete ...func(error)) error {
	var sendComplete func(error)
	if len(detachedComplete) != 0 {
		sendComplete = detachedComplete[0]
	}
	if err := s.prepareWrite(ctx); err != nil {
		return err
	}
	s.lifecycleMu.Lock()
	if s.compactionActive {
		s.lifecycleMu.Unlock()
		return ErrCompactionInFlight
	}
	if s.promptInFlight || s.providerRunActive || s.localCommandActive {
		s.lifecycleMu.Unlock()
		return ErrPromptInFlight
	}
	route, err := s.routeLocked()
	if err != nil {
		s.lifecycleMu.Unlock()
		return err
	}
	s.observeLiveActivityLocked()
	s.promptSeq++
	seq := s.promptSeq
	s.promptInFlight = true
	s.promptResponse = false
	s.localCommandActive = false
	s.cancelIdleLocked()
	s.notifyActivityLocked()
	s.lifecycleMu.Unlock()

	complete := func(_ *omorpc.Response, _ omorpc.EpochToken, callErr error) {
		callErr = s.classifySendError(callErr)
		if callErr != nil && strings.HasPrefix(callErr.Error(), busyAgentErrorPrefix) {
			s.lifecycleMu.Lock()
			ownsPrompt := s.promptSeq == seq && s.promptInFlight
			s.lifecycleMu.Unlock()
			if !ownsPrompt {
				s.completePrompt(seq, msg, callErr)
				if detached {
					s.finishDetachedSend(callErr, "chat.send", requestID, sendComplete)
				}
				return
			}
			steerComplete := func(_ *omorpc.Response, _ omorpc.EpochToken, steerErr error) {
				steerErr = s.classifySendError(steerErr)
				s.completePrompt(seq, msg, steerErr)
				if detached {
					s.finishDetachedSend(steerErr, "chat.send", requestID, sendComplete)
				}
			}
			if detached {
				if steerErr := s.callDetachedSend(ctx, omorpc.Steer{SessionID: route, Message: msg, Images: images}, requestID, steerComplete); steerErr != nil {
					steerErr = s.classifySendError(steerErr)
					s.completePrompt(seq, msg, steerErr)
					s.finishDetachedSend(steerErr, "chat.send", requestID, sendComplete)
				}
				return
			}
			_, _ = s.client.CallRetained(ctx, omorpc.Steer{SessionID: route, Message: msg, Images: images}, steerComplete)
			return
		}
		s.completePrompt(seq, msg, callErr)
		if detached {
			s.finishDetachedSend(callErr, "chat.send", requestID, sendComplete)
		}
	}
	if detached {
		err = s.callDetachedSend(ctx, omorpc.Prompt{SessionID: route, Message: msg, Images: images}, requestID, complete)
		if err != nil {
			err = s.classifySendError(err)
			s.completePrompt(seq, msg, err)
		}
		return err
	}

	var retryErr error
	_, err = s.client.CallRetained(ctx, omorpc.Prompt{SessionID: route, Message: msg, Images: images}, func(resp *omorpc.Response, epoch omorpc.EpochToken, callErr error) {
		callErr = s.classifySendError(callErr)
		if callErr != nil && strings.HasPrefix(callErr.Error(), busyAgentErrorPrefix) {
			s.lifecycleMu.Lock()
			ownsPrompt := s.promptSeq == seq && s.promptInFlight
			s.lifecycleMu.Unlock()
			if !ownsPrompt {
				retryErr = callErr
				s.completePrompt(seq, msg, callErr)
				return
			}
			_, retryErr = s.client.CallRetained(ctx, omorpc.Steer{SessionID: route, Message: msg, Images: images}, func(_ *omorpc.Response, _ omorpc.EpochToken, steerErr error) {
				steerErr = s.classifySendError(steerErr)
				s.completePrompt(seq, msg, steerErr)
			})
			retryErr = s.classifySendError(retryErr)
			return
		}
		retryErr = callErr
		complete(resp, epoch, callErr)
	})
	if err != nil && strings.HasPrefix(err.Error(), busyAgentErrorPrefix) {
		return retryErr
	}
	return s.classifySendError(err)
}

func (s *Session) completePrompt(seq uint64, msg string, callErr error) {
	s.noteTransportError(callErr)
	s.lifecycleMu.Lock()
	if s.promptSeq == seq {
		if callErr != nil && !s.providerRunActive {
			s.promptInFlight = false
			s.localCommandActive = false
			s.promptResponse = false
			s.scheduleIdleLocked()
		} else if callErr == nil {
			s.promptResponse = true
			if s.localCommandActive && s.localCommandSeq == seq {
				s.completeLocalCommandLocked(seq)
			}
		}
		s.notifyActivityLocked()
	}
	s.lifecycleMu.Unlock()
	if callErr == nil {
		s.applyAutoTitle(context.Background(), msg)
	}
}

func (s *Session) SendSteer(ctx context.Context, msg string) error {
	return s.sendDuringRun(ctx, false, "", DetachedSendRetryToken{}, func(route string) omorpc.Command {
		return omorpc.Steer{SessionID: route, Message: msg}
	})
}

// SendSteerDetached admits an in-run steer without waiting for its response.
func (s *Session) SendSteerDetached(ctx context.Context, msg string) error {
	return s.SendSteerDetachedWithRequestID(ctx, msg, "")
}

// SendSteerDetachedWithRequestID preserves browser operation identity through
// detached response completion.
func (s *Session) SendSteerDetachedWithRequestID(ctx context.Context, msg, requestID string) error {
	return s.SendSteerDetachedWithRequestIDAndCompletion(ctx, msg, requestID, nil)
}

func (s *Session) SendSteerDetachedWithRequestIDAndCompletion(ctx context.Context, msg, requestID string, complete func(error)) error {
	return s.sendSteerDetached(ctx, msg, requestID, DetachedSendRetryToken{}, complete)
}

// SendSteerDetachedWithRetryToken consumes the run admission preserved for a
// specific recovered operation.
func (s *Session) SendSteerDetachedWithRetryToken(ctx context.Context, msg, requestID string, retryToken DetachedSendRetryToken, complete func(error)) error {
	return s.sendSteerDetached(ctx, msg, requestID, retryToken, complete)
}

func (s *Session) sendSteerDetached(ctx context.Context, msg, requestID string, retryToken DetachedSendRetryToken, complete func(error)) error {
	if prior, duplicate := s.beginSendOperation(requestID); duplicate {
		return prior
	}
	err := s.sendDuringRun(ctx, true, requestID, retryToken, func(route string) omorpc.Command {
		return omorpc.Steer{SessionID: route, Message: msg}
	}, complete)
	s.recordSendOperation(requestID, err)
	return err
}

func (s *Session) SendFollowUp(ctx context.Context, msg string, images []map[string]string) error {
	return s.sendDuringRun(ctx, false, "", DetachedSendRetryToken{}, func(route string) omorpc.Command {
		return omorpc.FollowUp{SessionID: route, Message: msg, Images: images}
	})
}

// SendFollowUpDetached admits an in-run follow-up without waiting for its response.
func (s *Session) SendFollowUpDetached(ctx context.Context, msg string, images []map[string]string) error {
	return s.SendFollowUpDetachedWithRequestID(ctx, msg, images, "")
}

// SendFollowUpDetachedWithRequestID preserves browser operation identity
// through detached response completion.
func (s *Session) SendFollowUpDetachedWithRequestID(ctx context.Context, msg string, images []map[string]string, requestID string) error {
	return s.SendFollowUpDetachedWithRequestIDAndCompletion(ctx, msg, images, requestID, nil)
}

func (s *Session) SendFollowUpDetachedWithRequestIDAndCompletion(ctx context.Context, msg string, images []map[string]string, requestID string, complete func(error)) error {
	return s.sendFollowUpDetached(ctx, msg, images, requestID, DetachedSendRetryToken{}, complete)
}

// SendFollowUpDetachedWithRetryToken consumes the run admission preserved for
// a specific recovered operation.
func (s *Session) SendFollowUpDetachedWithRetryToken(ctx context.Context, msg string, images []map[string]string, requestID string, retryToken DetachedSendRetryToken, complete func(error)) error {
	return s.sendFollowUpDetached(ctx, msg, images, requestID, retryToken, complete)
}

func (s *Session) sendFollowUpDetached(ctx context.Context, msg string, images []map[string]string, requestID string, retryToken DetachedSendRetryToken, complete func(error)) error {
	if prior, duplicate := s.beginSendOperation(requestID); duplicate {
		return prior
	}
	err := s.sendDuringRun(ctx, true, requestID, retryToken, func(route string) omorpc.Command {
		return omorpc.FollowUp{SessionID: route, Message: msg, Images: images}
	}, complete)
	s.recordSendOperation(requestID, err)
	return err
}

func (s *Session) sendDuringRun(ctx context.Context, detached bool, requestID string, retryToken DetachedSendRetryToken, command func(string) omorpc.Command, detachedComplete ...func(error)) error {
	var sendComplete func(error)
	if len(detachedComplete) != 0 {
		sendComplete = detachedComplete[0]
	}
	if err := s.prepareWrite(ctx); err != nil {
		return err
	}
	retryAdmission := s.consumeRetryRunAdmission(retryToken)
	s.lifecycleMu.Lock()
	// Steer and follow-up are accepted while a prompt, provider run, or
	// standalone compaction is active and queue with that work. A replacement
	// route may not have observed the original run events, so an admitted retry
	// carries exactly one authoritative in-run admission across that boundary.
	active := s.promptInFlight || s.providerRunActive || s.compactionActive
	if !active && !retryAdmission {
		s.lifecycleMu.Unlock()
		return ErrPromptInFlight
	}
	route, err := s.routeLocked()
	s.lifecycleMu.Unlock()
	if err != nil {
		return err
	}
	complete := func(_ *omorpc.Response, _ omorpc.EpochToken, callErr error) {
		callErr = s.classifySendError(callErr)
		s.noteTransportError(callErr)
		if detached {
			s.finishDetachedSend(callErr, "chat.send", requestID, sendComplete)
		}
	}
	if detached {
		err = s.callDetachedSend(ctx, command(route), requestID, complete)
		if err != nil {
			err = s.classifySendError(err)
			s.noteTransportError(err)
		}
		return err
	}
	_, err = s.client.CallRetained(ctx, command(route), complete)
	return s.classifySendError(err)
}

func (s *Session) callDetachedSend(ctx context.Context, command omorpc.Command, requestID string, complete func(*omorpc.Response, omorpc.EpochToken, error)) error {
	owner := s.operationOwner()
	write := &sendWrite{requestID: requestID}
	owner.mu.Lock()
	if owner.unresolvedWrites == nil {
		owner.unresolvedWrites = make(map[*sendWrite]struct{})
	}
	owner.unresolvedWrites[write] = struct{}{}
	owner.unresolvedWriteCount.Store(int32(len(owner.unresolvedWrites)))
	owner.mu.Unlock()
	// Register before attempting the write so epoch invalidation cannot miss
	// ownership. A synchronous failure proves no detached response is pending.
	err := s.callDetachedMutation(ctx, command, func(resp *omorpc.Response, epoch omorpc.EpochToken, callErr error) {
		if resp != nil {
			owner.mu.Lock()
			owner.settleSendWriteLocked(write)
			owner.mu.Unlock()
		}
		complete(resp, epoch, callErr)
	})
	if err != nil {
		owner.mu.Lock()
		owner.settleSendWriteLocked(write)
		owner.mu.Unlock()
		owner.rearmIdle()
	}
	return err
}

func (o *sendOperationOwner) settleSendWriteLocked(write *sendWrite) {
	delete(o.unresolvedWrites, write)
	o.unresolvedWriteCount.Store(int32(len(o.unresolvedWrites)))
}

func (s *Session) hasUnresolvedSendLocked() bool {
	return s.sendOwner != nil && s.sendOwner.unresolvedWriteCount.Load() != 0
}

func (s *Session) recoveryWorkLocked() bool {
	return s.workAtLoss || s.hasUnresolvedSendLocked()
}

func (s *Session) observeLiveActivityLocked() {
	s.activityRevision++
	s.activityHydrationPending = s.hasUnresolvedSendLocked()
}

func (s *Session) callDetachedMutation(ctx context.Context, command omorpc.Command, complete func(*omorpc.Response, omorpc.EpochToken, error)) error {
	owner := s.operationOwner()
	owner.mu.Lock()
	if owner.detachedMutations >= DetachedMutationLimit {
		owner.mu.Unlock()
		return fmt.Errorf("%w: maximum %d outstanding operations", ErrSendBackpressure, DetachedMutationLimit)
	}
	owner.detachedMutations++
	owner.activeDetached.Add(1)
	owner.mu.Unlock()

	err := s.client.CallDetached(ctx, command, func(resp *omorpc.Response, epoch omorpc.EpochToken, callErr error) {
		owner.mu.Lock()
		owner.detachedMutations--
		owner.mu.Unlock()
		complete(resp, epoch, callErr)
		if owner.activeDetached.Add(-1) == 0 {
			owner.notifyDetachedSettled()
		}
		owner.rearmIdle()
	})
	if err != nil {
		owner.mu.Lock()
		owner.detachedMutations--
		owner.mu.Unlock()
		if owner.activeDetached.Add(-1) == 0 {
			owner.notifyDetachedSettled()
		}
		owner.rearmIdle()
	}
	return err
}

func (o *sendOperationOwner) notifyDetachedSettled() {
	o.mu.Lock()
	settled := o.detachedSettled
	o.mu.Unlock()
	if settled != nil {
		select {
		case settled <- struct{}{}:
		default:
		}
	}
}

func (s *Session) finishDetachedSend(err error, command, requestID string, complete func(error)) {
	if complete != nil {
		if err != nil {
			s.lifecycleMu.Lock()
			switch {
			case s.quarantineErr != nil:
				err = s.quarantineErr
			case s.resumable:
				// A detached completion only fires after the frame was written,
				// so an error that was not already classified as a definitive
				// provider rejection is an ambiguous post-write loss: the provider
				// may still apply the original request. Preserve that
				// ambiguity — rewriting it into ErrSessionResumable would license
				// an automatic resend that can duplicate the prompt.
				if !errors.Is(err, ErrSessionResumable) && !errors.Is(err, ErrSendOutcomeUnknown) {
					err = fmt.Errorf("%w: %w", ErrSendOutcomeUnknown, err)
				}
			case s.closed || s.closing:
				if !errors.Is(err, ErrSessionClosed) {
					err = ErrSessionClosed
				}
			}
			s.lifecycleMu.Unlock()
		}
		complete(err)
		return
	}
	s.publishDetachedOutcome(err, command, requestID)
}

// PrepareDetachedSendRetry atomically claims the one retry owned by an
// admitted operation and returns its opaque lifecycle token. A completion that
// wins first leaves a terminal outcome and prevents the mutation from repeating.
func (s *Session) PrepareDetachedSendRetry(requestID string, preserveRunAdmission bool) (DetachedSendRetryToken, bool) {
	owner := s.operationOwner()
	owner.mu.Lock()
	defer owner.mu.Unlock()
	if requestID != "" {
		operation, ok := owner.operations[requestID]
		if !ok || operation.phase != sendOperationAdmitted {
			return DetachedSendRetryToken{}, false
		}
		operation.phase = sendOperationRetrying
		owner.operations[requestID] = operation
	}
	owner.nextRetryToken++
	if owner.nextRetryToken == 0 {
		owner.nextRetryToken++
	}
	token := DetachedSendRetryToken{owner: owner, value: owner.nextRetryToken}
	if preserveRunAdmission {
		owner.retryRunAdmissionToken = token
	}
	return token, true
}

// RetireDetachedSendRetry abandons an unconsumed run-admission override. A
// different operation's token, including an unrelated empty-ID completion,
// cannot retire the slot.
func (s *Session) RetireDetachedSendRetry(token DetachedSendRetryToken) {
	owner := s.operationOwner()
	owner.mu.Lock()
	if token.value != 0 && owner.retryRunAdmissionToken == token {
		owner.retryRunAdmissionToken = DetachedSendRetryToken{}
	}
	owner.mu.Unlock()
}

// CompleteDetachedSend publishes and retains a terminal outcome after
// transparent recovery has either completed or exhausted its single retry.
func (s *Session) CompleteDetachedSend(requestID string, err error) {
	s.publishDetachedOutcomeWithPolicy(err, "chat.send", requestID, false)
}

// PublishSendOperationError publishes an acquisition failure as the terminal
// outcome for the original request, replacing a synchronous admission error.
func (s *Session) PublishSendOperationError(requestID string, info ErrorInfo) {
	frame := Frame{Kind: FrameError, SessionID: s.durableID, Command: "chat.send", RequestID: requestID, Data: info}
	owner := s.operationOwner()
	owner.mu.Lock()
	if requestID != "" {
		operation, ok := owner.operations[requestID]
		if !ok || operation.published {
			owner.mu.Unlock()
			return
		}
		operation.phase = sendOperationTerminal
		operation.outcome = frame
		operation.err = errors.New(info.Message)
		operation.published = true
		owner.operations[requestID] = operation
	}
	owner.publishLocked(frame)
	owner.mu.Unlock()
}

func (s *Session) publishDetachedOutcome(err error, command, requestID string) {
	s.publishDetachedOutcomeWithPolicy(err, command, requestID, true)
}

func (s *Session) publishDetachedOutcomeWithPolicy(err error, command, requestID string, suppressResumable bool) {
	// Every completion path (including a recovery retry) must withhold an
	// ambiguous post-write result. Only explicit replay may deduplicate it.
	if errors.Is(err, ErrSendOutcomeUnknown) || suppressResumable && errors.Is(err, ErrSessionResumable) || err == nil && requestID == "" {
		return
	}
	owner := s.operationOwner()
	owner.mu.Lock()
	if requestID == "" {
		frame := s.sendOperationFrameLocked("", err)
		frame.Command = command
		owner.publishLocked(frame)
		owner.mu.Unlock()
		return
	}
	// Only this operation's authoritative outcome can retire its written
	// ownership. Idle snapshots and unrelated lifecycle terminals cannot.
	for write := range owner.unresolvedWrites {
		if write.requestID == requestID {
			owner.settleSendWriteLocked(write)
		}
	}
	_, _ = s.completeSendOperationLocked(requestID, err)
	operation, ok := owner.operations[requestID]
	if ok && operation.phase == sendOperationTerminal && !operation.published {
		operation.outcome.Command = command
		operation.published = true
		owner.operations[requestID] = operation
		owner.publishLocked(operation.outcome)
	}
	owner.mu.Unlock()
	owner.rearmIdle()
}

func (o *sendOperationOwner) publishLocked(frame Frame) {
	for target := range o.sessions {
		target.lifecycleMu.Lock()
		if !target.closed {
			target.publishLocked(frame)
		}
		target.lifecycleMu.Unlock()
	}
}

// SendOperationResult checks the shared request ledger without admitting a
// mutation. Queue admission uses this before re-enqueueing an explicit replay.
func (s *Session) SendOperationResult(requestID string) (error, bool) {
	if requestID == "" {
		return nil, false
	}
	owner := s.operationOwner()
	owner.mu.Lock()
	defer owner.mu.Unlock()
	operation, ok := owner.operations[requestID]
	return operation.err, ok
}

func (s *Session) beginSendOperation(requestID string) (error, bool) {
	if requestID == "" {
		return nil, false
	}
	owner := s.operationOwner()
	owner.mu.Lock()
	defer owner.mu.Unlock()
	if operation, ok := owner.operations[requestID]; ok {
		if operation.phase == sendOperationRetrying {
			operation.phase = sendOperationAdmitted
			owner.operations[requestID] = operation
			return nil, false
		}
		return operation.err, true
	}
	if len(owner.fifo) >= SendOperationLedgerCapacity {
		terminal := -1
		for i, id := range owner.fifo {
			if owner.operations[id].phase == sendOperationTerminal {
				terminal = i
				break
			}
		}
		if terminal < 0 {
			return fmt.Errorf("%w: maximum %d operations are still in flight", ErrSendBackpressure, SendOperationLedgerCapacity), true
		}
		delete(owner.operations, owner.fifo[terminal])
		copy(owner.fifo[terminal:], owner.fifo[terminal+1:])
		owner.fifo = owner.fifo[:len(owner.fifo)-1]
	}
	owner.operations[requestID] = sendOperation{phase: sendOperationAdmitted}
	owner.fifo = append(owner.fifo, requestID)
	return nil, false
}

// recordSendOperation stores the synchronous admission outcome. A failed
// admission is terminal because no provider response remains outstanding. Its
// broadcast remains separately claimable by the transport completion path.
func (s *Session) recordSendOperation(requestID string, err error) {
	if requestID == "" {
		return
	}
	owner := s.operationOwner()
	owner.mu.Lock()
	if operation, ok := owner.operations[requestID]; ok && operation.phase != sendOperationTerminal {
		operation.outcome = s.sendOperationFrameLocked(requestID, err)
		operation.err = err
		if err != nil && !errors.Is(err, ErrSessionResumable) && !errors.Is(err, ErrSessionClosed) {
			operation.phase = sendOperationTerminal
		}
		owner.operations[requestID] = operation
	}
	owner.mu.Unlock()
}

// completeSendOperation records the provider response as the terminal outcome.
func (s *Session) completeSendOperation(requestID string, err error) {
	if requestID == "" {
		return
	}
	owner := s.operationOwner()
	owner.mu.Lock()
	s.completeSendOperationLocked(requestID, err)
	owner.mu.Unlock()
}

// completeSendOperationLocked returns the retained terminal snapshot and
// whether this caller won completion. sendOwner.mu is held.
func (s *Session) completeSendOperationLocked(requestID string, err error) (Frame, bool) {
	frame := s.sendOperationFrameLocked(requestID, err)
	operation, ok := s.sendOwner.operations[requestID]
	if !ok || operation.phase == sendOperationTerminal {
		return frame, false
	}
	operation.phase = sendOperationTerminal
	operation.outcome = frame
	if err == nil {
		operation.outcome.Phase = "completed"
	}
	operation.err = err
	s.sendOwner.operations[requestID] = operation
	return operation.outcome, true
}

func (s *Session) consumeRetryRunAdmission(token DetachedSendRetryToken) bool {
	owner := s.operationOwner()
	owner.mu.Lock()
	defer owner.mu.Unlock()
	if token.value == 0 || owner.retryRunAdmissionToken != token {
		return false
	}
	owner.retryRunAdmissionToken = DetachedSendRetryToken{}
	return true
}

func (s *Session) sendOperationFrameLocked(requestID string, err error) Frame {
	if err == nil {
		return Frame{Kind: FrameAck, SessionID: s.durableID, Command: "chat.send", RequestID: requestID}
	}
	info := ErrorInfo{Code: "provider_error", Message: err.Error()}
	switch {
	case errors.Is(err, ErrSessionResumable):
		info.Code = "session_unloaded"
		info.Message = "provider unloaded the session"
	case errors.Is(err, ErrPromptInFlight):
		info.Code = "prompt_in_flight"
	case errors.Is(err, ErrCompactionInFlight):
		info.Code = "compaction_in_flight"
	case errors.Is(err, ErrSendBackpressure):
		info.Code = "send_backpressure"
	default:
		var drift *ExternalWriteError
		if errors.As(err, &drift) {
			info.Code = "external-write-detected"
			info.KnownLeaf = drift.KnownLeaf
			info.ObservedLeaf = drift.ObservedLeaf
		}
	}
	return Frame{Kind: FrameError, SessionID: s.durableID, Command: "chat.send", RequestID: requestID, Data: info}
}

func (s *Session) completeLocalCommandLocked(seq uint64) {
	if s.promptSeq != seq || !s.promptInFlight || !s.localCommandActive {
		return
	}
	s.promptInFlight = false
	s.providerRunActive = false
	s.localCommandActive = false
	s.promptResponse = false
	s.publishLocked(Frame{Kind: FrameRunDone, SessionID: s.durableID, Data: RunInfo{Reason: "local_command"}})
	s.scheduleIdleLocked()
	s.notifyRunSettledLocked()
}

func (s *Session) Abort(ctx context.Context) error {
	if err := s.prepareWrite(ctx); err != nil {
		return err
	}
	s.lifecycleMu.Lock()
	route, err := s.routeLocked()
	if err != nil {
		s.lifecycleMu.Unlock()
		return err
	}
	if s.abortInFlight {
		s.lifecycleMu.Unlock()
		return nil
	}
	s.abortInFlight = true
	s.lifecycleMu.Unlock()
	err = s.client.CallDetached(ctx, omorpc.Abort{SessionID: route}, func(_ *omorpc.Response, _ omorpc.EpochToken, callErr error) {
		s.noteTransportError(callErr)
		s.lifecycleMu.Lock()
		s.abortInFlight = false
		s.lifecycleMu.Unlock()
		s.publishDetachedOutcome(callErr, "chat.abort", "")
	})
	if err != nil {
		s.noteTransportError(err)
		s.lifecycleMu.Lock()
		s.abortInFlight = false
		s.lifecycleMu.Unlock()
	}
	return err
}

func (s *Session) Compact(ctx context.Context) error {
	return s.compact(ctx, false)
}

// CompactDetached admits compaction through the provider write and leaves
// response completion to the session callback.
func (s *Session) CompactDetached(ctx context.Context) error {
	return s.compact(ctx, true)
}

func (s *Session) compact(ctx context.Context, detached bool) error {
	if err := s.prepareWrite(ctx); err != nil {
		return err
	}
	s.lifecycleMu.Lock()
	if s.promptInFlight || s.providerRunActive || s.compactionActive || s.localCommandActive {
		s.lifecycleMu.Unlock()
		return ErrCompactionInFlight
	}
	route, err := s.routeLocked()
	if err != nil {
		s.lifecycleMu.Unlock()
		return err
	}
	s.observeLiveActivityLocked()
	s.compactSeq++
	seq := s.compactSeq
	s.compactionActive = true
	s.compactRPCID = fmt.Sprintf("compact-%d", seq)
	s.compactProviderID = ""
	s.compactPhase = "manual"
	rpcID := s.compactRPCID
	s.cancelIdleLocked()
	s.publishLocked(Frame{Kind: FrameCompactionStart, SessionID: s.durableID, RequestID: rpcID, Data: CompactionInfo{Phase: "manual"}})
	s.lifecycleMu.Unlock()

	complete := func(_ *omorpc.Response, _ omorpc.EpochToken, completionErr error) {
		s.completeCompact(seq, rpcID, completionErr)
	}
	if detached {
		callErr := s.callDetachedMutation(ctx, omorpc.Compact{SessionID: route}, complete)
		if callErr != nil {
			s.completeCompact(seq, rpcID, callErr)
		}
		return callErr
	}
	_, callErr := s.client.CallRetained(ctx, omorpc.Compact{SessionID: route}, complete)
	return callErr
}

func (s *Session) completeCompact(seq uint64, rpcID string, callErr error) {
	s.noteTransportError(callErr)
	s.lifecycleMu.Lock()
	if s.compactSeq == seq && s.compactionActive && s.compactRPCID == rpcID {
		providerID := s.compactProviderID
		s.compactionActive = false
		s.rememberCompletedCompactionLocked(rpcID, providerID)
		if providerID == "" {
			s.completedUnpaired = append(s.completedUnpaired, rpcID)
			if len(s.completedUnpaired) > maxCompletedCompactions {
				s.completedUnpaired = s.completedUnpaired[len(s.completedUnpaired)-maxCompletedCompactions:]
			}
		}
		info := CompactionInfo{Phase: "manual"}
		if callErr != nil {
			info.Error = callErr.Error()
		}
		s.publishLocked(Frame{Kind: FrameCompactionDone, SessionID: s.durableID, RequestID: rpcID, Data: info})
		s.compactRPCID = ""
		s.compactProviderID = ""
		s.scheduleIdleLocked()
		if !s.promptInFlight && !s.providerRunActive && !s.localCommandActive {
			s.notifyRunSettledLocked()
		}
	}
	s.lifecycleMu.Unlock()
}

func (s *Session) rememberCompletedCompactionLocked(ids ...string) {
	unique := make([]string, 0, len(ids))
	for _, id := range ids {
		if id == "" {
			continue
		}
		if _, exists := s.completedCompactions[id]; exists {
			continue
		}
		s.completedCompactions[id] = struct{}{}
		unique = append(unique, id)
	}
	if len(unique) == 0 {
		return
	}
	s.completedCompactionFIFO = append(s.completedCompactionFIFO, unique)
	if len(s.completedCompactionFIFO) > maxCompletedCompactions {
		old := s.completedCompactionFIFO[0]
		s.completedCompactionFIFO = s.completedCompactionFIFO[1:]
		for _, id := range old {
			delete(s.completedCompactions, id)
		}
	}
}

func (s *Session) SetModel(ctx context.Context, provider, modelID, requestID string) error {
	return s.control(ctx, "set_model", requestID, func(route string) omorpc.Command {
		return omorpc.SetModel{SessionID: route, Provider: provider, ModelID: modelID}
	})
}

func (s *Session) SetThinking(ctx context.Context, level, requestID string) error {
	return s.control(ctx, "set_thinking", requestID, func(route string) omorpc.Command {
		return omorpc.SetThinkingLevel{SessionID: route, Level: level}
	})
}

func (s *Session) control(ctx context.Context, command, requestID string, build func(string) omorpc.Command) error {
	if err := s.prepareWrite(ctx); err != nil {
		return err
	}
	s.lifecycleMu.Lock()
	route, err := s.routeLocked()
	s.lifecycleMu.Unlock()
	if err != nil {
		return err
	}
	_, err = s.client.CallRetained(ctx, build(route), func(_ *omorpc.Response, _ omorpc.EpochToken, callErr error) {
		s.completeControl(command, requestID, callErr)
	})
	return err
}

func (s *Session) completeControl(command, requestID string, callErr error) {
	s.noteTransportError(callErr)
	s.lifecycleMu.Lock()
	data := map[string]any{"success": callErr == nil}
	if callErr != nil {
		data["message"] = callErr.Error()
	}
	s.publishLocked(Frame{Kind: FrameControlResult, SessionID: s.durableID, Command: command, RequestID: requestID, Data: data})
	s.lifecycleMu.Unlock()
}

func (s *Session) QueryState(ctx context.Context) (*omorpc.SessionState, error) {
	s.lifecycleMu.Lock()
	route, err := s.routeLocked()
	activityRevision := s.activityRevision
	s.lifecycleMu.Unlock()
	if err != nil {
		return nil, err
	}
	resp, err := s.client.Call(ctx, omorpc.GetState{SessionID: route})
	if err != nil {
		err = s.classifyRouteError(err)
		s.noteTransportError(err)
		return nil, err
	}
	var out omorpc.SessionState
	if err := json.Unmarshal(resp.Data, &out); err != nil {
		return nil, err
	}
	s.lifecycleMu.Lock()
	s.engineQueue = engineQueueFromState(out)
	if (s.activityHydrationPending || s.hasUnresolvedSendLocked()) && activityRevision == s.activityRevision && !s.resumable && !s.closed {
		s.hydrateActivityLocked(out)
		s.notifyActivityLocked()
		s.activityHydrationPending = out.IsStreaming == nil || out.IsCompacting == nil || s.hasUnresolvedSendLocked()
		if s.activeLocked() || s.recoveryWorkLocked() {
			s.cancelIdleLocked()
		} else {
			s.scheduleIdleLocked()
		}
	}
	s.lifecycleMu.Unlock()
	return &out, nil
}

func (s *Session) ClearQueue(ctx context.Context) error {
	if err := s.prepareWrite(ctx); err != nil {
		return err
	}
	s.lifecycleMu.Lock()
	route, err := s.routeLocked()
	s.lifecycleMu.Unlock()
	if err != nil {
		return err
	}
	if _, err := s.client.Call(ctx, omorpc.ClearQueue{SessionID: route}); err != nil {
		s.noteTransportError(err)
		return err
	}
	s.lifecycleMu.Lock()
	s.engineQueue = EngineQueueSnapshot{Ordered: []omorpc.QueuedMessage{}}
	s.lifecycleMu.Unlock()
	return nil
}

func (s *Session) Models(ctx context.Context) ([]Model, error) {
	s.lifecycleMu.Lock()
	route, err := s.routeLocked()
	s.lifecycleMu.Unlock()
	if err != nil {
		return nil, err
	}
	resp, err := s.client.Call(ctx, omorpc.GetAvailableModels{SessionID: route})
	if err != nil {
		err = s.classifyRouteError(err)
		return nil, err
	}
	var wire struct {
		Models []struct {
			Provider string `json:"provider"`
			ModelID  string `json:"modelId"`
			ID       string `json:"id"`
			Name     string `json:"name"`
		} `json:"models"`
	}
	if err := json.Unmarshal(resp.Data, &wire); err != nil {
		return nil, err
	}
	out := make([]Model, len(wire.Models))
	for i, x := range wire.Models {
		if x.ModelID == "" {
			x.ModelID = x.ID
		}
		out[i] = Model{x.Provider, x.ModelID, x.Name}
	}
	return out, nil
}

func (s *Session) Commands(ctx context.Context) ([]CommandInfo, error) {
	s.lifecycleMu.Lock()
	route, err := s.routeLocked()
	s.lifecycleMu.Unlock()
	if err != nil {
		return nil, err
	}
	resp, err := s.client.Call(ctx, omorpc.GetCommands{SessionID: route})
	if err != nil {
		err = s.classifyRouteError(err)
		return nil, err
	}
	return decodeCommands(resp.Data)
}

func decodeCommands(data []byte) ([]CommandInfo, error) {
	var wire struct {
		Commands []struct {
			Name        string             `json:"name"`
			Description string             `json:"description"`
			Source      string             `json:"source"`
			Syntax      string             `json:"syntax"`
			SourceInfo  *CommandSourceInfo `json:"sourceInfo"`
		} `json:"commands"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return nil, err
	}
	out := make([]CommandInfo, len(wire.Commands))
	for i, x := range wire.Commands {
		out[i] = CommandInfo{x.Name, x.Description, x.Source, x.Syntax, x.SourceInfo}
	}
	return out, nil
}

func (s *Session) Stats(ctx context.Context) (*Stats, error) {
	s.lifecycleMu.Lock()
	route, err := s.routeLocked()
	s.lifecycleMu.Unlock()
	if err != nil {
		return nil, err
	}
	resp, err := s.client.Call(ctx, omorpc.GetSessionStats{SessionID: route})
	if err != nil {
		err = s.classifyRouteError(err)
		return nil, err
	}
	var out Stats
	if len(resp.Data) != 0 {
		if err := json.Unmarshal(resp.Data, &out); err != nil {
			return nil, err
		}
	}
	return &out, nil
}

func (s *Session) SetSessionName(ctx context.Context, name string) error {
	if err := s.prepareWrite(ctx); err != nil {
		return err
	}
	s.nameMu.Lock()
	defer s.nameMu.Unlock()

	s.lifecycleMu.Lock()
	route, err := s.routeLocked()
	s.lifecycleMu.Unlock()
	if err != nil {
		return err
	}
	if err := s.persistName(ctx, name, NameSourceUser); err != nil {
		return err
	}
	s.lifecycleMu.Lock()
	if _, err = s.routeLocked(); err == nil {
		s.adoptTitleLocked(name, NameSourceUser)
		s.publishLocked(Frame{Kind: FrameName, SessionID: s.durableID, Data: map[string]any{"name": name, "origin": NameSourceUser}})
		s.manager.notifySessionOverviewLocked(s)
	}
	s.lifecycleMu.Unlock()
	if err != nil {
		return err
	}
	_, err = s.client.Call(ctx, omorpc.SetSessionName{SessionID: route, Name: name})
	s.noteTransportError(err)
	return err
}

func (s *Session) applyAutoTitle(ctx context.Context, prompt string) {
	name := DeriveSessionTitle(prompt)
	if name == "" {
		return
	}
	if err := s.prepareWrite(ctx); err != nil {
		return
	}
	s.nameMu.Lock()
	defer s.nameMu.Unlock()

	cur, err := s.currentCursor(ctx)
	if err != nil {
		return
	}
	s.lifecycleMu.Lock()
	// Only a creation placeholder may be replaced by the derived title: a
	// stored user name, and any non-placeholder stored name written by the rpc
	// side, are established and block the derived title, mirroring the open
	// path's rule (manager.go openSession).
	if cur.NameSource == NameSourceUser || (cur.Name != "" && !cur.TitleIsPlaceholder) {
		s.adoptTitleLocked(cur.Name, cur.NameSource)
	}
	if s.closed || s.closing || s.resumable || s.quarantineErr != nil || s.title != "" || s.nameSource == NameSourceUser {
		s.lifecycleMu.Unlock()
		return
	}
	s.lifecycleMu.Unlock()

	if err := s.manager.cfg.Store.UpdateName(ctx, s.chatID, name, NameSourceAuto); err != nil {
		return
	}
	if err := s.prepareWrite(ctx); err != nil {
		return
	}
	s.lifecycleMu.Lock()
	route, err := s.routeLocked()
	committed := err == nil && s.title == "" && s.nameSource != NameSourceUser
	if committed {
		s.adoptTitleLocked(name, NameSourceAuto)
		s.publishLocked(Frame{Kind: FrameName, SessionID: s.durableID, Data: map[string]any{"name": name, "origin": NameSourceAuto}})
	}
	s.lifecycleMu.Unlock()
	if committed {
		_, _ = s.client.Call(ctx, omorpc.SetSessionName{SessionID: route, Name: name})
	}
}

func (s *Session) applyProviderName(name string, observedAt time.Time) {
	name = strings.TrimSpace(name)
	if name == "" {
		return
	}
	s.nameMu.Lock()
	defer s.nameMu.Unlock()

	ctx := context.Background()
	cur, err := s.currentCursor(ctx)
	if err != nil {
		return
	}
	s.lifecycleMu.Lock()
	// The D1 cursor sync runs first so a webchat user's name is restored from
	// the cursor even when the snapshot that carried this name is stale; the
	// observation check below only decides whether the older name may apply.
	if cur.NameSource == NameSourceUser {
		s.adoptTitleLocked(cur.Name, NameSourceUser)
	}
	if !s.titleObservationCurrentLocked(observedAt) {
		// The snapshot was read before the title last changed: a newer rpc or
		// webchat name already won, and applying this one would revert it.
		s.lifecycleMu.Unlock()
		return
	}
	if s.closed || s.closing || s.resumable || s.quarantineErr != nil || s.title == name || !s.providerNameReplaceableLocked() {
		s.lifecycleMu.Unlock()
		return
	}
	s.lifecycleMu.Unlock()

	if err := s.manager.cfg.Store.UpdateName(ctx, s.chatID, name, NameSourceAuto); err != nil {
		return
	}
	s.lifecycleMu.Lock()
	// Rechecked at the commit point: a title that changed while this name was
	// being persisted still wins over the older observation.
	if !s.closed && !s.closing && !s.resumable && s.quarantineErr == nil && s.title != name && s.providerNameReplaceableLocked() && s.titleObservationCurrentLocked(observedAt) {
		s.adoptTitleLocked(name, NameSourceAuto)
		s.publishLocked(Frame{Kind: FrameName, SessionID: s.durableID, Data: map[string]any{"name": name, "origin": "provider"}})
		s.manager.notifySessionOverviewLocked(s)
	}
	s.lifecycleMu.Unlock()
}

// adoptTitleLocked records a title assignment and the instant it happened. It
// is a no-op when the value is unchanged, so a redundant sync from the cursor
// cannot make a genuinely newer daemon observation look stale. Callers hold
// lifecycleMu.
func (s *Session) adoptTitleLocked(name, source string) {
	if s.title == name && s.nameSource == source {
		return
	}
	s.title, s.nameSource = name, source
	s.titleChangedAt = time.Now()
}

// titleObservationCurrentLocked reports whether a title observed at observedAt
// may still replace the current one. A zero instant means the caller observed
// the name live (the provider event path), which is always current; otherwise
// the observation must be strictly later than the last title change. Callers
// hold lifecycleMu.
func (s *Session) titleObservationCurrentLocked(observedAt time.Time) bool {
	return observedAt.IsZero() || observedAt.After(s.titleChangedAt)
}

// providerNameReplaceableLocked applies the name-precedence decision: a
// webchat user's name (and a legacy title whose source is unknown) is never
// replaced by a daemon-side name, while an empty title or an automatic name is
// replaced by the latest one. omo emits automatic names on the same event, so
// the source - not the event - decides.
func (s *Session) providerNameReplaceableLocked() bool {
	if s.nameSource == NameSourceUser {
		return false
	}
	if s.title == "" {
		return true
	}
	return s.nameSource == NameSourceAuto
}

func (s *Session) currentCursor(ctx context.Context) (Cursor, error) {
	if s.manager.cfg.Store == nil {
		return Cursor{}, errors.New("session: nil cursor store")
	}
	return s.manager.cfg.Store.CursorFor(ctx, s.chatID)
}

func (s *Session) persistName(ctx context.Context, name, source string) error {
	if s.manager.cfg.Store == nil {
		return errors.New("session: nil cursor store")
	}
	return s.manager.cfg.Store.UpdateName(ctx, s.chatID, name, source)
}

// RespondApproval publishes the correlated ack after writing to the provider,
// preserving ordering with any stream resumed by that response.
func (s *Session) RespondApproval(id string, value json.RawMessage, confirmed *bool, cancelled bool) error {
	return s.respondApproval(id, id, value, confirmed, cancelled)
}

// RespondApprovalRequest preserves the provider-native approval id while
// correlating the acknowledgement with the browser's request id. Value is
// encoded as a JSON string; it is never reinterpreted as client-supplied JSON.
func (s *Session) RespondApprovalRequest(ctx context.Context, id, requestID, value string, confirmed *bool, cancelled bool) error {
	encoded, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return s.respondApprovalContext(ctx, id, requestID, encoded, confirmed, cancelled)
}

func (s *Session) respondApproval(id, requestID string, value json.RawMessage, confirmed *bool, cancelled bool) error {
	return s.respondApprovalContext(context.Background(), id, requestID, value, confirmed, cancelled)
}

func (s *Session) respondApprovalContext(ctx context.Context, id, requestID string, value json.RawMessage, confirmed *bool, cancelled bool) error {
	return s.respondExtensionUI(ctx, requestID, omorpc.ExtensionUIResponse{ID: id, Value: value, Confirmed: confirmed, Cancelled: cancelled})
}

func (s *Session) Attach(sub Subscriber) func() {
	detach, _ := s.attachChecked(sub)
	if detach == nil {
		return func() {}
	}
	return detach
}

// ActivitySnapshot returns a stable copy of the latest bounded activity
// projections in replay order.
func (s *Session) ActivitySnapshot() []Frame {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	out := make([]Frame, 0, len(activitySnapshotOrder))
	for _, name := range activitySnapshotOrder {
		if data := s.activitySnapshots[name]; len(data) > 0 {
			out = append(out, s.replayActivityFrameLocked(name, data))
		}
	}
	return out
}

func (s *Session) attachChecked(sub Subscriber) (func(), error) {
	detach, _, err := s.attachCheckedTarget(sub)
	return detach, err
}

func (s *Session) attachCheckedTarget(sub Subscriber) (func(), *subscription, error) {
	return s.attachCheckedTargetWithReplay(sub, false, nil)
}

// attachCheckedReplayTarget publishes the subscription, queues any explicit
// initial frames, and arms replay while lifecycleMu excludes live publication.
func (s *Session) attachCheckedReplayTarget(sub Subscriber, initial ...Frame) (func(), *subscription, error) {
	return s.attachCheckedTargetWithReplay(sub, true, initial)
}

func (s *Session) attachCheckedTargetWithReplay(sub Subscriber, replay bool, replayInitial []Frame) (func(), *subscription, error) {
	owner := s.operationOwner()
	owner.mu.Lock()
	defer owner.mu.Unlock()
	s.lifecycleMu.Lock()
	if s.closed || s.closing {
		s.lifecycleMu.Unlock()
		return nil, nil, ErrSessionClosed
	}
	if s.quarantineErr != nil {
		err := s.quarantineErr
		s.lifecycleMu.Unlock()
		return nil, nil, err
	}
	if s.resumable {
		s.lifecycleMu.Unlock()
		return nil, nil, ErrSessionResumable
	}
	s.cancelIdleLocked()
	initial := make([]Frame, 0, 3+len(owner.fifo))
	if s.readyPublished {
		initial = append(initial, Frame{Kind: FrameReady, SessionID: s.durableID, BindingID: s.bindingID, Resumed: s.resumed})
	}
	for _, name := range activitySnapshotOrder {
		if data := s.activitySnapshots[name]; len(data) > 0 {
			initial = append(initial, s.replayActivityFrameLocked(name, data))
		}
	}
	for _, requestID := range owner.fifo {
		if outcome := owner.operations[requestID].outcome; outcome.Kind != "" {
			initial = append(initial, outcome)
		}
	}
	// An unpublished session must deliver ready before its questions. Once
	// ready, each later attach receives the full ordered question snapshot.
	if s.readyPublished {
		initial = append(initial, s.questionReplayLocked()...)
	}
	// Journaled durable notices replay after retained send outcomes. The
	// journal fence spans snapshot and subscriber registration, placing each
	// notice on exactly one side of the replay/live delivery boundary.
	var id uint64
	var target *subscription
	var rawDetach func()
	var attachErr error
	attach := func(notices []Frame) {
		initial = append(initial, notices...)
		queueSize := s.queueSize
		// Ready and the question snapshot are control frames. Reserve one
		// data slot so an immediate live event cannot overflow a subscriber
		// before its pump drains the attach replay.
		minQueue := len(initial) + 1
		if !s.readyPublished {
			minQueue += 1 + len(s.questionReplayLocked())
		}
		if queueSize < minQueue {
			queueSize = minQueue
		}
		id, target, rawDetach, attachErr = s.broadcast.attachWithError(sub, queueSize, initial)
	}
	if s.manager != nil {
		s.manager.withNoticeReplay(s.chatID, s, attach)
	} else {
		attach(nil)
	}
	for _, frame := range replayInitial {
		s.publishLocked(frame)
	}
	if replay && target != nil && attachErr == nil {
		// Installed before ANY gate opens: a FrameMessage retained between
		// this attach gate and the hydration gate must carry its occurrence
		// sequence, or the drain's append watermark cannot attribute identical
		// payloads and the round-1 loss counter-case reopens.
		target.setReplayDedup(s.recentMessageEntryIDs)
		target.setMessageSeqSource(s.messageSeq.Load)
		target.beginReplay()
	}
	s.lifecycleMu.Unlock()
	var once sync.Once
	detach := func() {
		once.Do(func() {
			rawDetach()
			if id != 0 {
				s.lifecycleMu.Lock()
				if s.manager != nil && s.broadcast.count() == 0 {
					s.manager.unregisterNoticeSession(s.chatID, s)
				}
				s.scheduleIdleLocked()
				s.lifecycleMu.Unlock()
			}
		})
	}
	if attachErr != nil {
		detach()
		return nil, target, attachErr
	}
	return detach, target, nil
}

func (s *Session) Close() error { return s.closeContext(context.Background()) }
func (s *Session) closeContext(ctx context.Context) error {
	s.lifecycleMu.Lock()
	if s.closed {
		s.lifecycleMu.Unlock()
		return nil
	}
	txn := s.closeTxn
	owner := txn == nil
	if owner {
		txn = s.beginCloseLocked(false)
	}
	s.lifecycleMu.Unlock()

	if !owner {
		return waitCloseTransaction(ctx, txn)
	}
	return s.executeClose(ctx, txn)
}

func (s *Session) beginCloseLocked(idle bool) *closeTransaction {
	txn := &closeTransaction{done: make(chan struct{}), idle: idle}
	s.closeTxn = txn
	s.closing = true
	s.cancelIdleLocked()
	return txn
}

// executeClose binds a close to its opening epoch whenever possible. For a
// dead epoch, a manager fence makes ownership inspection, fallback cleanup,
// and colliding route publication mutually exclusive without holding a lock
// across the RPC.
func (s *Session) executeClose(ctx context.Context, txn *closeTransaction) error {
	route := s.routingID
	// close_session is an explicit end, even for retained external sessions.
	// A main-connection residual cannot detach individually; leave it for
	// that connection's disconnect rather than end another client's session.
	if s.enrolledAttached && (s.client != s.engine || s.mainAttached) {
		s.releaseAttach()
		s.completeClose(txn, route, nil)
		return nil
	}
	cmd := omorpc.CloseSession{SessionID: route}
	complete := func(_ *omorpc.Response, _ omorpc.EpochToken, callErr error) {
		s.completeClose(txn, route, callErr)
	}
	// Close bound to the session's epoch whenever that epoch is still live.
	// When it is dead, the daemon-side route may outlive the connection, but
	// route ids can also repeat across epochs. The fallback fence refuses an
	// existing owner and prevents an in-flight colliding open from publishing.
	if s.client.EpochCurrent(s.epoch) {
		_, err := s.client.CallRetainedInEpoch(ctx, s.epoch, cmd, complete)
		return closeResult(err)
	}
	cleanupDone, ok := s.manager.beginFallbackCleanup(s)
	if !ok {
		err := omorpc.ErrEpochMismatch
		complete(nil, omorpc.EpochToken{}, err)
		return err
	}
	var releaseCleanup sync.Once
	fallbackComplete := func(resp *omorpc.Response, epoch omorpc.EpochToken, callErr error) {
		defer releaseCleanup.Do(func() { s.manager.endRouteCleanup(s.routeKey(), cleanupDone) })
		complete(resp, epoch, callErr)
	}
	s.lifecycleMu.Lock()
	resumable := s.resumable
	s.lifecycleMu.Unlock()
	if resumable {
		fallbackCtx, cancel := context.WithTimeout(ctx, s.manager.cfg.CloseTimeout)
		defer cancel()
		_, err := s.client.CallRetained(fallbackCtx, cmd, fallbackComplete)
		return closeResult(err)
	}
	err := omorpc.ErrEpochMismatch
	fallbackComplete(nil, omorpc.EpochToken{}, err)
	return err
}

func waitCloseTransaction(ctx context.Context, txn *closeTransaction) error {
	select {
	case <-txn.done:
		return closeResult(txn.err)
	default:
	}
	select {
	case <-txn.done:
		return closeResult(txn.err)
	case <-ctx.Done():
		select {
		case <-txn.done:
			return closeResult(txn.err)
		default:
			return ctx.Err()
		}
	}
}

func closeResult(err error) error {
	if definitiveCloseFailure(err) {
		return nil
	}
	return err
}

func (s *Session) completeClose(txn *closeTransaction, route string, callErr error) {
	s.noteTransportError(callErr)
	s.manager.mu.Lock()
	managerClosed := s.manager.closed
	s.manager.mu.Unlock()
	accepted := definitiveCloseFailure(callErr)
	epochDead := errors.Is(callErr, omorpc.ErrDisconnected)

	s.lifecycleMu.Lock()
	if !accepted && !managerClosed {
		if !s.closed {
			s.closing = false
			s.closeTxn = nil
			if !epochDead {
				// Provider events are otherwise suppressed while close_session owns the
				// route. Replay a buffered run terminal before reviving the session so a
				// failed close cannot leave stale in-flight latches or suppress eviction.
				s.reconcileFailedCloseLocked()
				s.scheduleIdleLocked()
			}
		}
		txn.err = callErr
		close(txn.done)
		s.lifecycleMu.Unlock()
		return
	}

	newlyClosed := !s.closed
	if newlyClosed {
		s.closed = true
		s.stopQuestionTimersLocked()
		s.closing = false
		s.closeTxn = nil
		s.closeRunSettled = false
		s.closeRunReason = ""
		s.cancelIdleLocked()
		if txn.idle {
			s.publishLocked(Frame{Kind: FrameError, SessionID: s.durableID, Data: ErrorInfo{Code: "session_unloaded", Message: "session unloaded after idle timeout"}})
		}
		s.manager.mu.Lock()
		s.manager.retireSessionIdentityLocked(s, true)
		s.manager.mu.Unlock()
	}
	txn.err = callErr
	close(txn.done)
	s.lifecycleMu.Unlock()
	if newlyClosed {
		s.broadcast.close(ErrSubscriberSessionEnd)
		s.releaseSendOperations()
	}
}

func definitiveCloseFailure(err error) bool {
	if err == nil {
		return true
	}
	var stable *omorpc.StableError
	return errors.As(err, &stable) && (stable.Code == omorpc.ErrCodeUnknownSession || stable.Code == omorpc.ErrCodeSessionClosing)
}

func (s *Session) retireReplaced() {
	s.lifecycleMu.Lock()
	s.closed = true
	s.stopQuestionTimersLocked()
	s.cancelIdleLocked()
	s.lifecycleMu.Unlock()
	s.releaseAttach()
	s.broadcast.retireAll(ErrSubscriberSessionEnd)
	s.releaseSendOperations()
}

func (s *Session) publishError(info ErrorInfo) {
	s.lifecycleMu.Lock()
	if !s.closed {
		s.publishLocked(Frame{Kind: FrameError, SessionID: s.durableID, Data: info})
	}
	s.lifecycleMu.Unlock()
}

func (s *Session) noteTransportError(err error) {
	if errors.Is(err, omorpc.ErrDisconnected) {
		s.manager.invalidateEpoch(s.epoch)
	}
}

// classifySendError turns a definitive provider-side route loss into the
// lifecycle signal consumed by transparent send recovery. The transition is
// silent: the replacement send owns the eventual user-visible outcome.
// This assumes unknown_session and session_closing are pre-mutation negative
// acknowledgements: the rejected send did not reach the model, so replay plus
// the local operation ledger is exactly-once from the user's perspective.
func (s *Session) classifySendError(err error) error {
	return s.classifyRouteError(err)
}

// classifyRouteError turns a definitive negative acknowledgement for an
// epoch-local route into shared resumable lifecycle state. Callers decide
// whether their operation is safe to retry; classification stays silent.
func (s *Session) classifyRouteError(err error) error {
	var stable *omorpc.StableError
	if !errors.As(err, &stable) || (stable.Code != omorpc.ErrCodeUnknownSession && stable.Code != omorpc.ErrCodeSessionClosing) {
		return err
	}
	s.lifecycleMu.Lock()
	if !s.closed && !s.invalidated {
		s.markProviderUnloadedLocked()
	}
	s.lifecycleMu.Unlock()
	s.releaseAttach()
	if errors.Is(err, ErrSessionResumable) {
		return err
	}
	return fmt.Errorf("%w: %w", ErrSessionResumable, err)
}

func (s *Session) markProviderUnloadedLocked() {
	s.invalidated = true
	s.resumable = true
	s.promptInFlight = false
	s.providerRunActive = false
	s.compactionActive = false
	s.localCommandActive = false
	s.failQuestionsOnLossLocked()
	s.cancelIdleLocked()
	s.notifyActivityLocked()
}

func (s *Session) notifyActivityLocked() {
	if s.manager != nil {
		s.manager.notifySessionActivityLocked(s)
	}
}

func (s *Session) activeLocked() bool {
	return s.promptInFlight || s.providerRunActive || s.compactionActive || s.localCommandActive
}

func (s *Session) summary() (Summary, bool) {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	if s.closed || s.closing || s.resumable {
		return Summary{}, false
	}
	return s.summaryLocked(), true
}

func (s *Session) publishLocked(f Frame) {
	// Freeze provenance before broadcaster, replay, or transport buffering.
	if f.Kind == FrameReady || f.Kind == FrameExtensionEvent {
		f.BindingID = s.bindingID
	}
	switch f.Kind {
	case FrameRunStarted, FrameRunDone, FrameCompactionStart, FrameCompactionDone:
		s.notifyActivityLocked()
	}
	if f.Kind == FrameNotice && s.manager != nil {
		// The journal fence covers both admission and broadcaster fanout so an
		// attaching subscriber receives this frame through replay or live delivery.
		s.manager.publishNotice(s.chatID, f, s.broadcast.publish)
		return
	}
	if f.Kind == FrameReady {
		s.readyPublished = true
		s.broadcast.publish(f)
		for _, question := range s.questionReplayLocked() {
			s.broadcast.publish(question)
		}
		return
	}
	if f.Kind == FrameMessage {
		// Message-occurrence sequence for replay dedup, assigned before
		// fanout so a frame retained in pendingLive always reads its own
		// sequence at enqueue time.
		s.messageSeq.Add(1)
	}
	s.broadcast.publish(f)
}

func (s *Session) invalidate(code, message string) {
	s.lifecycleMu.Lock()
	if s.closed || s.invalidated {
		s.lifecycleMu.Unlock()
		s.releaseAttach()
		return
	}
	s.workAtLoss = s.workAtLoss || s.activeLocked()
	s.runAtLoss = s.runAtLoss || s.promptInFlight || s.providerRunActive || s.localCommandActive
	s.compactionAtLoss = s.compactionAtLoss || s.compactionActive
	s.invalidated = true
	s.resumable = true
	s.promptInFlight = false
	s.providerRunActive = false
	s.compactionActive = false
	s.localCommandActive = false
	s.failQuestionsOnLossLocked()
	s.cancelIdleLocked()
	s.publishLocked(Frame{Kind: FrameError, SessionID: s.durableID, Data: ErrorInfo{Code: code, Message: message}})
	s.lifecycleMu.Unlock()
	s.releaseAttach()
}

func (s *Session) cancelIdleLocked() {
	if s.idleTimer != nil {
		s.idleTimer.Stop()
		s.idleTimer = nil
	}
}

func (s *Session) scheduleIdleLocked() {
	if s.closed || s.closing || s.resumable || s.quarantineErr != nil || s.activeLocked() || s.recoveryWorkLocked() || s.broadcast.count() != 0 ||
		(s.sendOwner != nil && s.sendOwner.activeDetached.Load() != 0) {
		return
	}
	s.cancelIdleLocked()
	s.idleTimer = time.AfterFunc(s.idleAfter, func() { s.manager.evict(s) })
}

func chunkEntries(arr []json.RawMessage) [][]json.RawMessage {
	if len(arr) == 0 {
		return nil
	}
	pages := make([][]json.RawMessage, 0, len(arr)/entriesPageMaxCount+1)
	var current []json.RawMessage
	size := 0
	flush := func() {
		if len(current) > 0 {
			pages = append(pages, current)
			current = nil
			size = 0
		}
	}
	for _, entry := range arr {
		if len(current) >= entriesPageMaxCount || (len(current) > 0 && size+len(entry) > entriesPageMaxBytes) {
			flush()
		}
		current = append(current, entry)
		size += len(entry)
	}
	flush()
	return pages
}

func (s *Session) publishEntriesPageLocked(entries []json.RawMessage, leaf string, final bool) {
	pages := chunkEntries(entries)
	if len(pages) == 0 {
		pages = [][]json.RawMessage{{}}
	}
	for i, page := range pages {
		pageFinal := final && i == len(pages)-1
		pageLeaf := ""
		if pageFinal {
			pageLeaf = leaf
		}
		s.publishLocked(Frame{Kind: FrameEntries, SessionID: s.durableID, Data: EntriesFrame{Entries: page, LeafID: pageLeaf, Final: pageFinal}})
	}
}

// LoadEntries performs a bounded incremental refresh. An empty cursor is
// deliberately ignored: chat acquisition must never request a full transcript.
func (s *Session) LoadEntries(ctx context.Context, since string) {
	if since != "" {
		s.loadEntries(ctx, since)
	}
}

var errIncompleteHistory = errors.New("incomplete history")

// errProgressiveTerminalSettled stops the warm stream after the progressive
// terminal page was already handled through the shared publishErr paths.
var errProgressiveTerminalSettled = errors.New("progressive history terminal settled")

// ExternalWriteError is the typed route state applied when an in-place file
// diverges from the provider route that opened it. While present, every
// provider mutation is rejected until recovery closes the stale route.
type ExternalWriteError struct {
	KnownLeaf    string
	ObservedLeaf string
	Reason       string
	cause        error
}

func (e *ExternalWriteError) Error() string {
	return fmt.Sprintf("external write detected: %s (daemon leaf %q, disk leaf %q)", e.Reason, e.KnownLeaf, e.ObservedLeaf)
}

func (e *ExternalWriteError) Unwrap() error { return e.cause }

func externalIdentityReadError(err error) *ExternalWriteError {
	reason := "session file identity unavailable"
	if errors.Is(err, os.ErrNotExist) {
		reason = "session file disappeared"
	}
	return &ExternalWriteError{Reason: reason, cause: err}
}

func (s *Session) verifySessionFileIdentity(sessionPath, observedLeaf string) error {
	if !s.inPlace || s.sessionFileIdentity == nil {
		return nil
	}
	current, err := fileid.Lstat(sessionPath)
	if err != nil {
		drift := externalIdentityReadError(err)
		drift.ObservedLeaf = observedLeaf
		return drift
	}
	if !os.SameFile(s.sessionFileIdentity, current) {
		return &ExternalWriteError{ObservedLeaf: observedLeaf, Reason: "session file identity changed"}
	}
	if current.Mode().Perm()&0o444 == 0 {
		return &ExternalWriteError{ObservedLeaf: observedLeaf, Reason: "session file is not readable", cause: os.ErrPermission}
	}
	// Windows mode bits do not express ACL read permissions. Opening also
	// verifies that the readable object still matches the captured identity.
	f, err := os.Open(sessionPath)
	if err != nil {
		return &ExternalWriteError{ObservedLeaf: observedLeaf, Reason: "session file is not readable", cause: err}
	}
	opened, statErr := f.Stat()
	closeErr := f.Close()
	if statErr != nil {
		return externalIdentityReadError(statErr)
	}
	if closeErr != nil {
		return externalIdentityReadError(closeErr)
	}
	if !os.SameFile(current, opened) {
		return &ExternalWriteError{ObservedLeaf: observedLeaf, Reason: "session file identity changed"}
	}
	return nil
}

// quarantineExternalWrite latches and publishes the route transition once.
// A replay target is excluded from the broadcast because hydrateEntries emits
// the same transition as its terminal frame after all preceding disk pages.
func (s *Session) quarantineExternalWrite(err *ExternalWriteError, replayTarget *subscription) bool {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	if s.closed || s.quarantineErr != nil {
		return false
	}
	s.quarantineErr = err
	s.cancelIdleLocked()
	frame := Frame{Kind: FrameError, SessionID: s.durableID, Data: historyErrorInfo(err)}
	s.broadcast.publishExcept(frame, replayTarget)
	return true
}

// hydrateEntriesValidated validates the live tail before publishing any disk
// page. onValidated binds a transport after the terminal query is known-good
// and before streaming starts, so a failed generation cannot leak partial
// history while successful long transcripts remain page-bounded.
//
// A progressive-capable target (ProgressiveHistory) receives the bounded
// branch tail first, the live engine tail as the terminal page exactly as
// today, then the earlier branch warmed newest-first in head pages with
// historyComplete on the final one. Notice and compaction derivation still
// fold the complete branch root-to-leaf before the terminal commit, so the
// compaction count a client sees is unchanged.
func (s *Session) hydrateEntriesValidated(ctx context.Context, sessionPath string, target *subscription, onValidated func() error) error {
	compactionCount := 0
	var noticeCandidate transcriptNoticeReplay
	progressive := false
	onDemand := false
	if target != nil {
		if capable, ok := target.sub.(ProgressiveHistorySubscriber); ok {
			progressive = capable.ProgressiveHistory()
		}
		if capable, ok := target.sub.(OnDemandHistorySubscriber); ok {
			onDemand = capable.OnDemandHistory()
			progressive = progressive || onDemand
		}
	}
	var resume, acceptedResume *coldhistory.ResumeCursor
	coveredTail := map[string]bool{}
	if progressive && target != nil {
		if capable, ok := target.sub.(HistoryResumeSubscriber); ok {
			resume = capable.HistoryResume()
		}
	}
	// Tail-first delivery emits pages out of branch order, so page derivation
	// is suspended until the complete branch has been folded root-to-leaf.
	deriveSuspended := false
	emit := func(frame Frame, terminal bool) error {
		if routeErr := s.acquisitionError(); errors.Is(routeErr, ErrSessionResumable) || errors.Is(routeErr, ErrSessionClosed) {
			return routeErr
		}
		if page, ok := frame.Data.(EntriesFrame); ok && !deriveSuspended {
			s.lifecycleMu.Lock()
			if !s.closed && !s.resumable {
				pageCount := s.deriveReplayPageLocked(page.Entries, &noticeCandidate)
				if page.Final {
					if !s.transcriptNotices.initialized || (s.transcriptNotices.restored && noticeCandidate.checkpointSeen) {
						s.transcriptNotices = noticeCandidate.transcriptNoticeState
					}
					for _, id := range noticeCandidate.boundaries {
						s.admitTranscriptIdentityLocked("boundary", id)
					}
					s.persistTranscriptNoticesLocked()
				}
				if compactionCount >= 0 {
					compactionCount += pageCount
					if page.Final {
						s.deriveCompactionHistoryLocked(compactionCount)
					}
				}
			}
			s.lifecycleMu.Unlock()
		}
		if page, ok := frame.Data.(EntriesFrame); ok && progressive {
			page.Resume = acceptedResume
			if acceptedResume != nil && len(coveredTail) > 0 {
				entries := make([]json.RawMessage, 0, len(page.Entries))
				for _, raw := range page.Entries {
					var entry struct {
						ID string `json:"id"`
					}
					if err := json.Unmarshal(raw, &entry); err != nil {
						return err
					}
					if !coveredTail[entry.ID] {
						entries = append(entries, raw)
					}
				}
				page.Entries = entries
			}
			if resume != nil {
				page.HistorySessionID = s.durableID
			}
			frame.Data = page
		}
		if target != nil {
			var replayedIDs []string
			if page, ok := frame.Data.(EntriesFrame); ok {
				// The drain-time dedup needs the ids this page actually delivers
				// (post coveredTail filter), never the ids it dropped. They ride
				// on the queued item: the pump records them in the delivery path
				// after the page was admitted and delivered, so a page the
				// history context rejected leaves no ids behind.
				replayedIDs = entryIDs(page.Entries)
			}
			return target.enqueueReplay(ctx, frame, terminal, replayedIDs)
		}
		s.lifecycleMu.Lock()
		defer s.lifecycleMu.Unlock()
		if s.closed || s.resumable {
			return ErrSessionResumable
		}
		s.publishLocked(frame)
		return nil
	}
	validatedDone := false
	var validated func() error
	publishErr := func(err error) error {
		if errors.Is(err, ErrSessionResumable) || errors.Is(err, ErrSessionClosed) {
			if onValidated == nil && target != nil {
				target.retire(err)
			}
			return err
		}
		if !validatedDone {
			if validateErr := validated(); validateErr != nil {
				return validateErr
			}
		}
		var drift *ExternalWriteError
		if errors.As(err, &drift) {
			if !s.quarantineExternalWrite(drift, target) {
				if target != nil {
					if barrierErr := target.enqueueReplayBarrier(ctx); barrierErr != nil {
						target.retire(barrierErr)
						return barrierErr
					}
				}
				return nil
			}
			if target == nil {
				return nil
			}
		}
		if target != nil {
			if errors.Is(ctx.Err(), context.Canceled) || errors.Is(err, ErrSessionClosed) || errors.Is(err, context.Canceled) {
				target.retire(err)
				return err
			}
		} else if errors.Is(err, ErrSessionClosed) || errors.Is(err, context.Canceled) {
			return err
		}
		frame := Frame{Kind: FrameError, SessionID: s.durableID, Data: historyErrorInfo(err)}
		if target != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
			if !target.enqueueReplayTerminalNow(frame) {
				target.retire(ErrSubscriberDetached)
				return ErrSubscriberDetached
			}
			return nil
		}
		if emitErr := emit(frame, true); emitErr != nil {
			if target != nil && (onValidated == nil || (!errors.Is(emitErr, ErrSessionResumable) && !errors.Is(emitErr, ErrSessionClosed))) {
				target.retire(emitErr)
			}
			return emitErr
		}
		return nil
	}
	validated = func() error {
		if validatedDone {
			return nil
		}
		if onValidated != nil {
			if err := onValidated(); err != nil {
				return err
			}
		}
		validatedDone = true
		return nil
	}

	if err := s.verifySessionFileIdentity(sessionPath, ""); err != nil {
		return publishErr(err)
	}

	var tail entriesTail
	tailFetched := false
	resolveResume := func(metadata coldhistory.Metadata) (*coldhistory.ResumeCursor, error) {
		if resume == nil || resume.SessionID != metadata.Header.ID || metadata.LeafID == "" {
			return resume, nil
		}
		if err := s.verifySessionFileIdentity(sessionPath, metadata.LeafID); err != nil {
			return nil, err
		}
		var err error
		tail, err = s.fetchEntriesAfter(ctx, metadata.LeafID)
		if err != nil {
			return nil, err
		}
		tailFetched = true
		for _, raw := range tail.Entries {
			var entry struct {
				ID string `json:"id"`
			}
			if err := json.Unmarshal(raw, &entry); err != nil {
				return nil, err
			}
			coveredTail[entry.ID] = true
			if entry.ID == resume.LastEntryID {
				diskCursor := *resume
				diskCursor.LastEntryID = metadata.LeafID
				return &diskCursor, nil
			}
		}
		clear(coveredTail)
		return resume, nil
	}
	persistedCompactions := 0
	var preparationErr error
	callbackFailed := false
	prepared := false
	terminalEmitted := false
	terminalFailure := error(nil)
	firstBranchIndex := -1
	rootEntryID := ""
	streamCallback := func(metadata coldhistory.Metadata, page coldhistory.Page) error {
		if metadata.Header.ID != s.durableID {
			return fmt.Errorf("%w: disk session id %q does not match durable session %q", errIncompleteHistory, metadata.Header.ID, s.durableID)
		}
		if !prepared {
			if identityErr := s.verifySessionFileIdentity(sessionPath, metadata.LeafID); identityErr != nil {
				preparationErr = identityErr
				return identityErr
			}
			// Complete the disk scan before the validated callback can admit
			// a send that unloads or mutates the provider route.
			s.lifecycleMu.Lock()
			if s.transcriptNotices.restored {
				noticeCandidate.checkpointSource = s.transcriptNotices.source
			}
			s.lifecycleMu.Unlock()
			persistedCompactions = s.countPersistedCompactions(ctx, sessionPath, metadata.LeafID, &noticeCandidate)
			cursor := metadata.LeafID
			if cursor == "" {
				cursor = metadata.Header.ID
				if _, probeErr := s.fetchEntriesAfter(ctx, cursor); probeErr != nil && !errors.Is(probeErr, errIncompleteHistory) {
					preparationErr = probeErr
					return probeErr
				}
				preparationErr = fmt.Errorf("%w: durable session has no entry cursor", errIncompleteHistory)
				return preparationErr
			}
			var tailErr error
			if !tailFetched {
				tail, tailErr = s.fetchEntriesAfter(ctx, cursor)
			}
			if tailErr != nil {
				preparationErr = tailErr
				return tailErr
			}
			if validateErr := validated(); validateErr != nil {
				preparationErr = validateErr
				callbackFailed = true
				return validateErr
			}
			if metadata.Resume != nil {
				acceptedResume = resume
			}
			if acceptedResume != nil {
				var deriveErr error
				rootEntryID, deriveErr = s.deriveCompleteHistoryBranch(ctx, sessionPath, &noticeCandidate)
				if deriveErr != nil {
					return deriveErr
				}
			}
			if onDemand || progressive && (metadata.Total > hydrationTailBudget || acceptedResume != nil) {
				// Pages arrive tail-first; derivation resumes only around the
				// complete-branch fold that precedes the terminal commit.
				deriveSuspended = true
			}
			prepared = true
		}
		if metadata.LeafID == "" {
			return nil
		}
		if onDemand && firstBranchIndex < 0 {
			firstBranchIndex = page.Start
		}
		if progressive && page.Head && !terminalEmitted {
			// The bounded branch tail is on the wire. Fold the complete branch
			// root-to-leaf so the terminal commit derives from the whole
			// transcript, then paint the live engine tail exactly as today.
			if acceptedResume == nil {
				if _, deriveErr := s.deriveCompleteHistoryBranch(ctx, sessionPath, &noticeCandidate); deriveErr != nil {
					return deriveErr
				}
			}
			compactionCount = persistedCompactions
			noticeCandidate.replayingTail = true
			deriveSuspended = false
			// Head chunks follow this terminal page: the explicit false tells
			// progressive clients to keep waiting for the root-anchored branch.
			incomplete := false
			if tailErr := s.emitTailEntries(tail, emit, &incomplete); tailErr != nil {
				terminalFailure = publishErr(tailErr)
				return errProgressiveTerminalSettled
			}
			terminalEmitted = true
			// Head pages were already folded by the complete-branch derivation.
			deriveSuspended = true
		}
		pages := chunkEntries(page.Entries)
		if progressive && page.Head {
			// One backward warm range can span several wire pages after the
			// byte/count bounds split it. Emit those pages newest-first too, so
			// every successive head page a prepend-style client receives is
			// strictly older than the one before it, and the page carrying the
			// branch root is the final one. chunkEntries packs ascending from the
			// range start, so pages[0] holds the oldest entries of the range and
			// is emitted last.
			for i := len(pages) - 1; i >= 0; i-- {
				frame := EntriesFrame{Entries: pages[i], Segment: "head"}
				if page.Final && i == 0 {
					complete := true
					frame.HistoryComplete = &complete
				}
				if emitErr := emit(Frame{Kind: FrameEntries, SessionID: s.durableID, Data: frame}, false); emitErr != nil {
					return emitErr
				}
			}
			return nil
		}
		for _, entries := range pages {
			if emitErr := emit(Frame{Kind: FrameEntries, SessionID: s.durableID, Data: EntriesFrame{Entries: entries}}, false); emitErr != nil {
				return emitErr
			}
		}
		return nil
	}
	var err error
	if progressive {
		options := coldhistory.Options{
			ResolveResume: resolveResume,
			Resume:        resume,
			PageEntries:   entriesPageMaxCount,
			SkipWarm:      onDemand,
		}
		if onDemand {
			options.TailBytes = hydrationTailBytes
		}
		_, err = streamTailFirstSessionHistory(ctx, sessionPath, options, hydrationTailBudget, hydrationWarmChunk, streamCallback)
	} else {
		_, err = streamSessionHistory(ctx, sessionPath, coldhistory.Options{
			PageEntries: entriesPageMaxCount,
		}, streamCallback)
	}
	if err == nil || !errors.Is(err, os.ErrNotExist) {
		s.lifecycleMu.Lock()
		s.sessionFileObserved = true
		s.lifecycleMu.Unlock()
	}
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		if errors.Is(err, errProgressiveTerminalSettled) {
			if terminalFailure != nil {
				return terminalFailure
			}
			return nil
		}
		if preparationErr != nil {
			if callbackFailed {
				return preparationErr
			}
			return publishErr(preparationErr)
		}
		if !errors.Is(err, os.ErrNotExist) {
			return publishErr(err)
		}
		if (s.inPlace && !s.enrolledAttached) || s.sessionFileIdentity != nil {
			return publishErr(externalIdentityReadError(err))
		}
		s.lifecycleMu.Lock()
		rootHydrationAllowed := (!s.resumed || s.enrolledAttached) && !s.sessionFileObserved
		s.lifecycleMu.Unlock()
		if !rootHydrationAllowed {
			return publishErr(err)
		}
		wire, rootErr := s.fetchEntriesAfter(ctx, "")
		if rootErr != nil {
			return publishErr(rootErr)
		}
		if validateErr := validated(); validateErr != nil {
			return validateErr
		}
		if err := s.emitTailEntries(wire, emit, terminalHistoryComplete(progressive)); err != nil {
			return publishErr(err)
		}
		return nil
	}
	if routeErr := s.acquisitionError(); routeErr != nil {
		return publishErr(routeErr)
	}
	if !terminalEmitted {
		if onDemand && acceptedResume == nil {
			if _, deriveErr := s.deriveCompleteHistoryBranch(ctx, sessionPath, &noticeCandidate); deriveErr != nil {
				return publishErr(deriveErr)
			}
		}
		deriveSuspended = false
		compactionCount = persistedCompactions
		noticeCandidate.replayingTail = true
		complete := terminalHistoryComplete(progressive)
		if onDemand {
			startsAtRoot := firstBranchIndex == 0
			if acceptedResume != nil {
				startsAtRoot = acceptedResume.FirstEntryID == rootEntryID
			}
			complete = &startsAtRoot
		}
		if err := s.emitTailEntries(tail, emit, complete); err != nil {
			return publishErr(err)
		}
	}
	return nil
}

// deriveCompleteHistoryBranch folds notice derivation over the complete
// branch root-to-leaf without emitting pages, so progressive delivery's
// terminal commit matches a whole-stream attach.
func (s *Session) deriveCompleteHistoryBranch(ctx context.Context, sessionPath string, candidate *transcriptNoticeReplay) (string, error) {
	rootEntryID := ""
	_, err := streamSessionHistory(ctx, sessionPath, coldhistory.Options{
		PageEntries: entriesPageMaxCount,
	}, func(metadata coldhistory.Metadata, page coldhistory.Page) error {
		if metadata.Header.ID != s.durableID {
			return fmt.Errorf("%w: disk session id %q does not match durable session %q", errIncompleteHistory, metadata.Header.ID, s.durableID)
		}
		if metadata.LeafID == "" {
			return nil
		}
		if page.Start == 0 && len(page.Entries) > 0 {
			var root struct {
				ID string `json:"id"`
			}
			if err := json.Unmarshal(page.Entries[0], &root); err != nil {
				return err
			}
			rootEntryID = root.ID
		}
		s.lifecycleMu.Lock()
		if !s.closed && !s.resumable {
			s.deriveReplayPageLocked(page.Entries, candidate)
		}
		s.lifecycleMu.Unlock()
		return nil
	})
	return rootEntryID, err
}

// terminalHistoryComplete is the terminal page's tri-state marker: a
// progressive client gets an explicit value (the tail it just received is
// the whole branch when no head chunk follows it); a legacy client gets the
// field omitted, preserving today's exact frame shape.
func terminalHistoryComplete(progressive bool) *bool {
	if !progressive {
		return nil
	}
	complete := true
	return &complete
}

// emitTailEntries emits bounded pages with exactly one final page, including
// an empty final page when no entries are returned. historyComplete is set
// only on that final page; nil omits the field.
func (s *Session) emitTailEntries(wire entriesTail, emit func(Frame, bool) error, historyComplete *bool) error {
	pages := chunkEntries(wire.Entries)
	if len(pages) == 0 {
		pages = [][]json.RawMessage{{}}
	}
	for i, entries := range pages {
		terminal := i == len(pages)-1
		leaf := ""
		var complete *bool
		if terminal {
			leaf = wire.LeafID
			complete = historyComplete
		}
		if err := emit(Frame{Kind: FrameEntries, SessionID: s.durableID, Data: EntriesFrame{Entries: entries, LeafID: leaf, Final: terminal, HistoryComplete: complete}}, terminal); err != nil {
			return err
		}
	}
	return nil
}

type entriesTail struct {
	Entries []json.RawMessage `json:"entries"`
	LeafID  string            `json:"leafId"`
}

// DurableHistoryLeaf returns the authoritative transcript boundary used to
// fence a queue delivery before its provider call begins.
func (s *Session) DurableHistoryLeaf(ctx context.Context) (string, error) {
	var checkpoint string
	err := s.inspectQueueHistory(ctx, nil, func(order *coldhistory.FileOrder, leaf string) error {
		var err error
		checkpoint, err = order.Checkpoint(leaf)
		return err
	})
	if err != nil {
		return "", err
	}
	return checkpoint, nil
}

// DurableUserMessageAfter reports whether the authoritative transcript after
// cursor contains the dispatched user message.
func (s *Session) DurableUserMessageAfter(ctx context.Context, cursor, text string) (bool, error) {
	match := func(raw json.RawMessage) bool { return durableUserTextMatches(raw, text) }
	var found bool
	err := s.inspectQueueHistory(ctx, match, func(order *coldhistory.FileOrder, leaf string) error {
		var err error
		found, err = order.MatchAfter(cursor, leaf)
		return err
	})
	if err != nil {
		return false, err
	}
	return found, nil
}

func durableUserTextMatches(raw json.RawMessage, text string) bool {
	var entry struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
		Message struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"message"`
	}
	if json.Unmarshal(raw, &entry) != nil {
		return false
	}
	role, content := entry.Role, entry.Content
	if entry.Message.Role != "" {
		role, content = entry.Message.Role, entry.Message.Content
	}
	if role == "user" && durableMessageText(content) == text {
		return true
	}
	return false
}

func durableMessageText(content json.RawMessage) string {
	var text string
	if json.Unmarshal(content, &text) == nil {
		return text
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(content, &parts) != nil {
		return ""
	}
	var out strings.Builder
	for _, part := range parts {
		if part.Type == "text" || part.Type == "" {
			out.WriteString(part.Text)
		}
	}
	return out.String()
}

func (s *Session) fetchEntriesAfter(ctx context.Context, since string) (entriesTail, error) {
	s.lifecycleMu.Lock()
	route, err := s.routeLocked()
	s.lifecycleMu.Unlock()
	if err != nil {
		return entriesTail{}, err
	}
	resp, err := s.client.Call(ctx, omorpc.GetEntries{SessionID: route, Since: since})
	if err != nil {
		s.noteTransportError(err)
		return entriesTail{}, s.classifyRouteError(err)
	}
	var wire entriesTail
	if !json.Valid(resp.Data) || json.Unmarshal(resp.Data, &wire) != nil {
		return entriesTail{}, errors.New("invalid get_entries response")
	}
	if len(wire.Entries) == 0 {
		if wire.LeafID != since {
			if s.inPlace {
				return entriesTail{}, &ExternalWriteError{KnownLeaf: wire.LeafID, ObservedLeaf: since, Reason: "disk leaf is not the daemon session leaf"}
			}
			return entriesTail{}, fmt.Errorf("%w: cursor %q was not retained (returned leaf %q)", errIncompleteHistory, since, wire.LeafID)
		}
		return wire, nil
	}
	parent := since
	for i, raw := range wire.Entries {
		var entry struct {
			ID       string          `json:"id"`
			ParentID json.RawMessage `json:"parentId"`
		}
		if json.Unmarshal(raw, &entry) != nil || entry.ID == "" || len(entry.ParentID) == 0 {
			return entriesTail{}, fmt.Errorf("%w: invalid tail entry %d", errIncompleteHistory, i)
		}
		var parentID string
		if json.Unmarshal(entry.ParentID, &parentID) != nil || parentID != parent {
			return entriesTail{}, fmt.Errorf("%w: tail entry %q does not chain from %q", errIncompleteHistory, entry.ID, parent)
		}
		parent = entry.ID
	}
	if wire.LeafID != parent {
		return entriesTail{}, fmt.Errorf("%w: declared leaf %q does not match tail leaf %q", errIncompleteHistory, wire.LeafID, parent)
	}
	return wire, nil
}

func (s *Session) loadEntries(ctx context.Context, since string) {
	if since == "" {
		return
	}
	wire, err := s.fetchEntriesAfter(ctx, since)
	if err != nil {
		var drift *ExternalWriteError
		if errors.As(err, &drift) {
			s.quarantineExternalWrite(drift, nil)
			return
		}
		s.publishHistoryError(err)
		return
	}
	s.lifecycleMu.Lock()
	if !s.closed && !s.resumable {
		s.publishEntriesPageLocked(wire.Entries, wire.LeafID, true)
	}
	s.lifecycleMu.Unlock()
}

func historyErrorInfo(err error) ErrorInfo {
	var drift *ExternalWriteError
	if errors.As(err, &drift) {
		return ErrorInfo{Code: "external-write-detected", Message: err.Error(), KnownLeaf: drift.KnownLeaf, ObservedLeaf: drift.ObservedLeaf}
	}
	code := "decode_failed"
	if errors.Is(err, errIncompleteHistory) {
		code = "incomplete_history"
	} else if errors.Is(err, context.DeadlineExceeded) {
		code = "provider_timeout"
	} else if errors.Is(err, omorpc.ErrDisconnected) {
		code = "provider_error"
	}
	return ErrorInfo{Code: code, Message: "history load failed: " + err.Error()}
}

func (s *Session) publishHistoryError(err error) {
	if errors.Is(err, ErrSessionClosed) || errors.Is(err, ErrSessionResumable) || errors.Is(err, context.Canceled) {
		return
	}
	s.publishError(historyErrorInfo(err))
}

func extensionFrameData(name string, data json.RawMessage, oversized bool) map[string]any {
	var decoded any
	if json.Unmarshal(data, &decoded) != nil {
		decoded = json.RawMessage(append([]byte(nil), data...))
	}
	out := map[string]any{"name": name, "data": decoded}
	if oversized {
		out["oversized"] = true
	}
	return out
}
