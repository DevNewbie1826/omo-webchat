package omorpc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

var (
	// ErrDisconnected is the transport-level failure: the socket died (daemon
	// restart, mid-request disconnect) or every reconnect attempt within the
	// configured budget was exhausted. All pending requests fail with an error
	// matching errors.Is(err, ErrDisconnected); reconnect failures wrap it.
	ErrDisconnected = errors.New("omorpc: transport disconnected")

	// ErrWrittenUnanswered means the complete request frame was written, but
	// the caller's response budget expired before a correlated response arrived.
	// Delivery is uncertain; unlike ErrDisconnected, this does not invalidate
	// the connection epoch.
	ErrWrittenUnanswered = errors.New("omorpc: request written but unanswered")

	// ErrEpochMismatch means an expected-token call was rejected before write
	// because its concrete connection epoch was no longer current.
	ErrEpochMismatch = fmt.Errorf("%w: expected connection epoch is not current", ErrDisconnected)
)

type pendingRequest struct {
	command string
	result  chan callResult
}

type callResult struct {
	response *Response
	epoch    EpochToken
	err      error
}

// EpochToken identifies one concrete transport connection epoch. Its value is
// opaque but comparable, so consumers can bind state to the exact epoch that
// settled an RPC response.
type EpochToken struct {
	epoch *connectionEpoch
}

type connectionEpoch struct {
	number     uint64
	conn       net.Conn
	events     *eventStream
	negotiated bool
	previous   *connectionEpoch
}

type connectFlight struct {
	done   chan struct{}
	ctx    context.Context
	cancel context.CancelFunc
	epoch  *connectionEpoch
	err    error
}

// eventStream is a hard-bounded queue. When full, enqueue drops the oldest
// unread event and increments the client-visible overflow counter. Socket
// reads and correlated responses therefore remain live under a stalled
// subscriber.
type eventStream struct {
	out     chan *Event
	dropped *atomic.Uint64

	mu     sync.Mutex
	closed bool
}

func newEventStream(buffer int, dropped *atomic.Uint64) *eventStream {
	return &eventStream{out: make(chan *Event, buffer), dropped: dropped}
}

func (s *eventStream) enqueue(ev *Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	select {
	case s.out <- ev:
		return
	default:
	}
	select {
	case <-s.out:
		s.dropped.Add(1)
	default:
	}
	s.out <- ev
}

func (s *eventStream) close() {
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		close(s.out)
	}
	s.mu.Unlock()
}

// Client is one multiplexed connection to the omo agent's local RPC
// endpoint.
type Client struct {
	socketPath string
	cfg        Config

	mu         sync.Mutex
	writeGate  chan struct{}
	closed     bool
	lifecycle  context.Context
	cancel     context.CancelFunc
	epoch      uint64
	current    *connectionEpoch
	connecting *connectFlight
	pending    map[string]pendingRequest
	info       *ProtocolInfo

	nextID  atomic.Uint64
	dropped atomic.Uint64
	wg      sync.WaitGroup

	// epochChangeMu guards epochChange only; notifications fire without the
	// client lock held so observers can never deadlock against the client.
	epochChangeMu sync.Mutex
	epochChange   func(prev, next EpochToken)
}

// Dial connects and completes get_protocol_info before returning.
func Dial(ctx context.Context, socketPath string) (*Client, error) {
	return DialWithConfig(ctx, socketPath, Config{})
}

// DialWithConfig is Dial with explicit tuning.
func DialWithConfig(ctx context.Context, socketPath string, cfg Config) (*Client, error) {
	cfg = normalizeConfig(cfg)
	lifecycle, cancel := context.WithCancel(context.Background())
	c := &Client{
		socketPath:  socketPath,
		cfg:         cfg,
		pending:     make(map[string]pendingRequest),
		lifecycle:   lifecycle,
		cancel:      cancel,
		writeGate:   make(chan struct{}, 1),
		epochChange: cfg.OnEpochChange,
	}
	c.writeGate <- struct{}{}
	ep, err := c.establish(ctx, nil)
	if err != nil {
		_ = c.Close()
		return nil, err
	}
	if err := c.negotiate(ctx, ep); err != nil {
		c.invalidate(ep, err)
		_ = c.Close()
		return nil, err
	}
	return c, nil
}

// SocketPath returns the endpoint path this client was dialed with.
func (c *Client) SocketPath() string {
	return c.socketPath
}

func (c *Client) readLoop(ep *connectionEpoch) {
	decoder := NewDecoderWithLimit(ep.conn, c.cfg.MaxLineBytes)
	for {
		in, err := decoder.decode(true)
		if err != nil {
			var oversized *oversizedHistoryError
			if errors.As(err, &oversized) && c.settleOversizedHistory(ep, oversized) {
				continue
			}
			if errors.Is(err, io.EOF) {
				c.invalidate(ep, errors.New("peer closed the socket"))
			} else {
				c.invalidate(ep, err)
			}
			return
		}
		if in.Response != nil {
			c.settleResponse(ep, in.Response)
			continue
		}
		if in.Event != nil {
			ep.events.enqueue(in.Event)
		}
	}
}

func (c *Client) settleResponse(ep *connectionEpoch, resp *Response) {
	c.mu.Lock()
	if c.current != ep {
		c.mu.Unlock()
		return
	}
	pending, ok := c.pending[resp.ID]
	if ok && pending.command == resp.Command {
		delete(c.pending, resp.ID)
	} else {
		ok = false
	}
	c.mu.Unlock()
	if ok {
		pending.result <- callResult{response: resp, epoch: EpochToken{epoch: ep}, err: resp.Err()}
		return
	}
	// A response whose caller has canceled is unsolicited from this point
	// onward and follows the same forward-compatible event path.
	ep.events.enqueue(&Event{Type: "response", SessionID: resp.SessionID, Raw: resp.Raw})
}

func (c *Client) invalidate(ep *connectionEpoch, cause error) {
	c.mu.Lock()
	if c.current != ep {
		c.mu.Unlock()
		return
	}
	c.current = nil
	c.info = nil
	c.epoch++
	pending := c.pending
	c.pending = make(map[string]pendingRequest)
	c.mu.Unlock()

	_ = ep.conn.Close()
	ep.events.close()
	err := disconnectedError(ep, cause)
	for _, request := range pending {
		request.result <- callResult{err: err}
	}
	c.notifyEpochChange(EpochToken{epoch: ep}, EpochToken{})
}

// SetEpochChangeObserver installs fn as the epoch-transition callback,
// replacing any Config.OnEpochChange or previously installed observer. It
// exists because the orchestration layer that owns reconnect policy is
// typically constructed after the client has dialed. fn semantics match
// Config.OnEpochChange; a nil fn disables notification.
func (c *Client) SetEpochChangeObserver(fn func(prev, next EpochToken)) {
	c.epochChangeMu.Lock()
	c.epochChange = fn
	c.epochChangeMu.Unlock()
}

func (c *Client) notifyEpochChange(prev, next EpochToken) {
	c.epochChangeMu.Lock()
	fn := c.epochChange
	c.epochChangeMu.Unlock()
	if fn != nil {
		fn(prev, next)
	}
}

// EnsureConnected proactively re-establishes the transport when no negotiated
// epoch is current, reusing the configured reconnect budget and single-flight
// semantics; concurrent triggers share one dial flight.
func (c *Client) EnsureConnected(ctx context.Context) error {
	_, err := c.connection(ctx)
	return err
}

// FenceEpoch retires exactly token's transport without closing the reusable
// client. A stale token is harmless. Callers can then require a negotiated
// replacement with EnsureConnectedAfter.
func (c *Client) FenceEpoch(token EpochToken) {
	if token.epoch != nil {
		c.invalidate(token.epoch, errors.New("connection epoch fenced for engine replacement"))
	}
}

// FenceConnectionGeneration retires the current transport and supersedes any
// reconnect flight that began before retirement completed. The detached flight
// cannot publish a later dial, so EnsureConnectedAfter starts a fresh bounded
// flight with an unused endpoint-restore hook.
func (c *Client) FenceConnectionGeneration() EpochToken {
	cause := errors.New("connection generation fenced for engine replacement")
	c.mu.Lock()
	flight := c.connecting
	if flight != nil {
		c.connecting = nil
		flight.cancel()
	}
	ep := c.current
	var pending map[string]pendingRequest
	if ep != nil {
		c.current = nil
		c.info = nil
		c.epoch++
		pending = c.pending
		c.pending = make(map[string]pendingRequest)
	}
	c.mu.Unlock()

	if ep == nil {
		return EpochToken{}
	}
	_ = ep.conn.Close()
	ep.events.close()
	err := disconnectedError(ep, cause)
	for _, request := range pending {
		request.result <- callResult{err: err}
	}
	token := EpochToken{epoch: ep}
	c.notifyEpochChange(token, EpochToken{})
	return token
}

// EnsureConnectedAfter requires a live negotiated epoch other than retired.
// Reconnection remains bounded by the client's configured retry budget and
// the caller's context.
func (c *Client) EnsureConnectedAfter(ctx context.Context, retired EpochToken) error {
	c.mu.Lock()
	flight := c.connecting
	c.mu.Unlock()
	var ep *connectionEpoch
	var err error
	if flight != nil {
		select {
		case <-flight.done:
			ep, err = flight.epoch, flight.err
		case <-ctx.Done():
			return ctx.Err()
		}
	} else {
		ep, err = c.connection(ctx)
	}
	if err != nil {
		return err
	}
	c.mu.Lock()
	valid := ep != nil && ep != retired.epoch && c.current == ep && ep.negotiated && c.info != nil
	c.mu.Unlock()
	if !valid {
		return ErrDisconnected
	}
	return nil
}

func (c *Client) connection(ctx context.Context) (*connectionEpoch, error) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil, ErrDisconnected
	}
	if c.connecting != nil {
		flight := c.connecting
		c.mu.Unlock()
		select {
		case <-flight.done:
			return flight.epoch, flight.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if c.current != nil {
		ep := c.current
		c.mu.Unlock()
		return ep, nil
	}
	// Transport loss already retired the epoch inside invalidate. Do not
	// start a dial flight: a fresh socket would not restore the caller's
	// attachment, and every later call must surface ErrDisconnected.
	if c.cfg.NoReconnect {
		c.mu.Unlock()
		return nil, ErrDisconnected
	}
	flightCtx, cancelFlight := context.WithCancel(c.lifecycle)
	flight := &connectFlight{done: make(chan struct{}), ctx: flightCtx, cancel: cancelFlight}
	c.connecting = flight
	c.wg.Add(1)
	c.mu.Unlock()

	go func() {
		defer c.wg.Done()
		c.finishReconnect(flight)
	}()
	select {
	case <-flight.done:
		return flight.epoch, flight.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (c *Client) finishReconnect(flight *connectFlight) {
	defer flight.cancel()
	flight.epoch, flight.err = c.reconnect(flight.ctx, flight)
	c.mu.Lock()
	if c.connecting == flight {
		c.connecting = nil
	}
	close(flight.done)
	c.mu.Unlock()
}

func (c *Client) reconnect(ctx context.Context, flight *connectFlight) (*connectionEpoch, error) {
	backoff := c.cfg.ReconnectInitial
	var lastErr error
	hookRan := false
	for attempt := 0; attempt < c.cfg.ReconnectMaxAttempts; attempt++ {
		if attempt > 0 {
			timer := time.NewTimer(backoff)
			select {
			case <-timer.C:
			case <-ctx.Done():
				timer.Stop()
				return nil, ctx.Err()
			}
			backoff *= 2
			if backoff > c.cfg.ReconnectMax {
				backoff = c.cfg.ReconnectMax
			}
		}
		c.mu.Lock()
		closed := c.closed
		c.mu.Unlock()
		if closed {
			return nil, ErrDisconnected
		}
		ep, err := c.establish(ctx, flight)
		if err == nil {
			err = c.negotiate(ctx, ep)
		}
		if err == nil {
			return ep, nil
		}
		lastErr = err
		if ep != nil {
			c.invalidate(ep, err)
		}
		if !hookRan && c.cfg.OnDialNotExist != nil && isDialAbsentError(err) {
			hookRan = true
			c.runDialNotExistHook(ctx)
		}
	}
	return nil, fmt.Errorf("%w: reconnect exhausted after %d attempts: %v", ErrDisconnected, c.cfg.ReconnectMaxAttempts, lastErr)
}

// runDialNotExistHook invokes the embedder's endpoint-restore hook. A hook
// failure or panic is swallowed: the dial budget alone decides the flight's
// outcome, and the next attempt reports the ordinary reconnect error.
func (c *Client) runDialNotExistHook(ctx context.Context) {
	defer func() { _ = recover() }()
	_ = c.cfg.OnDialNotExist(ctx)
}

// Call sends a two-way request and waits for its correlated response.
func (c *Client) Call(ctx context.Context, cmd Command) (*Response, error) {
	resp, _, err := c.CallInEpoch(ctx, cmd)
	return resp, err
}

// CallInEpoch is Call plus the exact connection epoch that settled the
// correlated response, including a validated oversized history response whose
// body was discarded (nil Response and ErrFrameTooLarge). The zero token is
// returned when no response settled.
func (c *Client) CallInEpoch(ctx context.Context, cmd Command) (*Response, EpochToken, error) {
	ep, err := c.connection(ctx)
	if err != nil {
		return nil, EpochToken{}, err
	}
	return c.callOnEpochInEpoch(ctx, ep, cmd)
}

// CallInEpochToken sends a request only when expected still identifies the
// current concrete connection. It never reconnects or selects a newer epoch.
func (c *Client) CallInEpochToken(ctx context.Context, expected EpochToken, cmd Command) (*Response, EpochToken, error) {
	if expected.epoch == nil {
		return nil, EpochToken{}, ErrEpochMismatch
	}
	return c.callOnEpochInEpochWithUnavailable(ctx, expected.epoch, cmd, ErrEpochMismatch)
}

// CallRetained sends a two-way request while retaining completion ownership
// after the caller stops waiting. complete runs exactly once: immediately for
// a request that could not be written, or when the correlated response or
// connection-epoch death settles a written request.
func (c *Client) CallRetained(ctx context.Context, cmd Command, complete func(*Response, EpochToken, error)) (*Response, error) {
	ep, err := c.connection(ctx)
	if err != nil {
		complete(nil, EpochToken{}, err)
		return nil, err
	}
	return c.callRetainedOnEpoch(ctx, ep, cmd, complete, ErrDisconnected)
}

// CallRetainedInEpoch is CallRetained bound to expected. It rejects before
// write rather than reconnecting or selecting a newer connection epoch.
func (c *Client) CallRetainedInEpoch(ctx context.Context, expected EpochToken, cmd Command, complete func(*Response, EpochToken, error)) (*Response, error) {
	if expected.epoch == nil {
		complete(nil, EpochToken{}, ErrEpochMismatch)
		return nil, ErrEpochMismatch
	}
	return c.callRetainedOnEpoch(ctx, expected.epoch, cmd, complete, ErrEpochMismatch)
}

func (c *Client) callRetainedOnEpoch(ctx context.Context, ep *connectionEpoch, cmd Command, complete func(*Response, EpochToken, error), unavailable error) (*Response, error) {
	id := "omo_go_" + strconv.FormatUint(c.nextID.Add(1), 10)
	frame, err := EncodeRequest(id, cmd)
	if err != nil {
		complete(nil, EpochToken{}, err)
		return nil, err
	}
	result := make(chan callResult, 1)

	c.mu.Lock()
	if c.closed || c.current != ep {
		c.mu.Unlock()
		complete(nil, EpochToken{}, unavailable)
		return nil, unavailable
	}
	c.pending[id] = pendingRequest{command: cmd.commandName(), result: result}
	c.mu.Unlock()

	if transportFailure, writeErr := c.writeFrame(ctx, ep, frame); writeErr != nil {
		c.removePending(id, result)
		if transportFailure {
			c.invalidate(ep, writeErr)
			err = disconnectedError(ep, writeErr)
		} else {
			err = writeErr
		}
		complete(nil, EpochToken{}, err)
		return nil, err
	}

	completed := make(chan callResult, 1)
	go func() {
		got := <-result
		complete(got.response, got.epoch, got.err)
		completed <- got
	}()
	select {
	case got := <-completed:
		return got.response, got.err
	case <-ctx.Done():
		// A pending correlation proves no response or epoch death has claimed
		// completion yet. Leave it registered for the callback.
		c.mu.Lock()
		pending, stillPending := c.pending[id]
		stillPending = stillPending && pending.result == result
		c.mu.Unlock()
		if stillPending {
			return nil, writtenUnansweredError(ctx.Err())
		}
		got := <-completed
		return got.response, got.err
	}
}

// CallDetached sends a request and transfers completion ownership to complete.
// Once the frame is written, caller-context cancellation does not remove the
// correlation: complete runs when a response arrives or the epoch dies.
func (c *Client) CallDetached(ctx context.Context, cmd Command, complete func(*Response, EpochToken, error)) error {
	ep, err := c.connection(ctx)
	if err != nil {
		return err
	}
	id := "omo_go_" + strconv.FormatUint(c.nextID.Add(1), 10)
	frame, err := EncodeRequest(id, cmd)
	if err != nil {
		return err
	}
	result := make(chan callResult, 1)

	c.mu.Lock()
	if c.closed || c.current != ep {
		c.mu.Unlock()
		return ErrDisconnected
	}
	c.pending[id] = pendingRequest{command: cmd.commandName(), result: result}
	c.mu.Unlock()

	if transportFailure, err := c.writeFrame(ctx, ep, frame); err != nil {
		c.removePending(id, result)
		if transportFailure {
			c.invalidate(ep, err)
			return disconnectedError(ep, err)
		}
		return err
	}
	go func() {
		got := <-result
		complete(got.response, got.epoch, got.err)
	}()
	return nil
}

func (c *Client) callOnEpoch(ctx context.Context, ep *connectionEpoch, cmd Command) (*Response, error) {
	resp, _, err := c.callOnEpochInEpoch(ctx, ep, cmd)
	return resp, err
}

func (c *Client) callOnEpochInEpoch(ctx context.Context, ep *connectionEpoch, cmd Command) (*Response, EpochToken, error) {
	return c.callOnEpochInEpochWithUnavailable(ctx, ep, cmd, ErrDisconnected)
}

func (c *Client) callOnEpochInEpochWithUnavailable(ctx context.Context, ep *connectionEpoch, cmd Command, unavailable error) (*Response, EpochToken, error) {
	id := "omo_go_" + strconv.FormatUint(c.nextID.Add(1), 10)
	frame, err := EncodeRequest(id, cmd)
	if err != nil {
		return nil, EpochToken{}, err
	}
	result := make(chan callResult, 1)

	c.mu.Lock()
	if c.closed || c.current != ep {
		c.mu.Unlock()
		return nil, EpochToken{}, unavailable
	}
	c.pending[id] = pendingRequest{command: cmd.commandName(), result: result}
	c.mu.Unlock()

	if transportFailure, err := c.writeFrame(ctx, ep, frame); err != nil {
		c.removePending(id, result)
		if transportFailure {
			// A transport-budget timeout or failed write may be partial, so
			// reconnect before the next call.
			c.invalidate(ep, err)
			return nil, EpochToken{}, disconnectedError(ep, err)
		}
		return nil, EpochToken{}, err
	}

	select {
	case got := <-result:
		return got.response, got.epoch, got.err
	case <-ctx.Done():
		// Whichever side removes the correlation owns completion. If a response
		// or disconnect won the race, consume that result instead of masking it
		// as caller-budget expiry.
		if c.removePending(id, result) {
			return nil, EpochToken{}, writtenUnansweredError(ctx.Err())
		}
		got := <-result
		return got.response, got.epoch, got.err
	}
}

func (c *Client) removePending(id string, result chan callResult) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if pending, ok := c.pending[id]; ok && pending.result == result {
		delete(c.pending, id)
		return true
	}
	return false
}

// writeFrame reports whether an error belongs to the transport. The caller
// context governs admission to the write, but cannot interrupt an in-progress
// frame: once writing starts, only the transport-owned WriteTimeout applies.
// Any partial or failed write is epoch-fatal because a newline-JSON stream
// cannot safely append another frame after an incomplete one.
func (c *Client) writeFrame(ctx context.Context, ep *connectionEpoch, frame []byte) (bool, error) {
	select {
	case <-c.writeGate:
	case <-ctx.Done():
		return false, ctx.Err()
	}
	defer func() { c.writeGate <- struct{}{} }()

	// The gate and cancellation can become ready together. Recheck before
	// touching the transport so a request canceled before its write stays local.
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if err := ep.conn.SetWriteDeadline(time.Now().Add(c.cfg.WriteTimeout)); err != nil {
		return true, err
	}
	written, err := ep.conn.Write(frame)
	_ = ep.conn.SetWriteDeadline(time.Time{})
	if err != nil {
		return true, err
	}
	if written != len(frame) {
		return true, io.ErrShortWrite
	}
	return false, nil
}

func writtenUnansweredError(cause error) error {
	return fmt.Errorf("%w: %w", ErrWrittenUnanswered, cause)
}

func disconnectedError(ep *connectionEpoch, cause error) error {
	return fmt.Errorf("%w: epoch %d: %v", ErrDisconnected, ep.number, cause)
}

// Notify writes a one-way notification without injecting a correlation id
// and without waiting for a response.
func (c *Client) Notify(ctx context.Context, notification Notification) error {
	ep, err := c.connection(ctx)
	if err != nil {
		return err
	}
	frame, err := EncodeNotification(notification)
	if err != nil {
		return err
	}
	if transportFailure, err := c.writeFrame(ctx, ep, frame); err != nil {
		if transportFailure {
			c.invalidate(ep, err)
			return disconnectedError(ep, err)
		}
		return err
	}
	return nil
}

// DroppedEvents returns the number of events discarded by the drop-oldest
// overflow policy across all connection epochs, plus unsolicited validated
// oversized history responses (including late and duplicate replies).
func (c *Client) DroppedEvents() uint64 { return c.dropped.Load() }

// Events returns the stream for the current connection epoch.
func (c *Client) Events() <-chan *Event {
	_, events := c.CurrentEpoch()
	return events
}

// CurrentEpoch atomically snapshots the current epoch and its event stream.
func (c *Client) CurrentEpoch() (EpochToken, <-chan *Event) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.current != nil {
		return EpochToken{epoch: c.current}, c.current.events.out
	}
	closed := make(chan *Event)
	close(closed)
	return EpochToken{}, closed
}

// EventsInEpoch returns the event stream owned by token. A zero token yields
// an already-closed stream.
func (c *Client) EventsInEpoch(token EpochToken) <-chan *Event {
	if token.epoch != nil {
		return token.epoch.events.out
	}
	closed := make(chan *Event)
	close(closed)
	return closed
}

// EpochCurrent reports whether token still identifies the live connection.
func (c *Client) EpochCurrent(token EpochToken) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return token.epoch != nil && c.current == token.epoch
}

// ProtocolInfo returns a copy of the negotiated handshake payload.
func (c *Client) ProtocolInfo() *ProtocolInfo {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.info == nil {
		return nil
	}
	info := *c.info
	info.Capabilities = append([]string(nil), c.info.Capabilities...)
	return &info
}

// ServerVersion is the negotiated daemon version.
func (c *Client) ServerVersion() string {
	info := c.ProtocolInfo()
	if info == nil {
		return ""
	}
	return info.ServerVersion
}

// GetMedia fetches the inline media block an image_ref placeholder stands in
// for: the placeholder's ref (toolCallId plus contentIndex) addresses the
// block, and the reply carries the original image content. Coordinates that
// do not resolve to a block fail with a *StableError whose code is
// ErrCodeMediaNotFound.
func (c *Client) GetMedia(ctx context.Context, sessionID, toolCallID string, contentIndex int) (*GetMediaData, error) {
	resp, err := c.Call(ctx, GetMedia{SessionID: sessionID, ToolCallID: toolCallID, ContentIndex: contentIndex})
	if err != nil {
		return nil, err
	}
	if err := resp.Err(); err != nil {
		return nil, err
	}
	var data GetMediaData
	if err := json.Unmarshal(resp.Data, &data); err != nil {
		return nil, fmt.Errorf("omorpc: decode get_media data: %w", err)
	}
	return &data, nil
}

// Close releases the socket, goroutines, pending calls, and event stream.
func (c *Client) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	cancel := c.cancel
	ep := c.current
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if ep != nil {
		c.invalidate(ep, errors.New("client closed"))
	}
	c.wg.Wait()
	return nil
}
