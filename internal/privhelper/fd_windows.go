//go:build windows

package privhelper

import (
	"errors"
	"net"
	"os"

	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

func readAttachedResponse(net.Conn) (privproto.Response, *os.File, error) {
	return privproto.Response{}, nil, &ProtocolError{Err: errors.New("supervisor descriptor passing requires Unix sockets")}
}
