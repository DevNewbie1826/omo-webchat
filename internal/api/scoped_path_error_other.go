//go:build !windows

package api

import (
	"errors"
	"syscall"
)

func isOSRejectedPath(err error) bool {
	return errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.ENAMETOOLONG)
}
