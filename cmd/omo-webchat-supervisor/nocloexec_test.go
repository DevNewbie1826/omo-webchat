package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// descriptorFile is the only production file allowed to create raw
// descriptors; everything it creates carries O_CLOEXEC.
const descriptorFile = "fdio_linux.go"

var (
	// Never allowed: non-CLOEXEC duplication, pipe(2) without flags, and
	// ACL writes that bypass setfacl (task 20 requires setfacl -P).
	forbiddenCalls = map[string]bool{
		"unix.Dup": true, "unix.Dup2": true, "syscall.Dup": true, "syscall.Dup2": true,
		"unix.Pipe": true, "syscall.Pipe": true, "syscall.ForkExec": true, "syscall.StartProcess": true,
		"unix.Fsetxattr": true, "unix.Setxattr": true, "unix.Lsetxattr": true,
		"syscall.Setxattr": true,
	}
	// Allowed only in descriptorFile, where every call sets O_CLOEXEC.
	descriptorCalls = map[string]bool{
		"unix.Open": true, "unix.Openat": true, "unix.Openat2": true, "syscall.Open": true, "syscall.Openat": true,
		"unix.Socket": true, "syscall.Socket": true, "unix.Accept": true, "syscall.Accept": true,
		"unix.Dup3": true, "unix.FcntlInt": true, "unix.Pipe2": true, "unix.Recvmsg": true,
	}
)

func Test_descriptors_are_cloexec_and_acls_go_through_setfacl(t *testing.T) {
	sources, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	scanned := 0
	fset := token.NewFileSet()
	for _, name := range sources {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		file, err := parser.ParseFile(fset, name, data, 0)
		if err != nil {
			t.Fatal(err)
		}
		scanned++
		ast.Inspect(file, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok {
				return true
			}
			selector, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			pkg, ok := selector.X.(*ast.Ident)
			if !ok {
				return true
			}
			callee := pkg.Name + "." + selector.Sel.Name
			position := fset.Position(call.Pos())
			switch {
			case forbiddenCalls[callee]:
				t.Errorf("%s: %s is forbidden (descriptors must be close-on-exec from creation; ACLs go through setfacl)", position, callee)
			case descriptorCalls[callee] && name != descriptorFile:
				t.Errorf("%s: %s must live in %s, which guarantees O_CLOEXEC", position, callee, descriptorFile)
			case descriptorCalls[callee] && !mentionsCloexec(data, fset, call):
				t.Errorf("%s: %s does not pass a CLOEXEC flag", position, callee)
			}
			return true
		})
	}
	if scanned < 10 {
		t.Fatalf("scanned %d production files; the scan is not covering the package", scanned)
	}
}

// mentionsCloexec reports whether the call's source text, or the OpenHow
// literal it uses, names a CLOEXEC flag.
func mentionsCloexec(data []byte, fset *token.FileSet, call *ast.CallExpr) bool {
	start := fset.Position(call.Pos()).Offset
	end := fset.Position(call.End()).Offset
	text := string(data[start:end])
	if strings.Contains(text, "CLOEXEC") {
		return true
	}
	// openat2 takes its flags through an OpenHow built just before the call.
	lineStart := strings.LastIndex(string(data[:start]), "unix.OpenHow{")
	return strings.Contains(text, "&how") && lineStart >= 0 && strings.Contains(string(data[lineStart:start]), "O_CLOEXEC")
}
