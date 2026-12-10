// Package privproto is the wire contract between the omo-webchat server and
// the root supervisor (cmd/omo-webchat-supervisor): newline-delimited JSON
// requests {id, op, args} answered by {id, ok, result|error}, plus pushed
// events {event, data} for connections that subscribed.
package privproto

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
)

// MaxFrameBytes bounds one request or response line. The largest legitimate
// payload is a base64 zip upload (10 MiB) or a read-file-as result.
const MaxFrameBytes = 32 << 20

// MaxTimeoutMs caps the caller-supplied request deadline (30 minutes).
const MaxTimeoutMs = 30 * 60 * 1000

// DefaultTimeoutMs applies when a request carries no timeoutMs.
const DefaultTimeoutMs = 30 * 1000

// Op names one allowlisted supervisor operation.
type Op string

const (
	OpPing              Op = "ping"
	OpSubscribe         Op = "subscribe"
	OpEnsureGroup       Op = "ensure-group"
	OpDeleteGroup       Op = "delete-group"
	OpEnsureUser        Op = "ensure-user"
	OpLockUser          Op = "lock-user"
	OpUnlockUser        Op = "unlock-user"
	OpDeleteUser        Op = "delete-user"
	OpSetGroupMembers   Op = "set-group-members"
	OpApplyACL          Op = "apply-acl"
	OpProbeACL          Op = "probe-acl"
	OpSpawnEngine       Op = "spawn-engine"
	OpStopEngine        Op = "stop-engine"
	OpRestartEngine     Op = "restart-engine"
	OpConnectEngine     Op = "connect-engine"
	OpKillUserProcesses Op = "kill-user-processes"
	OpCopyFileAs        Op = "copy-file-as"
	OpWriteFileAs       Op = "write-file-as"
	OpReadFileAs        Op = "read-file-as"
	OpListDirAs         Op = "list-dir-as"
	OpMkdirAs           Op = "mkdir-as"
	OpRemoveAs          Op = "remove-as"
	OpExtractZipAs      Op = "extract-zip-as"
	OpCloneAs           Op = "clone-as"
	OpCloneProjectAs    Op = "clone-project-as"
)

var knownOps = map[Op]struct{}{
	OpPing: {}, OpSubscribe: {}, OpEnsureGroup: {}, OpDeleteGroup: {}, OpEnsureUser: {}, OpLockUser: {},
	OpUnlockUser: {}, OpDeleteUser: {}, OpSetGroupMembers: {}, OpApplyACL: {}, OpProbeACL: {},
	OpSpawnEngine: {}, OpStopEngine: {}, OpRestartEngine: {}, OpConnectEngine: {},
	OpKillUserProcesses: {}, OpCopyFileAs: {}, OpWriteFileAs: {}, OpReadFileAs: {},
	OpListDirAs: {}, OpMkdirAs: {}, OpRemoveAs: {}, OpExtractZipAs: {}, OpCloneAs: {},
	OpCloneProjectAs: {},
}

// Known reports whether op is on the allowlist.
func (op Op) Known() bool {
	_, ok := knownOps[op]
	return ok
}

var (
	// ErrMalformed marks a frame that is not a valid request envelope.
	ErrMalformed = errors.New("privproto: malformed frame")
	// ErrRejected marks a well-formed request whose arguments violate the
	// contract; nothing was executed.
	ErrRejected = errors.New("privproto: rejected")
)

// ErrorCode classifies a failed response for the client.
type ErrorCode string

const (
	CodeMalformed ErrorCode = "malformed"
	CodeRejected  ErrorCode = "rejected"
	CodeFailed    ErrorCode = "failed"
)

// Request is one client frame.
type Request struct {
	ID        string          `json:"id"`
	Op        Op              `json:"op"`
	Args      json.RawMessage `json:"args"`
	TimeoutMs int64           `json:"timeoutMs,omitempty"`
}

// Response answers exactly one Request by ID.
type Response struct {
	ID     string          `json:"id"`
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *Error          `json:"error,omitempty"`
}

// Error is the failure payload of a Response.
type Error struct {
	Code    ErrorCode `json:"code"`
	Message string    `json:"message"`
}

// Event is pushed to connections that sent OpSubscribe.
type Event struct {
	Event string          `json:"event"`
	Data  json.RawMessage `json:"data"`
}

// EventEngineExited is emitted exactly once per reaped engine child.
const EventEngineExited = "engine.exited"

// EngineExited is the data of EventEngineExited.
type EngineExited struct {
	EngineID string     `json:"engineId"`
	Username string     `json:"username"`
	Status   ExitStatus `json:"status"`
}

// ExitStatus is the wait status of a reaped child: Code is -1 when a signal
// terminated it.
type ExitStatus struct {
	Code   int    `json:"code"`
	Signal string `json:"signal,omitempty"`
}

// NewEvent marshals data into an Event frame.
func NewEvent(name string, data any) (Event, error) {
	encoded, err := json.Marshal(data)
	if err != nil {
		return Event{}, fmt.Errorf("privproto: encode event %s: %w", name, err)
	}
	return Event{Event: name, Data: encoded}, nil
}

var requestIDPattern = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,64}$`)

// ParseRequest strictly decodes one frame: unknown fields, trailing data, a
// missing or non-object args, an unknown op, or an out-of-range timeout are
// ErrMalformed.
func ParseRequest(line []byte) (Request, error) {
	var req Request
	if err := decodeStrict(line, &req); err != nil {
		return Request{}, fmt.Errorf("%w: %v", ErrMalformed, err)
	}
	switch {
	case !requestIDPattern.MatchString(req.ID):
		return Request{}, fmt.Errorf("%w: invalid id", ErrMalformed)
	case !req.Op.Known():
		return Request{}, fmt.Errorf("%w: unknown op %q", ErrMalformed, req.Op)
	case len(bytes.TrimSpace(req.Args)) == 0 || bytes.TrimSpace(req.Args)[0] != '{':
		return Request{}, fmt.Errorf("%w: args must be an object", ErrMalformed)
	case req.TimeoutMs < 0 || req.TimeoutMs > MaxTimeoutMs:
		return Request{}, fmt.Errorf("%w: timeoutMs out of range", ErrMalformed)
	}
	return req, nil
}

// Validator is implemented by every argument type.
type Validator interface {
	Validate() error
}

// DecodeArgs strictly decodes raw into T and validates it. Every failure is
// ErrRejected.
func DecodeArgs[T Validator](raw json.RawMessage) (T, error) {
	var args T
	if err := decodeStrict(raw, &args); err != nil {
		return args, fmt.Errorf("%w: %v", ErrRejected, err)
	}
	if err := args.Validate(); err != nil {
		return args, fmt.Errorf("%w: %v", ErrRejected, err)
	}
	return args, nil
}

func decodeStrict(data []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return errors.New("trailing data after JSON value")
	}
	return nil
}
