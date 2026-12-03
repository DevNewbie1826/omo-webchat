// Package session orchestrates durable chat sessions over one shared omorpc client.
package session

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/coldhistory"
	"github.com/DevNewbie1826/omo-webchat/internal/omorpc"
)

var (
	ErrNotImplemented     = errors.New("not implemented")
	ErrPromptInFlight     = errors.New("session: prompt in flight")
	ErrCompactionInFlight = errors.New("session: compaction in flight")
	ErrSessionClosed      = errors.New("session: closed")
	ErrSessionResumable   = errors.New("session: provider session is resumable")
	ErrNoDurableCursor    = errors.New("session: no durable cursor")
	ErrManagerClosed      = errors.New("session: manager closed")
	ErrOpenBusy           = errors.New("session: detached open limit reached")
	ErrSendBackpressure   = errors.New("session: detached mutation limit reached")
	// ErrSendOutcomeUnknown marks a detached mutation whose frame was written
	// to the transport but whose outcome was lost with the connection epoch:
	// the provider may still apply the original request, so the request-ID
	// ledger retains its identity and suppresses automatic resend.
	ErrSendOutcomeUnknown   = errors.New("session: send outcome unknown")
	ErrSubscriberOverflow   = errors.New("session: subscriber queue overflow")
	ErrSubscriberDetached   = errors.New("session: subscriber detached")
	ErrSubscriberDelivery   = errors.New("session: subscriber delivery failed")
	ErrSubscriberSessionEnd = errors.New("session: subscriber session ended")
)

const (
	DefaultQueueSize    = 64
	DefaultIdleAfter    = 30 * time.Minute
	DefaultRetryAttempt = 3
	DefaultRetryBackoff = 500 * time.Millisecond
	DefaultCloseTimeout = 5 * time.Second
	// DefaultConnectionWait bounds how long a caller waits for the shared
	// transport to come back while the engine process is being replaced. A
	// full replacement - terminate the process group, confirm it is gone,
	// spawn the successor, negotiate - was measured at roughly four seconds,
	// and the daemon readiness budget alone is ten, so this leaves headroom
	// for a cold start while staying bounded: a genuinely dead engine still
	// fails instead of wedging the connection.
	DefaultConnectionWait = 20 * time.Second
	// DefaultOpenRecoveryAfter bounds how long a cancelled-but-unanswered
	// open_session keeps its per-chat fence after the cleanup timeout
	// (CloseTimeout) already expired. Tens of seconds: far beyond any
	// legitimate slow open, short enough that one chat cannot stay wedged
	// for the lifetime of the connection. It always exceeds CloseTimeout;
	// NewManager enforces that for configured values too.
	DefaultOpenRecoveryAfter = 30 * time.Second
	DefaultHistoryTimeout    = 2 * time.Minute
	// DefaultDetachedOpenLimit bounds RPC correlations and cleanup goroutines
	// retained by cancelled open_session calls across all chat IDs.
	DefaultDetachedOpenLimit = 32
	// DefaultRetiredRouteLimit bounds route handles retained by open recovery
	// to refuse publication of routes it retired. Dead-epoch entries are
	// dropped on epoch invalidation, so the bound only ever spans one live
	// connection epoch.
	DefaultRetiredRouteLimit = 1024
	// DetachedMutationLimit bounds response correlations retained by one session.
	DetachedMutationLimit = 16
)

const (
	NameSourceAuto = "auto"
	NameSourceUser = "user"
)

type Cursor struct {
	SessionFile      string
	DurableSessionID string
	Name             string
	NameSource       string
	// TitleIsPlaceholder is true only for the pre-identity default name that
	// the first successful plain prompt may replace with a derived title.
	TitleIsPlaceholder bool
	InPlace            bool
	AutoEnrolled       bool
	// WritePrepared reports that CursorForOpen completed the one-time work
	// required before provider initialization can mutate this session.
	WritePrepared bool
}

// WritePreparer is an optional cursor-store capability used for durable work
// that must complete before the first provider-side mutation of a chat.
type WritePreparer interface {
	PrepareWrite(context.Context, string) error
}

type CursorStore interface {
	// CursorForOpen may prepare persisted identity for a provider open. Manager
	// calls it only inside the per-chat flight, after attempting to attach an
	// existing live session.
	CursorForOpen(context.Context, string) (Cursor, error)
	// CursorFor is a read-only lookup used after a route has been established.
	CursorFor(context.Context, string) (Cursor, error)
	SaveCursor(context.Context, string, Cursor) error
	UpdateIdentity(ctx context.Context, chatID, sessionFile, durableID string) error
	UpdateName(ctx context.Context, chatID, name, source string) error
}

// DurableChatResolver optionally resolves a stored chat without opening it.
// Manager calls it under Manager.mu; implementations may take store.mu but
// must not call back into Manager or acquire Manager.mu while holding store.mu.
type DurableChatResolver interface {
	ChatForDurable(durableID string) (chatID, name string, ok bool)
	ChatName(chatID string) (name string, ok bool)
}

type ChatRef interface {
	ChatID() string
	CWD() string
}

// Engine is one omo engine a chat runs on. Client is its long-lived
// connection, DialAttach opens a dedicated connection to the same engine,
// Done closes when the engine is retired, and Release (optional) ends the
// hold that keeps the engine from being stopped while a chat is acquired.
type Engine struct {
	Client     *omorpc.Client
	DialAttach func(context.Context) (*omorpc.Client, error)
	Done       <-chan struct{}
	Release    func()
}

type Config struct {
	Client *omorpc.Client
	// DialAttach opens a dedicated, non-reconnecting connection for an
	// enrolled route. Nil preserves handle-only discovery for legacy callers.
	DialAttach func(context.Context) (*omorpc.Client, error)
	// EngineFor resolves the engine that runs a chat (multi-user mode: the
	// chat owner's engine). Nil runs every chat on Client and DialAttach.
	EngineFor     func(ctx context.Context, chatID string) (Engine, error)
	Store         CursorStore
	IdleAfter     time.Duration
	QueueSize     int
	RetryAttempts int
	RetryBackoff  time.Duration
	CloseTimeout  time.Duration
	// ConnectionWait bounds WaitForConnection, the budget a caller spends
	// waiting out an engine replacement before giving up.
	ConnectionWait time.Duration
	// OpenRecoveryAfter bounds recovery of a detached open_session that
	// stayed unanswered past its cleanup timeout (CloseTimeout) while the
	// RPC connection kept living. After this budget the manager releases
	// the chat's pending-open fence - atomically, and never past CloseAll's
	// shutdown barrier - so the next acquire can issue its own open_session,
	// while the detached-open slot stays held until the correlation settles,
	// bounding retained RPC ownership to DetachedOpenLimit. When the
	// original native open targeted a stored session path, live unowned provider
	// routes on that path are first reconciled (list_sessions plus
	// epoch-bound close_session through the ordinary retiring machinery);
	// routes this manager currently owns and publishes are never closed.
	// Auto-enrolled opens skip this pre-response reconciliation because
	// the unanswered result may already have attached an external session.
	// The detached completion wait then gets one final OpenRecoveryAfter
	// grace, after which the manager stops waiting but a residual owner
	// keeps the epoch-bound cleanup until the response or connection-epoch
	// death settles it, per CallDetached's existing contract, so a late
	// success is never published: owned routes close, attached external
	// routes stay as main-connection residuals until disconnect. Zero selects
	// DefaultOpenRecoveryAfter; a negative value disables recovery entirely
	// (legacy unbounded detached wait). Configured values must exceed
	// CloseTimeout; NewManager raises smaller positive values to
	// CloseTimeout + 1s so recovery can never fire before the ordinary
	// cleanup path has settled.
	OpenRecoveryAfter time.Duration
	DetachedOpenLimit int
	// RetiredRouteLimit bounds how many provider route handles open recovery
	// may retain to refuse their later publication. Once the bound is
	// reached, recovery refuses to retire NEW routes (deferring their
	// cleanup) instead of evicting an existing retirement an outstanding
	// publisher may still need. Zero selects DefaultRetiredRouteLimit.
	RetiredRouteLimit int
	// OnDetach is called exactly once after a subscription pump exits.
	OnDetach func(Subscriber, error)
	// OnRunSettled is called after a run.done or an idle compaction completion.
	OnRunSettled func(string, *Session)
	// OnQueueUpdate is called when the engine publishes a queue snapshot.
	OnQueueUpdate func(string, *Session)
	// NoticeDir names the directory where each chat's notice journal
	// persists across restarts. Empty (the zero value) keeps the journal
	// memory-only.
	NoticeDir string
}

type FrameKind string

const (
	FrameReady             FrameKind = "ready"
	FrameRunStarted        FrameKind = "run.started"
	FrameRunDone           FrameKind = "run.done"
	FrameMessage           FrameKind = "message"
	FrameEntryAppended     FrameKind = "entry.appended"
	FrameMessageDelta      FrameKind = "message.delta"
	FrameTool              FrameKind = "tool"
	FrameState             FrameKind = "state"
	FrameName              FrameKind = "name"
	FrameStats             FrameKind = "stats"
	FrameModels            FrameKind = "models"
	FrameCommands          FrameKind = "commands"
	FrameEntries           FrameKind = "entries"
	FrameCompactionStart   FrameKind = "compaction.started"
	FrameCompactionDone    FrameKind = "compaction.done"
	FrameControlResult     FrameKind = "control.result"
	FrameAck               FrameKind = "ack"
	FrameApproval          FrameKind = "approval"
	FrameApprovalResolved  FrameKind = "approval.resolved"
	FrameQuestionsSnapshot FrameKind = "questions.snapshot"
	FrameNotice            FrameKind = "notice"
	FrameExtensionEvent    FrameKind = "extensionEvent"
	FrameError             FrameKind = "error"
)

type ErrorInfo struct {
	Code             string
	Message          string
	Dangling         bool
	StoredIdentity   Cursor
	BranchCandidates []string
	KnownLeaf        string
	ObservedLeaf     string
}

// ResumeError reports a failed resume-only acquisition without falling back
// to a fresh session.
type ResumeError struct {
	Info  ErrorInfo
	Cause error
}

func (e *ResumeError) Error() string { return e.Info.Message }
func (e *ResumeError) Unwrap() error { return e.Cause }

// EntriesFrame streams one bounded page of branch history. Segment marks a
// backward warm chunk of earlier branch history (the only value is "head"),
// emitted after the terminal page for progressive clients. HistoryComplete
// is tri-state on progressive attaches: the terminal page carries an explicit
// value - false while head chunks still follow, true when the emitted tail
// already begins at the branch root - and the final head page carries true;
// nil omits the field. Absent values keep the legacy whole-stream meaning.
type EntriesFrame struct {
	Resume           *coldhistory.ResumeCursor
	HistorySessionID string
	Entries          []json.RawMessage
	LeafID           string
	Final            bool
	Segment          string
	HistoryComplete  *bool
}

type RunInfo struct{ Reason string }
type CompactionInfo struct{ Phase, Error string }

type Frame struct {
	Kind       FrameKind
	SessionID  string
	BindingID  string
	Revision   int64
	Resumed    bool
	Command    string
	RequestID  string
	Phase      string
	ApprovalID string
	Data       any
}

// Subscriber receives frames serially. Cancel must release any blocked
// Deliver call; session shutdown waits for the delivery pump to exit.
type Subscriber interface {
	Deliver(Frame)
	Cancel() error
}

// SynchronousAttachHook marks subscribers that must observe the complete
// attach-time replay before Manager.Acquire returns.
type SynchronousAttachHook interface {
	SynchronousAttach()
}

// ProgressiveHistorySubscriber marks subscribers whose client negotiated a
// contract version that accepts segmented head pages after the terminal tail
// page. Hydration consults it to pick progressive delivery; subscribers that
// do not implement it keep the complete root-to-leaf stream.
type HistoryResumeSubscriber interface {
	HistoryResume() *coldhistory.ResumeCursor
}

type ProgressiveHistorySubscriber interface {
	ProgressiveHistory() bool
}

// OnDemandHistorySubscriber requests a bounded tail without warm head pages.
type OnDemandHistorySubscriber interface {
	OnDemandHistory() bool
}

// Stats preserves provider statistics verbatim so structured token/cache data
// reaches frontend consumers without a lossy numeric projection.
type Stats struct {
	Tokens       json.RawMessage `json:"tokens,omitempty"`
	Cost         float64         `json:"cost,omitempty"`
	ContextUsage json.RawMessage `json:"contextUsage,omitempty"`
}

type RunSnapshot struct {
	Streaming  bool
	Compacting bool
}

type EngineQueueSnapshot struct {
	PendingMessageCount int
	Ordered             []omorpc.QueuedMessage
}

type Model struct{ Provider, ModelID, Name string }
type CommandSourceInfo struct {
	Path, BaseDir, Source, Scope, Origin string
}
type CommandInfo struct {
	Name, Description, Source, Syntax string
	SourceInfo                        *CommandSourceInfo
}
