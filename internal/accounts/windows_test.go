//go:build windows

package accounts

import (
	"fmt"
	"os"
	"testing"
)

// TestMain skips the package on Windows: it manages Linux OS accounts, POSIX
// paths and ACLs, and config.Load rejects --multi-user off Linux.
func TestMain(*testing.M) {
	fmt.Println("skipping internal/accounts: multi-user OS accounts are Linux-only")
	os.Exit(0)
}
