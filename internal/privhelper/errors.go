package privhelper

import (
	"errors"
	"fmt"

	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

var (
	ErrRejected    = errors.New("privhelper: request rejected")
	ErrFailed      = errors.New("privhelper: operation failed")
	ErrUnavailable = errors.New("privhelper: supervisor unavailable")
	ErrMalformed   = errors.New("privhelper: malformed supervisor response")
)

type RemoteError struct {
	Code    privproto.ErrorCode
	Message string
}

func (e *RemoteError) Error() string {
	return fmt.Sprintf("supervisor %s: %s", e.Code, e.Message)
}

func (e *RemoteError) Is(target error) bool {
	switch e.Code {
	case privproto.CodeRejected, privproto.CodeMalformed:
		return target == ErrRejected
	case privproto.CodeFailed:
		return target == ErrFailed
	default:
		return false
	}
}

type TransportError struct {
	SocketPath string
	Err        error
}

func (e *TransportError) Error() string {
	return fmt.Sprintf("%v at %s: %v", ErrUnavailable, e.SocketPath, e.Err)
}

func (e *TransportError) Is(target error) bool { return target == ErrUnavailable }

func (e *TransportError) Unwrap() error { return e.Err }

type ProtocolError struct {
	Err error
}

func (e *ProtocolError) Error() string {
	return fmt.Sprintf("%v: %v", ErrMalformed, e.Err)
}

func (e *ProtocolError) Is(target error) bool { return target == ErrMalformed }

func (e *ProtocolError) Unwrap() error { return e.Err }
