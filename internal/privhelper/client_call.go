package privhelper

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

const defaultRequestTimeout = 30 * time.Second

type callRequest[Args any, Result any] struct {
	op     privproto.Op
	args   Args
	result *Result
	attach bool
}

func call[Args any, Result any](c *SocketClient, ctx context.Context, request callRequest[Args, Result]) (*os.File, error) {
	callerCtx, cancelCaller := context.WithCancel(ctx)
	stopLifecycle := context.AfterFunc(c.lifecycle, cancelCaller)
	defer func() {
		stopLifecycle()
		cancelCaller()
	}()
	requestCtx, cancelRequest := withDefaultDeadline(callerCtx)
	defer cancelRequest()

	conn, err := (&net.Dialer{}).DialContext(requestCtx, "unix", c.socketPath)
	if err != nil {
		if requestCtx.Err() != nil {
			return nil, requestCtx.Err()
		}
		if deadline, ok := requestCtx.Deadline(); ok && !time.Now().Before(deadline) {
			return nil, context.DeadlineExceeded
		}
		return nil, &TransportError{SocketPath: c.socketPath, Err: err}
	}
	defer conn.Close()
	requestDone := make(chan struct{})
	go func() {
		select {
		case <-requestCtx.Done():
			_ = conn.Close()
		case <-requestDone:
		}
	}()
	defer close(requestDone)
	if deadline, ok := requestCtx.Deadline(); ok {
		if err := conn.SetDeadline(deadline); err != nil {
			return nil, fmt.Errorf("setting supervisor deadline: %w", err)
		}
	}
	id := fmt.Sprintf("req-%d", c.nextID.Add(1))
	frame := privproto.Request{ID: id, Op: request.op, TimeoutMs: requestTimeoutMs(requestCtx)}
	frame.Args, err = json.Marshal(request.args)
	if err != nil {
		return nil, &ProtocolError{Err: fmt.Errorf("encode request: %w", err)}
	}
	if err := json.NewEncoder(conn).Encode(frame); err != nil {
		if contextErr := requestContextError(requestCtx, err); contextErr != nil {
			return nil, contextErr
		}
		return nil, &TransportError{SocketPath: c.socketPath, Err: err}
	}

	var response privproto.Response
	var file *os.File
	var readErr error
	if request.attach {
		response, file, readErr = readAttachedResponse(conn)
	} else {
		response, readErr = readFrame(bufio.NewReaderSize(conn, 64<<10))
	}
	if readErr != nil {
		if file != nil {
			_ = file.Close()
		}
		if contextErr := requestContextError(requestCtx, readErr); contextErr != nil {
			return nil, contextErr
		}
		var protocolErr *ProtocolError
		if errors.As(readErr, &protocolErr) {
			return nil, readErr
		}
		return nil, &TransportError{SocketPath: c.socketPath, Err: readErr}
	}
	if response.ID != id {
		if file != nil {
			_ = file.Close()
		}
		return nil, &ProtocolError{Err: fmt.Errorf("response id %q does not match request %q", response.ID, id)}
	}
	if response.Error != nil {
		if file != nil {
			_ = file.Close()
		}
		if response.OK || (response.Error.Code != privproto.CodeMalformed && response.Error.Code != privproto.CodeRejected && response.Error.Code != privproto.CodeFailed) {
			return nil, &ProtocolError{Err: errors.New("response error payload is inconsistent")}
		}
		return nil, &RemoteError{Code: response.Error.Code, Message: response.Error.Message}
	}
	if !response.OK {
		if file != nil {
			_ = file.Close()
		}
		return nil, &ProtocolError{Err: errors.New("response has neither success nor error")}
	}
	if request.attach && file == nil {
		return nil, &ProtocolError{Err: errors.New("successful connect-engine response omitted descriptor")}
	}
	if request.result != nil && len(response.Result) != 0 && string(response.Result) != "null" {
		result, err := decodeStrict[Result](response.Result)
		if err != nil {
			if file != nil {
				_ = file.Close()
			}
			return nil, &ProtocolError{Err: fmt.Errorf("decode result: %w", err)}
		}
		*request.result = result
	} else if request.result != nil {
		if file != nil {
			_ = file.Close()
		}
		return nil, &ProtocolError{Err: errors.New("successful response omitted its result")}
	}
	return file, nil
}

func requestContextError(ctx context.Context, operationErr error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if deadline, ok := ctx.Deadline(); ok && !time.Now().Before(deadline) {
		return context.DeadlineExceeded
	}
	var netErr net.Error
	if errors.As(operationErr, &netErr) && netErr.Timeout() {
		if deadline, ok := ctx.Deadline(); ok && !time.Now().Before(deadline) {
			return context.DeadlineExceeded
		}
	}
	return nil
}

func withDefaultDeadline(ctx context.Context) (context.Context, context.CancelFunc) {
	if _, ok := ctx.Deadline(); ok {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, defaultRequestTimeout)
}

func requestTimeoutMs(ctx context.Context) int64 {
	deadline, _ := ctx.Deadline()
	remaining := time.Until(deadline)
	if remaining <= 0 {
		return 1
	}
	milliseconds := int64((remaining + time.Millisecond - 1) / time.Millisecond)
	if milliseconds > privproto.MaxTimeoutMs {
		return privproto.MaxTimeoutMs
	}
	return milliseconds
}
