//go:build !darwin && !linux

package omorpc

import (
	"errors"
	"net"
)

func connectionPeerUID(net.Conn) (int, error) {
	return 0, errors.New("omorpc: peer uid lookup is unsupported on this platform")
}
