//go:build linux

package privhelper

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"os"

	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
	"golang.org/x/sys/unix"
)

func readAttachedResponse(conn net.Conn) (privproto.Response, *os.File, error) {
	unixConn, ok := conn.(*net.UnixConn)
	if !ok {
		return privproto.Response{}, nil, &ProtocolError{Err: errors.New("attached response requires a Unix socket")}
	}
	raw, err := unixConn.SyscallConn()
	if err != nil {
		return privproto.Response{}, nil, fmt.Errorf("accessing supervisor socket: %w", err)
	}
	data := make([]byte, 64<<10)
	oob := make([]byte, unix.CmsgSpace(4*4))
	var size, oobSize, messageFlags int
	var receiveErr error
	if err := raw.Read(func(fd uintptr) bool {
		size, oobSize, messageFlags, _, receiveErr = unix.Recvmsg(int(fd), data, oob, unix.MSG_CMSG_CLOEXEC)
		return !errors.Is(receiveErr, unix.EAGAIN) && !errors.Is(receiveErr, unix.EWOULDBLOCK)
	}); err != nil {
		return privproto.Response{}, nil, err
	}
	if receiveErr != nil {
		return privproto.Response{}, nil, receiveErr
	}
	var attached *os.File
	if oobSize > 0 {
		messages, err := unix.ParseSocketControlMessage(oob[:oobSize])
		if err != nil {
			return privproto.Response{}, nil, &ProtocolError{Err: fmt.Errorf("parse descriptor message: %w", err)}
		}
		for _, message := range messages {
			fds, err := unix.ParseUnixRights(&message)
			if err != nil {
				if attached != nil {
					_ = attached.Close()
				}
				return privproto.Response{}, nil, &ProtocolError{Err: fmt.Errorf("parse attached descriptor: %w", err)}
			}
			for _, fd := range fds {
				if attached != nil {
					_ = unix.Close(fd)
					_ = attached.Close()
					return privproto.Response{}, nil, &ProtocolError{Err: errors.New("response attached more than one descriptor")}
				}
				attached = os.NewFile(uintptr(fd), "supervisor-engine")
			}
		}
	}
	if messageFlags&unix.MSG_CTRUNC != 0 {
		if attached != nil {
			_ = attached.Close()
		}
		return privproto.Response{}, nil, &ProtocolError{Err: errors.New("truncated descriptor message")}
	}
	line, err := readLineWithInitial(unixConn, data[:size])
	if err != nil {
		if attached != nil {
			_ = attached.Close()
		}
		return privproto.Response{}, nil, err
	}
	response, err := decodeStrict[privproto.Response](line)
	if err != nil {
		if attached != nil {
			_ = attached.Close()
		}
		return privproto.Response{}, nil, &ProtocolError{Err: err}
	}
	return response, attached, nil
}

func readLineWithInitial(conn *net.UnixConn, initial []byte) ([]byte, error) {
	line := bytes.Clone(initial)
	for {
		if end := bytes.IndexByte(line, '\n'); end >= 0 {
			if end != len(line)-1 {
				return nil, &ProtocolError{Err: errors.New("unexpected data after attached response")}
			}
			if end+1 > privproto.MaxFrameBytes {
				return nil, &ProtocolError{Err: errors.New("response exceeds maximum frame size")}
			}
			return line[:end], nil
		}
		if len(line) > privproto.MaxFrameBytes {
			return nil, &ProtocolError{Err: errors.New("response exceeds maximum frame size")}
		}
		chunk := make([]byte, 64<<10)
		n, err := conn.Read(chunk)
		line = append(line, chunk[:n]...)
		if err != nil {
			return nil, err
		}
	}
}
