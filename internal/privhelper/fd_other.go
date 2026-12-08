//go:build aix || android || darwin || dragonfly || freebsd || illumos || ios || netbsd || openbsd || solaris

package privhelper

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"os"
	"syscall"

	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
	"golang.org/x/sys/unix"
)

func readAttachedResponse(conn net.Conn) (privproto.Response, *os.File, error) {
	unixConn, ok := conn.(*net.UnixConn)
	if !ok {
		return privproto.Response{}, nil, &ProtocolError{Err: errors.New("attached response requires a Unix socket")}
	}
	data := make([]byte, 64<<10)
	oob := make([]byte, unix.CmsgSpace(4*4))
	size, oobSize, _, _, err := unixConn.ReadMsgUnix(data, oob)
	if err != nil {
		return privproto.Response{}, nil, err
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
				return privproto.Response{}, nil, &ProtocolError{Err: fmt.Errorf("parse attached descriptor: %w", err)}
			}
			for _, fd := range fds {
				syscall.CloseOnExec(fd)
				if attached != nil {
					_ = unix.Close(fd)
					_ = attached.Close()
					return privproto.Response{}, nil, &ProtocolError{Err: errors.New("response attached more than one descriptor")}
				}
				attached = os.NewFile(uintptr(fd), "supervisor-engine")
			}
		}
	}
	line := bytes.Clone(data[:size])
	for {
		if end := bytes.IndexByte(line, '\n'); end >= 0 {
			if end != len(line)-1 {
				if attached != nil {
					_ = attached.Close()
				}
				return privproto.Response{}, nil, &ProtocolError{Err: errors.New("unexpected data after attached response")}
			}
			if end+1 > privproto.MaxFrameBytes {
				if attached != nil {
					_ = attached.Close()
				}
				return privproto.Response{}, nil, &ProtocolError{Err: errors.New("response exceeds maximum frame size")}
			}
			response, err := decodeStrict[privproto.Response](line[:end])
			if err != nil {
				if attached != nil {
					_ = attached.Close()
				}
				return privproto.Response{}, nil, &ProtocolError{Err: err}
			}
			return response, attached, nil
		}
		chunk := make([]byte, 64<<10)
		n, err := unixConn.Read(chunk)
		line = append(line, chunk[:n]...)
		if err != nil {
			if attached != nil {
				_ = attached.Close()
			}
			return privproto.Response{}, nil, err
		}
		if len(line) > privproto.MaxFrameBytes {
			if attached != nil {
				_ = attached.Close()
			}
			return privproto.Response{}, nil, &ProtocolError{Err: errors.New("response exceeds maximum frame size")}
		}
	}
}
