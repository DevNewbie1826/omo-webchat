package main

import (
	"path/filepath"
	"strings"
)

// beneath returns path relative to root when path lies strictly inside root.
// Both are absolute clean paths (validated at the protocol boundary).
func beneath(root, path string) (string, bool) {
	rel, found := strings.CutPrefix(path, root+"/")
	if !found || rel == "" {
		return "", false
	}
	return rel, true
}

// isEngineRPCPath reports whether rel (relative to homesDir) is a user's
// engine socket directory <user>/.omo/agent/rpc or anything inside it; omo
// requires that no ACL ever widens it.
func isEngineRPCPath(rel string) bool {
	parts := strings.Split(rel, "/")
	return len(parts) >= 4 && parts[1] == ".omo" && parts[2] == "agent" && parts[3] == "rpc"
}

// splitRel splits a relative path into its parent ("" for the anchor itself)
// and final component.
func splitRel(rel string) (parent, base string) {
	parent, base = filepath.Split(rel)
	return strings.TrimSuffix(parent, "/"), base
}
