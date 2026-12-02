//go:build !linux

// Command omo-webchat-supervisor is Linux-only; elsewhere it exits 2.
package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Fprintln(os.Stderr, "omo-webchat-supervisor: unsupported")
	os.Exit(2)
}
