package privhelper

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync"

	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

type Call struct {
	Op   privproto.Op
	Args json.RawMessage
}

type Fake struct {
	mu       sync.Mutex
	calls    []Call
	failures map[privproto.Op]error
	results  map[privproto.Op]json.RawMessage
	events   chan privproto.Event
	closed   bool
	connect  func(context.Context, privproto.EngineArgs) (*os.File, error)
}

var _ Client = (*Fake)(nil)

func NewFake() *Fake {
	return &Fake{
		failures: make(map[privproto.Op]error),
		results:  make(map[privproto.Op]json.RawMessage),
		events:   make(chan privproto.Event, 64),
	}
}

func (f *Fake) Calls() []Call {
	f.mu.Lock()
	defer f.mu.Unlock()
	calls := append([]Call(nil), f.calls...)
	for i := range calls {
		calls[i].Args = bytes.Clone(calls[i].Args)
	}
	return calls
}

func (f *Fake) Fail(op privproto.Op, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err == nil {
		delete(f.failures, op)
		return
	}
	f.failures[op] = err
}

func (f *Fake) SetResult(op privproto.Op, result any) error {
	encoded, err := json.Marshal(result)
	if err != nil {
		return fmt.Errorf("privhelper fake: encode %s result: %w", op, err)
	}
	f.mu.Lock()
	f.results[op] = encoded
	f.mu.Unlock()
	return nil
}

func (f *Fake) SetConnectEngine(fn func(context.Context, privproto.EngineArgs) (*os.File, error)) {
	f.mu.Lock()
	f.connect = fn
	f.mu.Unlock()
}

func (f *Fake) Emit(event privproto.Event) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return errors.New("privhelper fake: event stream is closed")
	}
	select {
	case f.events <- event:
		return nil
	default:
		return errors.New("privhelper fake: event buffer is full")
	}
}

func (f *Fake) Events() <-chan privproto.Event { return f.events }

func (f *Fake) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.closed {
		f.closed = true
		close(f.events)
	}
	return nil
}

func invokeFake[Args privproto.Validator, Result any](f *Fake, ctx context.Context, request callRequest[Args, Result]) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	encoded, err := json.Marshal(request.args)
	if err != nil {
		return &ProtocolError{Err: fmt.Errorf("encode fake call: %w", err)}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return &TransportError{SocketPath: "fake", Err: errors.New("client is closed")}
	}
	f.calls = append(f.calls, Call{Op: request.op, Args: encoded})
	if _, err := privproto.DecodeArgs[Args](encoded); err != nil {
		return &RemoteError{Code: privproto.CodeRejected, Message: err.Error()}
	}
	if err := f.failures[request.op]; err != nil {
		return fmt.Errorf("fake supervisor %s: %w", request.op, err)
	}
	if request.result != nil {
		if encodedResult := f.results[request.op]; len(encodedResult) != 0 {
			result, err := decodeStrict[Result](encodedResult)
			if err != nil {
				return &ProtocolError{Err: fmt.Errorf("decode fake result: %w", err)}
			}
			*request.result = result
		}
	}
	return nil
}

func (f *Fake) Ping(ctx context.Context) error {
	return invokeFake(f, ctx, callRequest[privproto.PingArgs, struct{}]{op: privproto.OpPing, args: privproto.PingArgs{}})
}

func (f *Fake) EnsureGroup(ctx context.Context, args privproto.EnsureGroupArgs) error {
	return invokeFake(f, ctx, callRequest[privproto.EnsureGroupArgs, struct{}]{op: privproto.OpEnsureGroup, args: args})
}

func (f *Fake) DeleteGroup(ctx context.Context, args privproto.DeleteGroupArgs) error {
	return invokeFake(f, ctx, callRequest[privproto.DeleteGroupArgs, struct{}]{op: privproto.OpDeleteGroup, args: args})
}

func (f *Fake) EnsureUser(ctx context.Context, args privproto.EnsureUserArgs) error {
	return invokeFake(f, ctx, callRequest[privproto.EnsureUserArgs, struct{}]{op: privproto.OpEnsureUser, args: args})
}

func (f *Fake) LockUser(ctx context.Context, args privproto.UserArgs) error {
	return invokeFake(f, ctx, callRequest[privproto.UserArgs, struct{}]{op: privproto.OpLockUser, args: args})
}

func (f *Fake) UnlockUser(ctx context.Context, args privproto.UserArgs) error {
	return invokeFake(f, ctx, callRequest[privproto.UserArgs, struct{}]{op: privproto.OpUnlockUser, args: args})
}

func (f *Fake) DeleteUser(ctx context.Context, args privproto.DeleteUserArgs) error {
	return invokeFake(f, ctx, callRequest[privproto.DeleteUserArgs, struct{}]{op: privproto.OpDeleteUser, args: args})
}

func (f *Fake) SetGroupMembers(ctx context.Context, args privproto.SetGroupMembersArgs) error {
	return invokeFake(f, ctx, callRequest[privproto.SetGroupMembersArgs, struct{}]{op: privproto.OpSetGroupMembers, args: args})
}

func (f *Fake) ApplyACL(ctx context.Context, args privproto.ApplyACLArgs) error {
	return invokeFake(f, ctx, callRequest[privproto.ApplyACLArgs, struct{}]{op: privproto.OpApplyACL, args: args})
}

func (f *Fake) ProbeACL(ctx context.Context, args privproto.ProbeACLArgs) (privproto.ProbeACLResult, error) {
	var result privproto.ProbeACLResult
	err := invokeFake(f, ctx, callRequest[privproto.ProbeACLArgs, privproto.ProbeACLResult]{
		op: privproto.OpProbeACL, args: args, result: &result,
	})
	return result, err
}

func (f *Fake) SpawnEngine(ctx context.Context, args privproto.SpawnEngineArgs) (privproto.SpawnEngineResult, error) {
	var result privproto.SpawnEngineResult
	err := invokeFake(f, ctx, callRequest[privproto.SpawnEngineArgs, privproto.SpawnEngineResult]{
		op: privproto.OpSpawnEngine, args: args, result: &result,
	})
	return result, err
}

func (f *Fake) StopEngine(ctx context.Context, args privproto.StopEngineArgs) error {
	return invokeFake(f, ctx, callRequest[privproto.StopEngineArgs, struct{}]{op: privproto.OpStopEngine, args: args})
}

func (f *Fake) RestartEngine(ctx context.Context, args privproto.EngineArgs) (privproto.SpawnEngineResult, error) {
	var result privproto.SpawnEngineResult
	err := invokeFake(f, ctx, callRequest[privproto.EngineArgs, privproto.SpawnEngineResult]{
		op: privproto.OpRestartEngine, args: args, result: &result,
	})
	return result, err
}

func (f *Fake) ConnectEngine(ctx context.Context, args privproto.EngineArgs) (*os.File, error) {
	f.mu.Lock()
	connect := f.connect
	f.mu.Unlock()
	var result privproto.ConnectEngineResult
	request := callRequest[privproto.EngineArgs, privproto.ConnectEngineResult]{
		op: privproto.OpConnectEngine, args: args, result: &result, attach: true,
	}
	if connect == nil {
		if err := invokeFake(f, ctx, request); err != nil {
			return nil, err
		}
		return nil, &ProtocolError{Err: errors.New("fake connect-engine has no configured file source")}
	}
	if err := invokeFake(f, ctx, request); err != nil {
		return nil, err
	}
	return connect(ctx, args)
}

func (f *Fake) KillUserProcesses(ctx context.Context, args privproto.UserArgs) (privproto.KillUserProcessesResult, error) {
	var result privproto.KillUserProcessesResult
	err := invokeFake(f, ctx, callRequest[privproto.UserArgs, privproto.KillUserProcessesResult]{
		op: privproto.OpKillUserProcesses, args: args, result: &result,
	})
	return result, err
}

func (f *Fake) CopyFileAs(ctx context.Context, args privproto.CopyFileAsArgs) error {
	return invokeFake(f, ctx, callRequest[privproto.CopyFileAsArgs, struct{}]{op: privproto.OpCopyFileAs, args: args})
}

func (f *Fake) WriteFileAs(ctx context.Context, args privproto.WriteFileAsArgs) error {
	return invokeFake(f, ctx, callRequest[privproto.WriteFileAsArgs, struct{}]{op: privproto.OpWriteFileAs, args: args})
}

func (f *Fake) ReadFileAs(ctx context.Context, args privproto.ReadFileAsArgs) (privproto.ReadFileResult, error) {
	var result privproto.ReadFileResult
	err := invokeFake(f, ctx, callRequest[privproto.ReadFileAsArgs, privproto.ReadFileResult]{
		op: privproto.OpReadFileAs, args: args, result: &result,
	})
	return result, err
}

func (f *Fake) ListDirAs(ctx context.Context, args privproto.ListDirAsArgs) (privproto.ListDirResult, error) {
	var result privproto.ListDirResult
	err := invokeFake(f, ctx, callRequest[privproto.ListDirAsArgs, privproto.ListDirResult]{
		op: privproto.OpListDirAs, args: args, result: &result,
	})
	return result, err
}

func (f *Fake) MkdirAs(ctx context.Context, args privproto.MkdirAsArgs) error {
	return invokeFake(f, ctx, callRequest[privproto.MkdirAsArgs, struct{}]{op: privproto.OpMkdirAs, args: args})
}

func (f *Fake) RemoveAs(ctx context.Context, args privproto.RemoveAsArgs) error {
	return invokeFake(f, ctx, callRequest[privproto.RemoveAsArgs, struct{}]{op: privproto.OpRemoveAs, args: args})
}

func (f *Fake) ExtractZipAs(ctx context.Context, args privproto.ExtractZipAsArgs) error {
	return invokeFake(f, ctx, callRequest[privproto.ExtractZipAsArgs, struct{}]{op: privproto.OpExtractZipAs, args: args})
}

func (f *Fake) CloneAs(ctx context.Context, args privproto.CloneAsArgs) error {
	return invokeFake(f, ctx, callRequest[privproto.CloneAsArgs, struct{}]{op: privproto.OpCloneAs, args: args})
}

func (f *Fake) CloneProjectAs(ctx context.Context, args privproto.CloneProjectAsArgs) error {
	return invokeFake(f, ctx, callRequest[privproto.CloneProjectAsArgs, struct{}]{op: privproto.OpCloneProjectAs, args: args})
}
