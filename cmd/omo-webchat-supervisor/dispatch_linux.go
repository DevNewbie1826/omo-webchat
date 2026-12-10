//go:build linux

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

// handler runs one decoded op; attach, when non-nil, is sent with the
// response via SCM_RIGHTS and closed afterwards.
type handler func(s *Server, ctx context.Context, raw json.RawMessage) (result any, attach *os.File, err error)

func op[T privproto.Validator](fn func(*Server, context.Context, T) (any, error)) handler {
	return func(s *Server, ctx context.Context, raw json.RawMessage) (any, *os.File, error) {
		args, err := privproto.DecodeArgs[T](raw)
		if err != nil {
			return nil, nil, err
		}
		result, err := fn(s, ctx, args)
		return result, nil, err
	}
}

var handlers = map[privproto.Op]handler{
	privproto.OpPing: op(func(*Server, context.Context, privproto.PingArgs) (any, error) {
		return map[string]bool{"pong": true}, nil
	}),
	privproto.OpEnsureGroup:       op((*Server).ensureGroup),
	privproto.OpDeleteGroup:       op((*Server).deleteGroup),
	privproto.OpEnsureUser:        op((*Server).ensureUser),
	privproto.OpLockUser:          op((*Server).lockUser),
	privproto.OpUnlockUser:        op((*Server).unlockUser),
	privproto.OpDeleteUser:        op((*Server).deleteUser),
	privproto.OpSetGroupMembers:   op((*Server).setGroupMembers),
	privproto.OpApplyACL:          op((*Server).applyACL),
	privproto.OpProbeACL:          op((*Server).probeACL),
	privproto.OpSpawnEngine:       op((*Server).spawnEngine),
	privproto.OpStopEngine:        op((*Server).stopEngine),
	privproto.OpRestartEngine:     op((*Server).restartEngine),
	privproto.OpKillUserProcesses: op((*Server).killUserProcesses),
	privproto.OpCopyFileAs:        op((*Server).copyFileAs),
	privproto.OpWriteFileAs:       op((*Server).writeFileAs),
	privproto.OpReadFileAs:        op((*Server).readFileAs),
	privproto.OpListDirAs:         op((*Server).listDirAs),
	privproto.OpMkdirAs:           op((*Server).mkdirAs),
	privproto.OpRemoveAs:          op((*Server).removeAs),
	privproto.OpExtractZipAs:      op((*Server).extractZipAs),
	privproto.OpCloneAs:           op((*Server).cloneAs),
	privproto.OpCloneProjectAs:    op((*Server).cloneProjectAs),
	privproto.OpConnectEngine:     (*Server).connectEngine,
}

// dispatch executes req and returns the response plus an optional descriptor.
func (s *Server) dispatch(ctx context.Context, req privproto.Request) (privproto.Response, *os.File) {
	fn, ok := handlers[req.Op]
	if !ok {
		return failure(req.ID, privproto.CodeMalformed, fmt.Errorf("op %q has no handler", req.Op)), nil
	}
	timeout := time.Duration(req.TimeoutMs) * time.Millisecond
	if timeout == 0 {
		timeout = privproto.DefaultTimeoutMs * time.Millisecond
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	result, attach, err := fn(s, ctx, req.Args)
	if err != nil {
		code := privproto.CodeFailed
		if errors.Is(err, privproto.ErrRejected) {
			code = privproto.CodeRejected
		}
		return failure(req.ID, code, err), nil
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		if attach != nil {
			attach.Close()
		}
		return failure(req.ID, privproto.CodeFailed, err), nil
	}
	return privproto.Response{ID: req.ID, OK: true, Result: encoded}, attach
}

func (s *Server) handle(ctx context.Context, writer *frameWriter, req privproto.Request) {
	started := time.Now()
	resp, attach := s.dispatch(ctx, req)
	writer.respond(resp, attach)
	if attach != nil {
		attach.Close()
	}
	subject := requestSubject(req.Args)
	attrs := []any{"op", req.Op, "id", req.ID, "ok", resp.OK, "durationMs", time.Since(started).Milliseconds(),
		"username", subject.Username, "engineId", subject.EngineID, "path", subject.Path}
	if resp.Error != nil {
		attrs = append(attrs, "code", resp.Error.Code, "err", resp.Error.Message)
	}
	s.log.Info("supervisor op", attrs...)
}

// requestSubject extracts only non-secret identifying fields for the op log;
// contents, env values and URLs are never logged.
type subjectFields struct {
	Username string `json:"username"`
	EngineID string `json:"engineId"`
	Path     string `json:"path"`
}

func requestSubject(raw json.RawMessage) subjectFields {
	var subject subjectFields
	_ = json.Unmarshal(raw, &subject) // best effort: args were already strictly decoded or rejected
	return subject
}

func failure(id string, code privproto.ErrorCode, err error) privproto.Response {
	return privproto.Response{ID: id, Error: &privproto.Error{Code: code, Message: err.Error()}}
}

func reject(format string, args ...any) error {
	return fmt.Errorf("%w: %s", privproto.ErrRejected, fmt.Sprintf(format, args...))
}
