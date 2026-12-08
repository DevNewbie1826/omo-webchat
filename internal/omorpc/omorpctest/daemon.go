// Package omorpctest is the shared, exported mock of the omo agent's
// unix-socket RPC engine, usable by any test package (internal/session,
// internal/api, ...). It speaks the verified wire protocol (newline-JSON
// over a unix socket, response envelopes, stable error codes) and models
// enough daemon state to exercise a session orchestration layer:
//
//   - session registry: open_session{cwd} mints a fresh durable id +
//     sessionFile; open_session{sessionPath} resumes with a durable id
//     that is STABLE across Stop/Restart (socket preserved, durable state
//     reused, epoch-local "rpc-N" handles keep incrementing)
//   - scriptable failure modes: FailNext (any command, any stable code),
//     FailOpenPath (transient per-path failures, e.g. session_path_in_use),
//     DropConnections (mid-request disconnect), SetRefuseMode (daemon down)
//   - scripted run streams: SetPromptScript / SetCompactScript attach a
//     sequence of unsolicited events to a session; HoldPrompt delays the
//     event stream after the accepted response so tests can hold a run open
//   - UnloadSession evicts a live session (subsequent commands fail
//     unknown_session) and emits a session_unloaded event; EvictUsedSessionOnNextRoutingCommand
//     models silent provider-side eviction discovered by the next command
//   - Emit / EmitSession inject unsolicited events; WriteRaw injects
//     hostile bytes verbatim
//
// Requests are handled concurrently (one goroutine per request), so
// BlockHandler can reorder replies deterministically. Counters persist
// across Restart. The API never touches package testing: allocate the
// socket dir with the test framework of your choice and call Start.
package omorpctest

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/DevNewbie1826/omo-webchat/internal/omorpc/omorpctest/transport"
	"net"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/omorpc"
)

// Stable wire names re-exported for scripting convenience.
const (
	EventAgentStart      = "agent_start"
	EventAgentEnd        = "agent_end"
	EventAgentSettled    = "agent_settled"
	EventMessageDelta    = "message_delta"
	EventMessage         = "message"
	EventTool            = "tool"
	EventSessionUnloaded = "session_unloaded"

	// The lifecycle records the host fanout broadcasts to EVERY connection
	// (session-event-fanout.js:5-11). Every other record type is session-scoped.
	EventAgentIdle     = "agent_idle"
	EventSessionOpened = "session_opened"
	EventSessionClosed = "session_closed"

	EventQueueUpdate = omorpc.EventQueueUpdate

	CodeSessionPathInUse = omorpc.ErrCodeSessionPathInUse
	CodeUnknownSession   = omorpc.ErrCodeUnknownSession
)

// mediaRef addresses one fetchable inline media block: the durable session
// it belongs to plus the placeholder ref a media_placeholders client
// received (toolCallId, contentIndex).
type mediaRef struct {
	path         string
	toolCallID   string
	contentIndex int
}

// queuedItem is one pending queue entry held by the mock.
type queuedItem struct {
	text  string
	mode  string
	order int
}

// daemonSession is one provider-side session known to the daemon.
type daemonSession struct {
	path      string // durable sessionFile path (registry key)
	durableID string // durable UUID stored in the session file
	rpcID     string // CURRENT epoch-local routing handle ("rpc-N")
	live      bool   // false after UnloadSession or daemon Stop/Restart
	used      bool   // at least one command reached the current routing handle
	history   []any  // durable transcript returned by get_entries
	leafID    string
	name      string
	cwd       string
	opens     int
	prompts   []string

	// clientCaps is the capability list the opener connection advertised
	// through set_client_info before opening the session — the daemon-side
	// view a session binding inherits. nil when the opener never sent the
	// record (the daemon's process-environment fallback is then in force,
	// which this mock models as empty).
	clientCaps []string

	// Pending queue model (observed engine behavior): steer during an
	// active run parks the message in the steering queue; follow_up parks
	// it in the follow-up queue. abort leaves both intact. After a run's agent_settled exactly one head follow-up item is consumed
	// as the next run. enqueueSeq assigns each entry its enqueueOrder.
	steering      []queuedItem
	followUp      []queuedItem
	enqueueSeq    int
	runActive     bool
	compactActive bool

	pendingQuestions []map[string]any
	otherApprovalIDs map[string]struct{}
	reaskQuestions   bool

	// ghost models the host's rollback ghost: the registry entry is still OPEN
	// and listed - same routing handle, same attachments, same durable identity -
	// but its router binding was rolled back, so every session-scoped command
	// answers unknown_session until an open_session naming its path ATTACHES to
	// that same entry and the binding is recreated (HOST
	// session-registry-attach.js:2-39, session-command-router.js:534).
	ghost bool
}

// queueSnapshotLocked is the session's queue as the wire sees it: the
// follow-up texts, every pending entry in enqueue order, and the total.
// Callers hold d.mu.
func queueSnapshotLocked(rec *daemonSession) (followUp []string, ordered []any, pending int) {
	followUp = []string{}
	for _, it := range rec.followUp {
		followUp = append(followUp, it.text)
	}
	ordered = []any{}
	pending = len(rec.steering) + len(rec.followUp)
	items := append(append([]queuedItem(nil), rec.steering...), rec.followUp...)
	sort.SliceStable(items, func(i, j int) bool { return items[i].order < items[j].order })
	for _, it := range items {
		ordered = append(ordered, map[string]any{
			"text": it.text, "mode": it.mode, "enqueueOrder": it.order,
		})
	}
	return followUp, ordered, pending
}

// queueUpdateEventLocked builds the queue_update event payload for the
// session. Observed engine behavior: the live event carries both queues and
// the ordered entries but NOT the pending count that get_state reports -
// consumers derive the count from the arrays. Callers hold d.mu.
func queueUpdateEventLocked(rec *daemonSession) map[string]any {
	followUp, ordered, _ := queueSnapshotLocked(rec)
	steering := make([]string, 0, len(rec.steering))
	for _, it := range rec.steering {
		steering = append(steering, it.text)
	}
	return map[string]any{
		"type":      EventQueueUpdate,
		"sessionId": rec.rpcID,
		"steering":  steering,
		"followUp":  followUp,
		"ordered":   ordered,
	}
}

// enqueueLocked parks text in the named queue. Callers hold d.mu.
func enqueueLocked(rec *daemonSession, queue *[]queuedItem, mode, text string) {
	rec.enqueueSeq++
	*queue = append(*queue, queuedItem{text: text, mode: mode, order: rec.enqueueSeq})
}

type openFailure struct {
	code      string
	remaining int
}

type promptApplyBarrier struct {
	entered     chan struct{}
	enteredOnce sync.Once
	release     chan struct{}
}

// Daemon is the mock engine. The zero value is not usable; use New + Start.
type Daemon struct {
	sockPath   string
	sessionsDn string

	mu                   sync.Mutex
	ln                   net.Listener
	conns                map[net.Conn]struct{}
	serverVersion        string
	protocolVersion      int
	capabilities         []string
	mode                 string
	handlerGate          map[string]<-chan struct{}
	handlerGateByPath    map[string]map[string]<-chan struct{}
	failNext             map[string]string
	pathFailures         map[string]openFailure
	media                map[mediaRef]map[string]any
	nextOpenIdentity     string
	evictUsedSession     bool
	refuse               bool
	connections          int
	handshakes           int
	refusals             int
	opens                int
	closes               int
	rpcCounter           int
	questionCounter      int
	registry             map[string]*daemonSession
	rpcPaths             map[string]string // every minted routing id -> durable path
	promptScripts        map[string][]map[string]any
	compactScripts       map[string][]map[string]any
	promptHolds          map[string]chan struct{}
	promptApplyBarriers  map[string]*promptApplyBarrier
	requests             []map[string]any
	dropQuestionResponse bool

	legacyEmptyUnknownHistory bool
	omitActivityFields        bool

	// Daemon-side client capability view: per-connection sets start empty
	// and are populated only by the session-less set_client_info record.
	clientCaps     map[net.Conn][]string
	clientInfos    int
	clientInfoFeed chan struct{}

	defaultPromptScript []map[string]any
	writeMu             sync.Mutex

	// Attachment-scoped mode (opt-in; see EnableAttachmentScope). Every field
	// below stays empty until the mode is on, so the default-mode code paths
	// behave exactly as they did before.
	attachmentScope    bool
	connSeq            int
	connOrdinals       map[net.Conn]int
	connAttachments    map[net.Conn]map[string]int
	sessionAttachments map[string]int
	retainedSessions   map[string]bool
	closeRequests      map[int]int
	attachmentFeed     chan struct{}

	requestFeed      chan map[string]any
	questionDropFeed chan struct{}
	historyFeed      chan struct{}
	handshakeFeed    chan struct{}
	refusalFeed      chan struct{}
	closeFeed        chan struct{}
}

// New creates a stopped daemon that will serve unix://<dir>/d.sock. The
// daemon also mints fresh session files under <dir>/sessions. Call Start to
// begin accepting connections.
func New(dir string) *Daemon {
	return &Daemon{
		sockPath:            filepath.Join(dir, "d.sock"),
		sessionsDn:          filepath.Join(dir, "sessions"),
		serverVersion:       "1.2.3",
		protocolVersion:     1,
		capabilities:        []string{"multi_session", "extension_events", "custom_unsupported"},
		mode:                "multi",
		handlerGate:         map[string]<-chan struct{}{},
		handlerGateByPath:   map[string]map[string]<-chan struct{}{},
		failNext:            map[string]string{},
		pathFailures:        map[string]openFailure{},
		media:               map[mediaRef]map[string]any{},
		conns:               map[net.Conn]struct{}{},
		registry:            map[string]*daemonSession{},
		clientCaps:          map[net.Conn][]string{},
		clientInfoFeed:      make(chan struct{}, 1),
		rpcPaths:            map[string]string{},
		promptScripts:       map[string][]map[string]any{},
		compactScripts:      map[string][]map[string]any{},
		promptHolds:         map[string]chan struct{}{},
		promptApplyBarriers: map[string]*promptApplyBarrier{},
		connOrdinals:        map[net.Conn]int{},
		connAttachments:     map[net.Conn]map[string]int{},
		sessionAttachments:  map[string]int{},
		retainedSessions:    map[string]bool{},
		closeRequests:       map[int]int{},
		attachmentFeed:      make(chan struct{}, 1),

		requestFeed:      make(chan map[string]any, 256),
		questionDropFeed: make(chan struct{}, 1),
		historyFeed:      make(chan struct{}, 256),
		handshakeFeed:    make(chan struct{}, 1),
		refusalFeed:      make(chan struct{}, 1),
		closeFeed:        make(chan struct{}, 256),
	}
}

// NewAt is New with an explicit socket path: the daemon serves
// unix://<socketPath> and mints fresh session files under <dir>/sessions. It
// exists for harnesses that must present the mock at a consumer-mandated
// pathname — e.g. the ensure layout <agentDir>/rpc/rpc.sock — which New's
// fixed d.sock base name cannot reach through path configuration alone.
func NewAt(dir, socketPath string) *Daemon {
	d := New(dir)
	d.sockPath = socketPath
	return d
}

// SocketPath is the unix socket the daemon listens on.
func (d *Daemon) SocketPath() string { return d.sockPath }

// Start (re)opens the listener. Counters, registry, and scripting persist.
// Idempotent while running.
func (d *Daemon) Start() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.ln != nil {
		return nil
	}
	_ = os.Remove(d.sockPath) // stale socket from a previous lifetime
	ln, err := transport.Listen(d.sockPath)
	if err != nil {
		return fmt.Errorf("omorpctest: listen %s: %w", d.sockPath, err)
	}
	d.ln = ln
	go d.acceptLoop(ln)
	return nil
}

// Stop closes the listener and every live connection and marks all
// sessions unloaded, simulating a daemon shutdown. The socket path can be
// re-served with Start (or Restart).
func (d *Daemon) Stop() {
	d.mu.Lock()
	if d.ln != nil {
		_ = d.ln.Close()
		d.ln = nil
	}
	conns := make([]net.Conn, 0, len(d.conns))
	for c := range d.conns {
		conns = append(conns, c)
	}
	d.conns = map[net.Conn]struct{}{}
	for _, rec := range d.registry {
		rec.live = false
		rec.reaskQuestions = true
	}
	d.mu.Unlock()
	for _, c := range conns {
		_ = c.Close()
	}
}

// Restart simulates a full daemon restart: the listener reopens on the same
// socket path, live sessions are gone, but the durable session registry
// (sessionPath -> durable id) and all counters persist. On Windows the old
// socket file can stay delete-pending briefly while handles close, and the OS
// signals no release, so rebinding retries (bounded) rather than leaving the
// daemon silently down.
func (d *Daemon) Restart() {
	d.Stop()
	deadline := time.Now().Add(5 * time.Second)
	for {
		err := d.Start()
		if err == nil {
			return
		}
		if time.Now().After(deadline) {
			panic(err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (d *Daemon) acceptLoop(ln net.Listener) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			return // listener closed
		}
		d.mu.Lock()
		d.connections++
		d.connSeq++
		d.connOrdinals[conn] = d.connSeq
		if d.refuse {
			d.refusals++
			d.notify(d.refusalFeed)
			d.mu.Unlock()
			_ = conn.Close()
			continue
		}
		d.conns[conn] = struct{}{}
		d.mu.Unlock()
		go d.readLoop(conn)
	}
}

func (d *Daemon) readLoop(conn net.Conn) {
	br := bufio.NewReader(conn)
	for {
		line, err := br.ReadBytes('\n')
		if err != nil {
			d.mu.Lock()
			delete(d.conns, conn)
			delete(d.clientCaps, conn)
			delete(d.connOrdinals, conn)
			d.detachConnectionLocked(conn)
			d.mu.Unlock()
			_ = conn.Close()
			return
		}
		var req map[string]any
		if json.Unmarshal(line, &req) != nil {
			continue
		}
		d.record(req)
		go d.handleSessionRequest(conn, req)
	}
}

func (d *Daemon) record(req map[string]any) {
	d.mu.Lock()
	d.requests = append(d.requests, req)
	d.mu.Unlock()
	select {
	case d.requestFeed <- req:
	default:
	}
}

// sessionByRPC requires d.mu.
func (d *Daemon) sessionByRPC(sid string) *daemonSession {
	if sid == "" {
		return nil
	}
	for _, rec := range d.registry {
		if rec.rpcID == sid {
			return rec
		}
	}
	return nil
}

func (d *Daemon) handle(conn net.Conn, req map[string]any) {
	id, _ := req["id"].(string)
	cmd, _ := req["type"].(string)
	sid, _ := req["sessionId"].(string)
	d.mu.Lock()
	gate := d.handlerGate[cmd]
	path, _ := req["sessionPath"].(string)
	if path == "" {
		if rec := d.sessionByRPC(sid); rec != nil {
			path = rec.path
		}
	}
	if pathGates := d.handlerGateByPath[cmd]; pathGates != nil {
		if pathGate := pathGates[path]; pathGate != nil {
			gate = pathGate
		}
	}
	code, failing := d.failNext[cmd]
	if failing {
		delete(d.failNext, cmd)
	}
	d.mu.Unlock()

	if gate != nil {
		<-gate
	}
	if failing {
		d.write(conn, map[string]any{
			"id": id, "type": "response", "command": cmd,
			"success": false, "error": code,
		})
		return
	}
	switch cmd {
	case omorpc.CmdGetProtocolInfo:
		d.mu.Lock()
		d.handshakes++
		d.notify(d.handshakeFeed)
		ver, pv, caps, mode := d.serverVersion, d.protocolVersion, d.capabilities, d.mode
		d.mu.Unlock()
		d.write(conn, d.resp(id, cmd, sid, map[string]any{
			"protocolVersion": pv,
			"serverVersion":   ver,
			"capabilities":    caps,
			"mode":            mode,
		}))
		return

	case omorpc.CmdOpenSession:
		d.handleOpenSession(conn, id, req)
		return

	case omorpc.CmdListSessions:
		d.handleListSessions(conn, id, cmd, sid)
		return

	case omorpc.CmdSetClientInfo:
		// Observed engine behavior on the multi-session daemon path: a
		// connection's capability set starts empty and this session-less
		// record is what populates it, replacing any earlier list. The
		// reply carries no data payload.
		d.mu.Lock()
		d.clientCaps[conn] = stringList(req["capabilities"])
		d.clientInfos++
		d.notify(d.clientInfoFeed)
		d.mu.Unlock()
		d.write(conn, map[string]any{
			"id": id, "type": "response", "command": cmd,
			"success": true,
		})
		return
	}

	// Session-scoped commands from here on.
	if sid == "" && (cmd == omorpc.CmdExtensionUIResponse || cmd == "extension_ui_progress") {
		d.write(conn, map[string]any{
			"id": id, "type": "response", "command": cmd,
			"success": false, "error": omorpc.ErrCodeMissingSessionID,
		})
		return
	}
	d.mu.Lock()
	rec := d.sessionByRPC(sid)
	// A ghost is listed but has no router binding: every session-scoped command
	// answers unknown_session until an open_session naming its path attaches to
	// the same entry (HOST session-command-router.js:534).
	live := rec != nil && rec.live && !rec.ghost
	if live && d.evictUsedSession && rec.used {
		rec.live = false
		d.evictUsedSession = false
		live = false
	}
	var recPath, recDurable string
	if live {
		rec.used = true
		recPath, recDurable = rec.path, rec.durableID
	}
	var script []map[string]any
	var hold chan struct{}
	d.mu.Unlock()

	if !live {
		d.write(conn, map[string]any{
			"id": id, "type": "response", "command": cmd,
			"success": false, "error": omorpc.ErrCodeUnknownSession,
		})
		return
	}

	switch cmd {
	case omorpc.CmdExtensionUIResponse:
		d.handleQuestionResponse(conn, rec, req)
		return

	case "extension_ui_progress":
		d.handleQuestionProgress(conn, rec, req)
		return

	case omorpc.CmdCloseSession:
		d.mu.Lock()
		if d.attachmentScope {
			// Ownership, not knowledge of the handle, authorizes a close (HOST
			// session-command-router.js:753-761): routing handles are public on a
			// shared host, so a connection that never attached holds no claim and
			// must not be able to release another client's.
			d.closeRequests[d.connOrdinals[conn]]++
			if !d.connAttachedLocked(conn, rec.path) {
				d.mu.Unlock()
				d.write(conn, map[string]any{
					"id": id, "type": "response", "command": cmd,
					"success": false, "error": omorpc.ErrCodeUnknownSession,
				})
				return
			}
			// An explicit close releases the CALLER's attachment and ends the
			// session at zero attachments even when it is retained (HOST
			// session-command-router.js:770-771, session-teardown.js:19-41).
			d.releaseConnAttachmentLocked(conn, rec.path, true)
		} else {
			rec.live = false
		}
		d.closes++
		d.notify(d.closeFeed)
		d.mu.Unlock()
		d.write(conn, d.resp(id, cmd, sid, map[string]any{}))
		return

	case omorpc.CmdPrompt:
		d.mu.Lock()
		applyBarrier := d.promptApplyBarriers[recPath]
		d.mu.Unlock()
		if applyBarrier != nil {
			applyBarrier.enteredOnce.Do(func() { close(applyBarrier.entered) })
			<-applyBarrier.release
		}
		d.mu.Lock()
		script = takeScript(d.promptScripts, recPath)
		if script == nil && d.defaultPromptScript != nil {
			script = append([]map[string]any(nil), d.defaultPromptScript...)
		}
		hold = d.promptHolds[recPath]
		rpcID := rec.rpcID // read under mu: handleOpenSession may reassign it concurrently (resume)
		if message, _ := req["message"].(string); message != "" {
			rec.prompts = append(rec.prompts, message)
			d.appendHistoryEntryLocked(rec, map[string]any{"role": "user", "content": message})
		}
		// The run is observably active from the accepted response until its
		// agent_end, so steers issued while the scripted stream is held
		// behind its gate still queue.
		rec.runActive = true
		for _, event := range script {
			typ, _ := event["type"].(string)
			if typ != EventMessage && typ != "message_end" {
				continue
			}
			if message, ok := event["message"].(map[string]any); ok {
				entry := make(map[string]any, len(message)+1)
				entry["type"] = "message"
				for key, value := range message {
					entry[key] = value
				}
				d.appendHistoryEntryLocked(rec, entry)
			}
		}
		d.mu.Unlock()
		d.write(conn, d.resp(id, cmd, sid, map[string]any{"accepted": true}))
		if hold != nil {
			<-hold
		}
		d.emitScript(conn, rpcID, rec, script)
		return

	case omorpc.CmdCompact:
		d.mu.Lock()
		script = takeScript(d.compactScripts, recPath)
		rpcID := rec.rpcID // same lock discipline as CmdPrompt
		d.mu.Unlock()
		d.write(conn, d.resp(id, cmd, sid, map[string]any{"started": true}))
		d.emitScript(conn, rpcID, rec, script)
		return

	case omorpc.CmdGetEntries:
		d.mu.Lock()
		entries := append([]any{}, rec.history...)
		leafID := rec.leafID
		legacyEmpty := d.legacyEmptyUnknownHistory
		d.mu.Unlock()
		since, _ := req["since"].(string)
		if since != "" {
			entries = entriesAfter(entries, since)
			if entries == nil {
				if !legacyEmpty {
					d.write(conn, map[string]any{"id": id, "type": "response", "command": cmd, "sessionId": sid, "success": false, "error": "Entry not found: " + since})
					return
				}
				entries = []any{}
			}
		}
		d.write(conn, d.resp(id, cmd, sid, map[string]any{"entries": entries, "leafId": leafID}))
		return

	case omorpc.CmdFollowUp:
		message, _ := req["message"].(string)
		d.mu.Lock()
		var update map[string]any
		if message != "" {
			enqueueLocked(rec, &rec.followUp, omorpc.StreamingFollowUp, message)
			update = queueUpdateEventLocked(rec)
		}
		d.mu.Unlock()
		d.write(conn, d.resp(id, cmd, sid, map[string]any{}))
		if update != nil {
			d.write(conn, update)
		}
		return

	case omorpc.CmdSteer:
		message, _ := req["message"].(string)
		d.mu.Lock()
		var update map[string]any
		// Observed engine behavior: a steer only queues while a run is
		// active; otherwise there is nothing to inject into.
		if rec.runActive && message != "" {
			enqueueLocked(rec, &rec.steering, omorpc.StreamingSteer, message)
			update = queueUpdateEventLocked(rec)
		}
		d.mu.Unlock()
		d.write(conn, d.resp(id, cmd, sid, map[string]any{}))
		if update != nil {
			d.write(conn, update)
		}
		return

	case omorpc.CmdAbort:
		// Observed engine behavior: abort cancels the run but leaves the
		// queued messages intact.
		d.write(conn, d.resp(id, cmd, sid, map[string]any{}))
		return

	case omorpc.CmdGetFollowUpMessages:
		d.mu.Lock()
		followUp, _, _ := queueSnapshotLocked(rec)
		d.mu.Unlock()
		d.write(conn, d.resp(id, cmd, sid, map[string]any{"messages": followUp}))
		return

	case omorpc.CmdClearQueue:
		d.mu.Lock()
		steeringTexts := make([]string, 0, len(rec.steering))
		for _, it := range rec.steering {
			steeringTexts = append(steeringTexts, it.text)
		}
		followUpTexts := make([]string, 0, len(rec.followUp))
		for _, it := range rec.followUp {
			followUpTexts = append(followUpTexts, it.text)
		}
		rec.steering, rec.followUp = nil, nil
		update := queueUpdateEventLocked(rec)
		d.mu.Unlock()
		d.write(conn, d.resp(id, cmd, sid, map[string]any{"steering": steeringTexts, "followUp": followUpTexts}))
		d.write(conn, update)
		return

	case omorpc.CmdGetState:
		d.mu.Lock()
		followUp, ordered, pending := queueSnapshotLocked(rec)
		questions := pendingQuestionsLocked(rec)
		running, compacting, omitActivity := rec.runActive, rec.compactActive, d.omitActivityFields
		d.mu.Unlock()
		state := map[string]any{
			"isStreaming": running, "isCompacting": compacting,
			"sessionId":     recDurable,
			"sessionFile":   recPath,
			"thinkingLevel": "off",
			"messageCount":  1,

			"followUp":            followUp,
			"ordered":             ordered,
			"pendingMessageCount": pending,
			"pendingQuestions":    questions,
		}
		if omitActivity {
			delete(state, "isStreaming")
			delete(state, "isCompacting")
		}
		d.write(conn, d.resp(id, cmd, sid, state))
		return

	case omorpc.CmdGetAvailableModels:
		d.write(conn, d.resp(id, cmd, sid, map[string]any{
			"models": []any{map[string]any{
				"provider": "anthropic", "modelId": "claude-fake", "name": "Claude Fake",
			}},
		}))
		return

	case omorpc.CmdGetCommands:
		d.write(conn, d.resp(id, cmd, sid, map[string]any{"commands": []any{}}))

	case omorpc.CmdGetMessages:
		d.write(conn, d.resp(id, cmd, sid, map[string]any{"messages": []any{}}))

	case omorpc.CmdGetMedia:
		// On-demand fetch of a media block a media_placeholders client
		// received as an image_ref stub. Only coordinates armed through
		// SetSessionMedia resolve; anything else is media_not_found, modeling
		// the engine's durable-entry lookup for an unknown tool call or a
		// content index that does not point at an image block.
		toolCallID, _ := req["toolCallId"].(string)
		contentIndex := 0
		if f, ok := req["contentIndex"].(float64); ok {
			contentIndex = int(f)
		}
		d.mu.Lock()
		content, found := d.media[mediaRef{path: recPath, toolCallID: toolCallID, contentIndex: contentIndex}]
		d.mu.Unlock()
		if !found {
			d.write(conn, map[string]any{
				"id": id, "type": "response", "command": cmd,
				"success": false, "error": omorpc.ErrCodeMediaNotFound,
			})
			return
		}
		d.write(conn, d.resp(id, cmd, sid, map[string]any{
			"toolCallId": toolCallID, "contentIndex": contentIndex, "content": content,
		}))
		return

	default:
		// set_model, set_thinking_level, set_session_name, set_auto_compaction,
		// get_session_stats, extension_request: plain success, no data
		// payload required.
		d.write(conn, d.resp(id, cmd, sid, map[string]any{}))
	}
}

func takeScript(m map[string][]map[string]any, key string) []map[string]any {
	script := m[key]
	delete(m, key)
	return script
}

func (d *Daemon) handleOpenSession(conn net.Conn, id string, req map[string]any) {
	path, _ := req["sessionPath"].(string)
	cwd, _ := req["cwd"].(string)

	d.mu.Lock()
	d.opens++
	if code, ok := d.failNext[omorpc.CmdOpenSession]; ok {
		delete(d.failNext, omorpc.CmdOpenSession)
		d.mu.Unlock()
		d.write(conn, map[string]any{
			"id": id, "type": "response", "command": omorpc.CmdOpenSession,
			"success": false, "error": code,
		})
		return
	}
	if failure := d.pathFailures[path]; failure.remaining > 0 {
		failure.remaining--
		d.pathFailures[path] = failure
		d.mu.Unlock()
		d.write(conn, map[string]any{
			"id": id, "type": "response", "command": omorpc.CmdOpenSession,
			"success": false, "error": failure.code,
		})
		return
	}
	var rec *daemonSession
	attach := false
	if path != "" {
		rec = d.registry[path]
		if rec == nil {
			rec = &daemonSession{path: path, durableID: durableForPath(path)}
			d.registry[path] = rec
		}
		if rec.ghost {
			// Healing open: the registry entry never left the open state, so a
			// path-naming open ATTACHES to the same entry - same handle, one more
			// attachment, attached:true with the current state - and the router
			// recreates the missing binding. The attachments the entry already
			// holds (its original owner's) are preserved, not discarded (HOST
			// session-registry.js:80-81, session-registry-attach.js:2-39,
			// session-command-router.js:534).
			rec.ghost = false
			attach = d.attachmentScope && rec.live
		} else if d.attachmentScope && rec.live {
			attach = true
		}
	} else {
		durable := fmt.Sprintf("durable-%08d-4f2a-9c31", d.opens)
		path = filepath.Join(d.sessionsDn, durable+".jsonl")
		rec = &daemonSession{path: path, durableID: durable}
		d.registry[path] = rec
		_ = writeSessionHeader(rec)
	}
	if attach {
		// Attaching to a LIVE session keeps its routing handle, counts one more
		// attachment and reports the current state next to "attached": true
		// (HOST session-registry.js:80-81, session-registry-attach.js:2-39,
		// session-command-router.js:582-595). A fresh open never carries the
		// field, which is what makes it meaningful.
		d.attachLocked(conn, rec)
		response := d.resp(id, omorpc.CmdOpenSession, "", map[string]any{
			"sessionId": rec.rpcID,
			"attached":  true,
			"state":     d.openSessionStateLocked(rec, rec.durableID),
		})
		if d.omitActivityFields {
			state := response["data"].(map[string]any)["state"].(map[string]any)
			delete(state, "isStreaming")
			delete(state, "isCompacting")
		}
		d.mu.Unlock()
		d.write(conn, response)
		return
	}
	d.rpcCounter++
	rec.rpcID = fmt.Sprintf("rpc-%d", d.rpcCounter)
	d.rpcPaths[rec.rpcID] = rec.path
	rec.live = true
	rec.used = false
	rec.opens++
	rec.clientCaps = append([]string(nil), d.clientCaps[conn]...)
	if d.attachmentScope {
		// A fresh or resumed open attaches its opener (attachments=1).
		d.attachLocked(conn, rec)
	}
	reasks := d.reaskQuestionsLocked(rec)
	if cwd != "" {
		rec.cwd = cwd
	}
	// Snapshot all response fields while the registry lock protects the session.
	// A concurrent resume can otherwise replace rec.rpcID before the response is encoded.
	durableID := rec.durableID
	if d.nextOpenIdentity != "" {
		durableID, d.nextOpenIdentity = d.nextOpenIdentity, ""
	}
	response := d.resp(id, omorpc.CmdOpenSession, "", map[string]any{
		"sessionId": rec.rpcID,
		"state":     d.openSessionStateLocked(rec, durableID),
	})
	if d.omitActivityFields {
		state := response["data"].(map[string]any)["state"].(map[string]any)
		delete(state, "isStreaming")
		delete(state, "isCompacting")
	}
	d.mu.Unlock()

	d.write(conn, response)
	for _, event := range reasks {
		d.write(conn, event)
	}
}

// openSessionStateLocked is the state payload of an open_session response, for
// both a fresh/resumed open and an attach to a live session. Callers hold d.mu.
func (d *Daemon) openSessionStateLocked(rec *daemonSession, durableID string) map[string]any {
	return map[string]any{
		"isStreaming": rec.runActive, "isCompacting": rec.compactActive,
		"sessionId":     durableID,
		"sessionFile":   rec.path,
		"model":         map[string]any{"provider": "anthropic", "modelId": "claude-fake"},
		"thinkingLevel": "off",
		"sessionName":   rec.name,
		"entries":       []any{},
		"messageCount":  0,

		"followUp":            []any{},
		"ordered":             []any{},
		"pendingMessageCount": 0,
		"pendingQuestions":    pendingQuestionsLocked(rec),
	}
}

// SetOmitActivityFields models engines that omit optional activity snapshots
// without changing their actual run/compaction state or live lifecycle events.
func (d *Daemon) SetOmitActivityFields(omit bool) {
	d.mu.Lock()
	d.omitActivityFields = omit
	d.mu.Unlock()
}

// OverrideNextOpenIdentity corrupts only the next successful open response,
// leaving the stored conversation and provider registry identity untouched.
func (d *Daemon) OverrideNextOpenIdentity(identity string) {
	d.mu.Lock()
	d.nextOpenIdentity = identity
	d.mu.Unlock()
}

// durableForPath derives a stable durable id for an unknown resumed path:
// the daemon (real or mock) owns resume validity, and the id must not
// change across restarts for the same file.
func durableForPath(path string) string {
	sum := sha256.Sum256([]byte(path))
	return "durable-" + hex.EncodeToString(sum[:4]) + "-7d24-4b1e-resume"
}

func writeSessionHeader(rec *daemonSession) error {
	if err := os.MkdirAll(filepath.Dir(rec.path), 0o755); err != nil {
		return err
	}
	file, err := os.Create(rec.path)
	if err != nil {
		return err
	}
	defer file.Close()
	return json.NewEncoder(file).Encode(map[string]any{
		"type": "session", "version": 3, "id": rec.durableID,
		"timestamp": time.Now().UTC().Format(time.RFC3339Nano), "cwd": filepath.Dir(rec.path),
	})
}

// appendHistoryEntryLocked updates the mock's RPC transcript and its durable
// JSONL file together. Callers hold d.mu.
func (d *Daemon) appendHistoryEntryLocked(rec *daemonSession, payload map[string]any) {
	id := fmt.Sprintf("entry-%d", len(rec.history)+1)
	var parent any
	if rec.leafID != "" {
		parent = rec.leafID
	}
	message, _ := payload["message"].(map[string]any)
	if message == nil {
		message = map[string]any{}
		for key, value := range payload {
			if key != "type" && key != "id" && key != "parentId" {
				message[key] = value
			}
		}
	}
	entry := map[string]any{"type": "message", "id": id, "parentId": parent, "message": message}
	rec.history = append(rec.history, entry)
	rec.leafID = id
	d.notify(d.historyFeed)
	file, err := os.OpenFile(rec.path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err == nil {
		_ = json.NewEncoder(file).Encode(entry)
		_ = file.Close()
	}
}

// UseLegacyEmptyUnknownHistory explicitly scripts the former fixture response
// for replay compatibility tests. New authority tests must use the default
// engine behavior: an unknown since cursor is a provider error, never success.
func (d *Daemon) UseLegacyEmptyUnknownHistory() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.legacyEmptyUnknownHistory = true
}

func entriesAfter(entries []any, since string) []any {
	for i, raw := range entries {
		entry, _ := raw.(map[string]any)
		if id, _ := entry["id"].(string); id == since {
			return entries[i+1:]
		}
	}
	return nil
}

func (d *Daemon) resp(id, cmd, sid string, data map[string]any) map[string]any {
	resp := map[string]any{
		"id": id, "type": "response", "command": cmd,
		"success": true, "data": data,
	}
	if sid != "" {
		resp["sessionId"] = sid
	}
	return resp
}

// emitScript writes each scripted event with the session's current rpc id
// injected, in order, on the handler goroutine: to the requesting connection by
// default, and under attachment scope through the fanout rule. After the
// script's agent_end it settles at agent_settled, which consumes one head
// follow-up item as the next run.
func (d *Daemon) emitScript(conn net.Conn, rpcID string, rec *daemonSession, script []map[string]any) {
	for _, ev := range script {
		e := make(map[string]any, len(ev)+1)
		for k, v := range ev {
			e[k] = v
		}
		e["sessionId"] = rpcID
		typ, _ := ev["type"].(string)
		d.mu.Lock()
		applyActivityEventLocked(rec, ev)
		applyQuestionEventLocked(rec, e)
		d.mu.Unlock()
		d.writeSessionRecord(conn, rpcID, typ, e)
		if typ == EventAgentSettled {
			d.consumeNextFollowUp(conn, rec)
		}
	}
}

// consumeNextFollowUp runs the head follow-up item after the current run's
// agent_settled: exactly ONE item is consumed per run end, announced by a
// queue_update followed by the next run's agent_start/agent_end.
func (d *Daemon) consumeNextFollowUp(conn net.Conn, rec *daemonSession) {
	d.mu.Lock()
	if len(rec.followUp) == 0 {
		d.mu.Unlock()
		return
	}
	rec.followUp = rec.followUp[1:]
	update := queueUpdateEventLocked(rec)
	rpcID := rec.rpcID
	d.mu.Unlock()
	d.writeSessionRecord(conn, rpcID, EventQueueUpdate, update)
	d.writeSessionRecord(conn, rpcID, EventAgentStart, map[string]any{"type": EventAgentStart, "sessionId": rpcID})
	d.writeSessionRecord(conn, rpcID, EventAgentEnd, map[string]any{"type": EventAgentEnd, "sessionId": rpcID})
}

// write emits one frame to conn; handler goroutines may write concurrently.
func (d *Daemon) write(conn net.Conn, v map[string]any) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	d.writeMu.Lock()
	defer d.writeMu.Unlock()
	_, _ = conn.Write(append(b, '\n'))
}

// ---- attachment scope (opt-in) ----

// EnableAttachmentScope turns on the host-faithful attachment model: every
// connection carries an attachment count per session, a path-naming open_session
// of a LIVE session attaches instead of re-opening, close_session is ownership
// checked, and session-scoped records reach only the connections attached to
// that session. Call it before Start (and before any client dials). The mode is
// OFF by default, so every existing test keeps the broadcast, no-ownership
// behaviour it was written against.
func (d *Daemon) EnableAttachmentScope() {
	d.mu.Lock()
	d.attachmentScope = true
	d.mu.Unlock()
}

// MarkRetained marks path's session as retain_on_disconnect: a disconnect that
// drops the last attachment leaves it live at zero attachments, while an
// explicit close_session still ends it.
func (d *Daemon) MarkRetained(path string) {
	d.mu.Lock()
	d.retainedSessions[path] = true
	d.mu.Unlock()
}

// Attachments reports how many attachments the session stored at path currently
// holds, across all connections. Always 0 while the attachment mode is off.
func (d *Daemon) Attachments(path string) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.sessionAttachments[path]
}

// AwaitAttachments waits on the attachment feed until path has exactly n
// attachments. It uses an event signal rather than polling or sleeps.
func (d *Daemon) AwaitAttachments(path string, n int, timeout time.Duration) bool {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for {
		if d.Attachments(path) == n {
			return true
		}
		select {
		case <-d.attachmentFeed:
		case <-deadline.C:
			return false
		}
	}
}

// ConnectionOrdinals lists the accept order of the currently live connections,
// oldest first. An ordinal is stable for the life of its connection and keeps
// addressing CloseRequestsFrom's counters after it disconnects.
func (d *Daemon) ConnectionOrdinals() []int {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]int, 0, len(d.connOrdinals))
	for _, ordinal := range d.connOrdinals {
		out = append(out, ordinal)
	}
	sort.Ints(out)
	return out
}

// AttachedSessions lists the session paths the connection with this ordinal is
// attached to, ordered by path.
func (d *Daemon) AttachedSessions(ordinal int) []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	var conn net.Conn
	for c, id := range d.connOrdinals {
		if id == ordinal {
			conn = c
			break
		}
	}
	if conn == nil {
		return nil
	}
	out := make([]string, 0, len(d.connAttachments[conn]))
	for path := range d.connAttachments[conn] {
		out = append(out, path)
	}
	sort.Strings(out)
	return out
}

// CloseRequestsFrom counts the close_session requests received from the
// connection with this ordinal, rejected ones included: the attribution a
// handle-only protocol otherwise hides from a test.
func (d *Daemon) CloseRequestsFrom(ordinal int) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.closeRequests[ordinal]
}

// MakeGhost turns path's listed session into the host's rollback ghost: the
// registry entry stays OPEN - listed with its routing handle and its existing
// attachments - while its router binding is rolled back, so every
// session-scoped command answers unknown_session until an open_session naming
// the path attaches to the same entry (HOST session-registry-attach.js:2-39,
// session-command-router.js:534).
func (d *Daemon) MakeGhost(path string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if rec := d.registry[path]; rec != nil {
		rec.ghost = true
	}
}

// attachLocked records ONE attachment from conn to rec's session. The host
// counts every accepted open, so a connection that opens the same live session
// twice holds two (HOST session-command-router.js:536-539). Callers hold d.mu.
func (d *Daemon) attachLocked(conn net.Conn, rec *daemonSession) {
	sessions := d.connAttachments[conn]
	if sessions == nil {
		sessions = map[string]int{}
		d.connAttachments[conn] = sessions
	}
	sessions[rec.path]++
	d.sessionAttachments[rec.path]++
	d.notify(d.attachmentFeed)
}

// connAttachedLocked reports whether conn holds an attachment to path. Callers
// hold d.mu.
func (d *Daemon) connAttachedLocked(conn net.Conn, path string) bool {
	return d.connAttachments[conn][path] > 0
}

// releaseConnAttachmentLocked drops ONE of conn's attachments to path and
// applies the refcount rule. Callers hold d.mu.
func (d *Daemon) releaseConnAttachmentLocked(conn net.Conn, path string, explicitClose bool) {
	sessions := d.connAttachments[conn]
	if sessions[path] <= 0 {
		return
	}
	if sessions[path] == 1 {
		delete(sessions, path)
		if len(sessions) == 0 {
			delete(d.connAttachments, conn)
		}
	} else {
		sessions[path]--
	}
	d.releaseAttachmentLocked(path, explicitClose)
}

// releaseAttachmentLocked drops ONE attachment count from path. The session
// ends at zero attachments when the release was an explicit close or the
// session is not retained; a retained session survives a disconnect (HOST
// session-teardown.js:19-41). Callers hold d.mu.
func (d *Daemon) releaseAttachmentLocked(path string, explicitClose bool) {
	switch n := d.sessionAttachments[path]; {
	case n <= 1:
		delete(d.sessionAttachments, path)
	default:
		d.sessionAttachments[path] = n - 1
	}
	if d.sessionAttachments[path] == 0 && (explicitClose || !d.retainedSessions[path]) {
		if rec := d.registry[path]; rec != nil {
			rec.live = false
		}
	}
	d.notify(d.attachmentFeed)
}

// detachConnectionLocked releases every attachment a dropped connection held.
// Callers hold d.mu.
func (d *Daemon) detachConnectionLocked(conn net.Conn) {
	if !d.attachmentScope {
		return
	}
	for path, count := range d.connAttachments[conn] {
		for i := 0; i < count; i++ {
			d.releaseAttachmentLocked(path, false)
		}
	}
	delete(d.connAttachments, conn)
}

// pathForRoutingIDLocked resolves a routing handle to the durable session path
// it addresses, including handles that predate a resume. Callers hold d.mu.
func (d *Daemon) pathForRoutingIDLocked(sessionID string) string {
	if sessionID == "" {
		return ""
	}
	if rec := d.sessionByRPC(sessionID); rec != nil {
		return rec.path
	}
	return d.rpcPaths[sessionID]
}

// broadcastLifecycleRecords are the record types the host fanout delivers to
// EVERY connection (session-event-fanout.js:5-11); every other record is
// session-scoped and reaches only the connections attached to that session.
var broadcastLifecycleRecords = map[string]struct{}{
	EventAgentStart:    {},
	EventAgentSettled:  {},
	EventAgentIdle:     {},
	EventSessionOpened: {},
	EventSessionClosed: {},
}

// attachmentTargetsLocked returns the connections one record must reach under
// attachment scope (session-event-fanout.js:99-106): the lifecycle records go
// to every connection, every other record only to the connections attached to
// the addressed session, and a record with no session identity keeps the
// default broadcast. Callers hold d.mu.
func (d *Daemon) attachmentTargetsLocked(sessionID, recordType string) []net.Conn {
	conns := make([]net.Conn, 0, len(d.conns))
	for c := range d.conns {
		conns = append(conns, c)
	}
	if _, lifecycle := broadcastLifecycleRecords[recordType]; lifecycle {
		return conns
	}
	path := d.pathForRoutingIDLocked(sessionID)
	if path == "" {
		return conns
	}
	return attachedConns(conns, d.connAttachments, path)
}

// attachedConns keeps only the connections holding an attachment to path.
func attachedConns(conns []net.Conn, attachments map[net.Conn]map[string]int, path string) []net.Conn {
	out := make([]net.Conn, 0, len(conns))
	for _, c := range conns {
		if attachments[c][path] > 0 {
			out = append(out, c)
		}
	}
	return out
}

// writeSessionRecord delivers one session-scoped record a request handler
// produced: to the requesting connection by default, and under attachment scope
// to every connection the fanout rule selects.
func (d *Daemon) writeSessionRecord(conn net.Conn, rpcID, recordType string, event map[string]any) {
	if !d.attachmentScope {
		d.write(conn, event)
		return
	}
	d.mu.Lock()
	conns := d.attachmentTargetsLocked(rpcID, recordType)
	d.mu.Unlock()
	for _, c := range conns {
		d.write(c, event)
	}
}

// ---- event injection ----

// Emit injects an unsolicited event, verbatim, on every live connection — or,
// under attachment scope, on exactly the connections the fanout rule selects.
func (d *Daemon) Emit(event map[string]any) {
	d.mu.Lock()
	sid, _ := event["sessionId"].(string)
	if sid != "" {
		if rec := d.sessionByRPC(sid); rec != nil {
			applyQuestionEventLocked(rec, event)
		}
	}
	var conns []net.Conn
	if d.attachmentScope {
		recordType, _ := event["type"].(string)
		conns = d.attachmentTargetsLocked(sid, recordType)
	} else {
		conns = make([]net.Conn, 0, len(d.conns))
		for c := range d.conns {
			conns = append(conns, c)
		}
	}
	d.mu.Unlock()
	for _, c := range conns {
		d.write(c, event)
	}
}

// EmitSession injects an unsolicited event with the session's current
// epoch-local routing id attached, on every live connection.
func (d *Daemon) EmitSession(path string, event map[string]any) {
	d.mu.Lock()
	rec := d.registry[path]
	rpcID := ""
	if rec != nil {
		rpcID = rec.rpcID
		applyActivityEventLocked(rec, event)
	}
	d.mu.Unlock()
	e := make(map[string]any, len(event)+1)
	for k, v := range event {
		e[k] = v
	}
	e["sessionId"] = rpcID
	d.Emit(e)
}

// Keep engine state authoritative even when an event's transport is gone.
func applyActivityEventLocked(rec *daemonSession, event map[string]any) {
	switch event["type"] {
	case EventAgentStart:
		rec.runActive = true
	case EventAgentSettled:
		rec.runActive = false
		rec.compactActive = false
	case "compaction_start":
		rec.compactActive = true
	case "compaction_end", "compaction_done":
		rec.compactActive = false
	}
}

// UnloadSession evicts the live session opened from path: subsequent
// session-scoped commands addressed to its routing handle fail
// unknown_session, and exactly one session_unloaded event is emitted.
func (d *Daemon) UnloadSession(path string) {
	d.mu.Lock()
	rec := d.registry[path]
	rpcID := ""
	if rec != nil {
		rec.live = false
		rpcID = rec.rpcID
	}
	d.mu.Unlock()
	if rpcID != "" {
		d.Emit(map[string]any{"type": EventSessionUnloaded, "sessionId": rpcID})
	}
}

// EvictSessionSilently forgets the live routing handle without emitting a
// lifecycle record. The next addressed command observes unknown_session.
func (d *Daemon) EvictSessionSilently(path string) {
	d.mu.Lock()
	if rec := d.registry[path]; rec != nil {
		rec.live = false
	}
	d.mu.Unlock()
}

// EvictSessionWithEvent forgets the live route and emits the observed
// lifecycle event shape with its routing handle.
func (d *Daemon) EvictSessionWithEvent(path, eventType string) {
	d.mu.Lock()
	rec := d.registry[path]
	rpcID := ""
	if rec != nil {
		rec.live = false
		rpcID = rec.rpcID
	}
	d.mu.Unlock()
	if rpcID != "" {
		d.Emit(map[string]any{"type": eventType, "sessionId": rpcID})
	}
}

// EmitCloseSessionResponse emits an unmatched close_session response. A
// successful response also forgets the route; a negative response leaves it
// live so consumers can prove that success is required for lifecycle marking.
func (d *Daemon) EmitCloseSessionResponse(path string, success bool) {
	d.mu.Lock()
	rec := d.registry[path]
	rpcID := ""
	if rec != nil {
		rpcID = rec.rpcID
		if success {
			rec.live = false
		}
	}
	d.mu.Unlock()
	if rpcID != "" {
		d.Emit(map[string]any{"id": "external-close", "type": "response", "command": omorpc.CmdCloseSession, "sessionId": rpcID, "success": success})
	}
}

// WriteRaw frames raw bytes verbatim to every live connection: unterminated
// fragments, garbage lines, and CRLF endings all travel unmodified.
func (d *Daemon) WriteRaw(b []byte) {
	d.mu.Lock()
	conns := make([]net.Conn, 0, len(d.conns))
	for c := range d.conns {
		conns = append(conns, c)
	}
	d.mu.Unlock()
	d.writeMu.Lock()
	defer d.writeMu.Unlock()
	for _, c := range conns {
		_, _ = c.Write(b)
	}
}

// WriteRawThenDrop is WriteRaw followed by closing every live connection.
// The bytes are written (and queued in the socket) before the close, so the
// client observes them before the EOF: the deterministic
// response-before-exit race.
func (d *Daemon) WriteRawThenDrop(b []byte) {
	d.WriteRaw(b)
	d.DropConnections()
}

// ---- scripting knobs ----

func (d *Daemon) SetServerVersion(v string)  { d.mu.Lock(); d.serverVersion = v; d.mu.Unlock() }
func (d *Daemon) SetProtocolVersion(v int)   { d.mu.Lock(); d.protocolVersion = v; d.mu.Unlock() }
func (d *Daemon) SetCapabilities(c []string) { d.mu.Lock(); d.capabilities = c; d.mu.Unlock() }
func (d *Daemon) SetMode(m string)           { d.mu.Lock(); d.mode = m; d.mu.Unlock() }

// LoadSessionFile registers the durable identity and transcript from a real
// session file so a later open_session request resumes it as the provider
// would. Tests that need an intentionally incomplete daemon history should not
// call this method.
func (d *Daemon) LoadSessionFile(path string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()

	rec := &daemonSession{path: path}
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		var entry map[string]any
		if err := json.Unmarshal(scanner.Bytes(), &entry); err != nil {
			return err
		}
		typ, _ := entry["type"].(string)
		id, _ := entry["id"].(string)
		if typ == "session" {
			if rec.durableID == "" {
				rec.durableID = id
			}
			continue
		}
		if typ == "session_info" {
			if name, _ := entry["name"].(string); name != "" {
				rec.name = name
			}
		}
		if id != "" {
			rec.history = append(rec.history, entry)
			rec.leafID = id
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	if rec.durableID == "" {
		return fmt.Errorf("omorpctest: session file %s has no durable identity", path)
	}
	d.mu.Lock()
	d.registry[path] = rec
	d.mu.Unlock()
	return nil
}

// BlockHandler holds future requests of cmd at an explicit gate. The
// returned release function is idempotent and removes the gate.
func (d *Daemon) BlockHandler(cmd string) (release func()) {
	gate := make(chan struct{})
	var once sync.Once
	d.mu.Lock()
	d.handlerGate[cmd] = gate
	d.mu.Unlock()
	return func() {
		once.Do(func() {
			d.mu.Lock()
			delete(d.handlerGate, cmd)
			d.mu.Unlock()
			close(gate)
		})
	}
}

// BlockHandlerForPath holds future requests of cmd for one durable session
// path. Other sessions and commands continue normally. The returned release
// function is idempotent and removes the gate.
func (d *Daemon) BlockHandlerForPath(cmd, sessionPath string) (release func()) {
	gate := make(chan struct{})
	var once sync.Once
	d.mu.Lock()
	if d.handlerGateByPath[cmd] == nil {
		d.handlerGateByPath[cmd] = make(map[string]<-chan struct{})
	}
	d.handlerGateByPath[cmd][sessionPath] = gate
	d.mu.Unlock()
	return func() {
		once.Do(func() {
			d.mu.Lock()
			delete(d.handlerGateByPath[cmd], sessionPath)
			if len(d.handlerGateByPath[cmd]) == 0 {
				delete(d.handlerGateByPath, cmd)
			}
			d.mu.Unlock()
			close(gate)
		})
	}
}

// FailNext makes the NEXT request of cmd receive a success:false envelope
// carrying the stable error code.
func (d *Daemon) FailNext(cmd, code string) {
	d.mu.Lock()
	d.failNext[cmd] = code
	d.mu.Unlock()
}

// SetSessionMedia arms one fetchable inline media block for the session
// identified by its durable sessionFile path: get_media resolves
// (toolCallId, contentIndex) against armed blocks and answers media_not_found
// for any other coordinates, modeling the engine's durable-entry lookup.
func (d *Daemon) SetSessionMedia(sessionFile, toolCallID string, contentIndex int, content map[string]any) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.media[mediaRef{path: sessionFile, toolCallID: toolCallID, contentIndex: contentIndex}] = content
}

// EvictUsedSessionOnNextRoutingCommand silently forgets the next live route
// that has already handled a command. The triggering command receives
// unknown_session and the one-shot knob is consumed; no unload event is sent.
func (d *Daemon) EvictUsedSessionOnNextRoutingCommand() {
	d.mu.Lock()
	d.evictUsedSession = true
	d.mu.Unlock()
}

// FailOpenPath makes the next `times` open_session requests carrying
// exactly this sessionPath fail with the given stable code (typically
// session_path_in_use) before the path opens normally. The retried requests
// themselves are unchanged; only the daemon's answer differs.
func (d *Daemon) FailOpenPath(path, code string, times int) {
	if code == "" {
		code = omorpc.ErrCodeSessionPathInUse
	}
	d.mu.Lock()
	d.pathFailures[path] = openFailure{code: code, remaining: times}
	d.mu.Unlock()
}

// SetDefaultPromptScript configures the lifecycle used when a prompt has no
// per-session script. The shared test daemon remains unscripted by default;
// standalone fixtures can opt in without changing existing callers.
func (d *Daemon) SetDefaultPromptScript(events ...map[string]any) {
	d.mu.Lock()
	d.defaultPromptScript = append([]map[string]any(nil), events...)
	d.mu.Unlock()
}

// SetPromptScript arms ONE prompt's worth of unsolicited events for the
// session identified by its durable sessionFile path. Events are emitted,
// in order, after the prompt's accepted response; the session's routing id
// is injected into each event. One-shot: consumed by the next prompt.
func (d *Daemon) SetPromptScript(sessionFile string, events ...map[string]any) {
	d.mu.Lock()
	d.promptScripts[sessionFile] = events
	d.mu.Unlock()
}

// SetCompactScript is SetPromptScript for the compact command.
func (d *Daemon) SetCompactScript(sessionFile string, events ...map[string]any) {
	d.mu.Lock()
	d.compactScripts[sessionFile] = events
	d.mu.Unlock()
}

// BlockPromptBeforeApply holds one prompt after its route has been accepted
// but before it mutates durable history or writes a response. entered closes
// at that exact boundary; release is idempotent.
func (d *Daemon) BlockPromptBeforeApply(sessionFile string) (entered <-chan struct{}, release func()) {
	barrier := &promptApplyBarrier{entered: make(chan struct{}), release: make(chan struct{})}
	var once sync.Once
	d.mu.Lock()
	d.promptApplyBarriers[sessionFile] = barrier
	d.mu.Unlock()
	return barrier.entered, func() {
		once.Do(func() {
			d.mu.Lock()
			delete(d.promptApplyBarriers, sessionFile)
			d.mu.Unlock()
			close(barrier.release)
		})
	}
}

// HoldPrompt delays a prompt's scripted event stream AFTER the accepted
// response has been written, keeping the run observably active until the
// returned release function fires. Idempotent release.
func (d *Daemon) HoldPrompt(sessionFile string) (release func()) {
	hold := make(chan struct{})
	var once sync.Once
	d.mu.Lock()
	d.promptHolds[sessionFile] = hold
	d.mu.Unlock()
	return func() {
		once.Do(func() {
			d.mu.Lock()
			delete(d.promptHolds, sessionFile)
			d.mu.Unlock()
			close(hold)
		})
	}
}

// DropConnections closes every live connection but keeps listening: the
// client-side effect is a mid-request transport death.
func (d *Daemon) DropConnections() {
	d.mu.Lock()
	conns := make([]net.Conn, 0, len(d.conns))
	for c := range d.conns {
		conns = append(conns, c)
	}
	d.conns = map[net.Conn]struct{}{}
	d.mu.Unlock()
	for _, c := range conns {
		_ = c.Close()
	}
}

// SetRefuseMode makes the daemon "down": live connections are dropped and
// every new connection is accepted then immediately closed, so client
// reconnect attempts fail inside the handshake. Each such attempt counts as
// a refusal.
func (d *Daemon) SetRefuseMode(on bool) {
	d.mu.Lock()
	d.refuse = on
	d.mu.Unlock()
	if on {
		d.DropConnections()
	}
}

// ---- observations ----

// Handshakes counts get_protocol_info requests. ClientInfoCount,
// AwaitClientInfoCount, and SessionClientCapabilities expose the daemon-side
// client capability view that the set_client_info handshake feeds.
func (d *Daemon) Handshakes() int  { d.mu.Lock(); defer d.mu.Unlock(); return d.handshakes }
func (d *Daemon) Connections() int { d.mu.Lock(); defer d.mu.Unlock(); return d.connections }
func (d *Daemon) Refusals() int    { d.mu.Lock(); defer d.mu.Unlock(); return d.refusals }

// ClientInfoCount is the number of session-less set_client_info records
// received, across restarts.
func (d *Daemon) ClientInfoCount() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.clientInfos
}

// AwaitClientInfoCount waits on the record feed until at least n
// set_client_info records have arrived. It uses an event signal rather than
// polling or sleeps.
func (d *Daemon) AwaitClientInfoCount(n int, timeout time.Duration) bool {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for {
		if d.ClientInfoCount() >= n {
			return true
		}
		select {
		case <-d.clientInfoFeed:
		case <-deadline.C:
			return false
		}
	}
}

// SessionClientCapabilities returns the client capability list the engine
// would hand the session opened from sessionPath: the capabilities the
// opener connection last advertised through set_client_info, or nil when it
// never did.
func (d *Daemon) SessionClientCapabilities(sessionPath string) []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	rec := d.registry[sessionPath]
	if rec == nil {
		return nil
	}
	return append([]string(nil), rec.clientCaps...)
}

// stringList converts a decoded JSON array value to its string items.
func stringList(v any) []string {
	raw, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// OpenCount is the total number of open_session requests received, across
// restarts.
func (d *Daemon) OpenCount() int { d.mu.Lock(); defer d.mu.Unlock(); return d.opens }

// CloseCount is the number of close_session handlers that completed.
func (d *Daemon) CloseCount() int { d.mu.Lock(); defer d.mu.Unlock(); return d.closes }

// LiveSessions lists the durable sessionFile paths currently live.
func (d *Daemon) LiveSessions() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	paths := make([]string, 0, len(d.registry))
	for p, rec := range d.registry {
		if rec.live {
			paths = append(paths, p)
		}
	}
	return paths
}

// SessionSnapshot is the deterministic control-plane view used by isolated
// integration fixtures. It exposes only observed protocol identities/counts.
type SessionSnapshot struct {
	Path       string   `json:"path"`
	DurableID  string   `json:"durableId"`
	RoutingID  string   `json:"routingId"`
	CWD        string   `json:"cwd"`
	LeafID     string   `json:"leafId"`
	Live       bool     `json:"live"`
	OpenCount  int      `json:"openCount"`
	Prompts    []string `json:"prompts"`
	EntryCount int      `json:"entryCount"`
}

// SessionSnapshots returns every known durable session ordered by path.
func (d *Daemon) SessionSnapshots() []SessionSnapshot {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]SessionSnapshot, 0, len(d.registry))
	for _, rec := range d.registry {
		out = append(out, SessionSnapshot{
			Path: rec.path, DurableID: rec.durableID, RoutingID: rec.rpcID, CWD: rec.cwd,
			LeafID: rec.leafID, Live: rec.live, OpenCount: rec.opens,
			Prompts: append([]string(nil), rec.prompts...), EntryCount: len(rec.history),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

// AppendHistory adds a durable entry through the same mock persistence path
// used by accepted prompts.
func (d *Daemon) AppendHistory(path, role, content string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	rec := d.registry[path]
	if rec == nil {
		return false
	}
	d.appendHistoryEntryLocked(rec, map[string]any{"role": role, "content": content})
	return true
}

// RequestCountForPath counts commands targeting one durable path, including
// requests addressed by historical routing ids after a later resume open.
func (d *Daemon) RequestCountForPath(cmd, path string) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.requestCountForPathLocked(cmd, path)
}

func (d *Daemon) requestCountForPathLocked(cmd, path string) int {
	count := 0
	for _, request := range d.requests {
		if command, _ := request["type"].(string); command != cmd {
			continue
		}
		if sessionPath, _ := request["sessionPath"].(string); sessionPath == path {
			count++
			continue
		}
		sid, _ := request["sessionId"].(string)
		if sid == "" {
			continue
		}
		if d.rpcPaths[sid] == path {
			count++
			continue
		}
		if rec := d.sessionByRPC(sid); rec != nil && rec.path == path {
			count++
		}
	}
	return count
}

// AwaitRequestCountForPath waits on the request feed until a command targeting
// path reaches n. It uses an event signal rather than polling or sleeps.
func (d *Daemon) AwaitRequestCountForPath(cmd, path string, n int, timeout time.Duration) bool {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for {
		if d.RequestCountForPath(cmd, path) >= n {
			return true
		}
		select {
		case <-d.requestFeed:
		case <-deadline.C:
			return false
		}
	}
}

// AwaitSessionEntryCount waits until path has at least n durable entries. It
// subscribes to the append signal rather than polling or relying on elapsed time.
func (d *Daemon) AwaitSessionEntryCount(path string, n int, timeout time.Duration) bool {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for {
		d.mu.Lock()
		rec := d.registry[path]
		reached := rec != nil && len(rec.history) >= n
		d.mu.Unlock()
		if reached {
			return true
		}
		select {
		case <-d.historyFeed:
		case <-deadline.C:
			return false
		}
	}
}

// Requests snapshots every received request, oldest first.
func (d *Daemon) Requests() []map[string]any {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]map[string]any, len(d.requests))
	copy(out, d.requests)
	return out
}

// RequestCount counts received requests of the given command, across
// restarts.
func (d *Daemon) RequestCount(cmd string) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	n := 0
	for _, r := range d.requests {
		if t, _ := r["type"].(string); t == cmd {
			n++
		}
	}
	return n
}

// LastRequest returns the most recent request of the given command, or nil.
func (d *Daemon) LastRequest(cmd string) map[string]any {
	d.mu.Lock()
	defer d.mu.Unlock()
	for i := len(d.requests) - 1; i >= 0; i-- {
		if t, _ := d.requests[i]["type"].(string); t == cmd {
			return d.requests[i]
		}
	}
	return nil
}

// AwaitRequestCount reports whether at least n requests of cmd have been
// received within the timeout.
func (d *Daemon) AwaitRequestCount(cmd string, n int, timeout time.Duration) bool {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for {
		if d.RequestCount(cmd) >= n {
			return true
		}
		select {
		case <-d.requestFeed:
		case <-deadline.C:
			return false
		}
	}
}

// AwaitCloseCount reports whether at least n close_session handlers have
// completed within the timeout.
func (d *Daemon) AwaitCloseCount(n int, timeout time.Duration) bool {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for {
		if d.CloseCount() >= n {
			return true
		}
		select {
		case <-d.closeFeed:
		case <-deadline.C:
			return false
		}
	}
}

// AwaitOpen reports whether an open_session has been received within the
// timeout, returning its sessionPath ("" for a fresh open) and whether the
// open was a resume.
func (d *Daemon) AwaitOpen(timeout time.Duration) (sessionPath string, resumed bool, ok bool) {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for {
		if r := d.LastRequest(omorpc.CmdOpenSession); r != nil {
			p, _ := r["sessionPath"].(string)
			return p, p != "", true
		}
		select {
		case <-d.requestFeed:
		case <-deadline.C:
			return "", false, false
		}
	}
}

func (d *Daemon) notify(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}
