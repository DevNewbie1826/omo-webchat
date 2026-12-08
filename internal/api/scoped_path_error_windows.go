//go:build windows

package api

import (
	"errors"
	"syscall"

	"golang.org/x/sys/windows"
)

// Windows reports names it cannot represent with its own error codes, never
// ENAMETOOLONG, so those must map to the same client error.
func isOSRejectedPath(err error) bool {
	return errors.Is(err, syscall.EINVAL) ||
		errors.Is(err, windows.ERROR_INVALID_NAME) ||
		errors.Is(err, windows.ERROR_BAD_PATHNAME) ||
		errors.Is(err, windows.ERROR_FILENAME_EXCED_RANGE)
}
