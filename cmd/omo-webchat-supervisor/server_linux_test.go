//go:build linux

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
	"golang.org/x/sys/unix"
)

type wireClient struct {
	conn   *net.UnixConn
	reader *bufio.Reader
}

// serve starts fx.server on its socket and returns a connected client plus a
// stop function that cancels Serve and waits for it.
func (fx *fixture) serve(t *testing.T) (*wireClient, func()) {
	t.Helper()
	ln, err := listenSocket(fx.server.cfg.SocketPath, os.Getgid())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- fx.server.Serve(ctx, ln) }()
	client := fx.dial(t)
	return client, func() {
		cancel()
		if err := <-served; err != nil {
			t.Errorf("Serve: %v", err)
		}
	}
}

func (fx *fixture) dial(t *testing.T) *wireClient {
	t.Helper()
	conn, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: fx.server.cfg.SocketPath, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	conn.SetDeadline(time.Now().Add(30 * time.Second))
	return &wireClient{conn: conn, reader: bufio.NewReader(conn)}
}

func (c *wireClient) send(t *testing.T, line string) {
	t.Helper()
	if _, err := c.conn.Write([]byte(line + "\n")); err != nil {
		t.Fatal(err)
	}
}

func (c *wireClient) request(t *testing.T, id string, op privproto.Op, args any) {
	t.Helper()
	raw, _ := json.Marshal(args)
	frame, _ := json.Marshal(privproto.Request{ID: id, Op: op, Args: raw})
	c.send(t, string(frame))
}

func (c *wireClient) frame(t *testing.T) map[string]json.RawMessage {
	t.Helper()
	line, err := c.reader.ReadBytes('\n')
	if err != nil {
		t.Fatalf("read frame: %v", err)
	}
	var frame map[string]json.RawMessage
	decode(t, line, &frame)
	return frame
}

func (c *wireClient) response(t *testing.T) privproto.Response {
	t.Helper()
	for {
		frame := c.frame(t)
		if _, isEvent := frame["event"]; isEvent {
			continue
		}
		raw, _ := json.Marshal(frame)
		var resp privproto.Response
		decode(t, raw, &resp)
		return resp
	}
}

func Test_listenSocket_creates_a_0660_socket_owned_by_the_server_group(t *testing.T) {
	requireRoot(t)
	fx := newFixture(t)
	ln, err := listenSocket(fx.server.cfg.SocketPath, 12345)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var stat unix.Stat_t
	if err := unix.Lstat(fx.server.cfg.SocketPath, &stat); err != nil {
		t.Fatal(err)
	}
	if stat.Mode&0o777 != 0o660 || stat.Gid != 12345 || stat.Uid != 0 || stat.Mode&unix.S_IFMT != unix.S_IFSOCK {
		t.Fatalf("socket mode=%o uid=%d gid=%d", stat.Mode, stat.Uid, stat.Gid)
	}
	os.WriteFile(fx.server.cfg.SocketPath+".file", nil, 0o644)
	if _, err := listenSocket(fx.server.cfg.SocketPath+".file", 12345); err == nil {
		t.Fatal("listenSocket replaced a regular file")
	}
}

func Test_wrong_peer_uid_is_disconnected_before_any_op(t *testing.T) {
	requireRoot(t)
	fx := newFixture(t)
	fx.server.allowedUID = os.Getuid() + 4242
	client, stop := fx.serve(t)
	defer stop()
	args, _ := json.Marshal(privproto.UserArgs{Username: alice})
	frame, _ := json.Marshal(privproto.Request{ID: "1", Op: privproto.OpLockUser, Args: args})
	if _, err := client.conn.Write(append(frame, '\n')); err != nil {
		if !closedByPeer(err) {
			t.Fatalf("write of wrong-uid request = %v; want the peer to have closed", err)
		}
	} else if line, err := client.reader.ReadBytes('\n'); !closedByPeer(err) || len(line) != 0 {
		t.Fatalf("read after wrong-uid request = %q, %v; want the peer to close", line, err)
	}
	if commands := fx.runner.recorded(); len(commands) != 0 {
		t.Fatalf("a foreign peer reached dispatch: %+v", commands)
	}
}

func Test_malformed_frames_are_rejected_on_the_wire(t *testing.T) {
	requireRoot(t)
	fx := newFixture(t)
	client, stop := fx.serve(t)
	defer stop()
	for _, line := range []string{`{"id":`, `{"id":"x","op":"exec","args":{}}`, `{"id":"x","op":"ping","args":{},"shell":"sh"}`, `["ping"]`} {
		client.send(t, line)
		if resp := client.response(t); resp.OK || resp.Error.Code != privproto.CodeMalformed {
			t.Fatalf("%s -> %+v, want malformed", line, resp)
		}
	}
	client.request(t, "args", privproto.OpLockUser, map[string]any{"username": alice, "extra": true})
	if resp := client.response(t); resp.Error == nil || resp.Error.Code != privproto.CodeRejected || resp.ID != "args" {
		t.Fatalf("unknown arg field -> %+v, want rejected", resp)
	}
	client.request(t, "after", privproto.OpPing, privproto.PingArgs{})
	if resp := client.response(t); !resp.OK || resp.ID != "after" {
		t.Fatalf("connection unusable after malformed frames: %+v", resp)
	}
	go client.conn.Write([]byte(`{"id":"big","op":"ping","args":{"x":"` + strings.Repeat("a", privproto.MaxFrameBytes) + `"}}` + "\n")) // the server closes before draining it
	if resp := client.response(t); resp.Error == nil || resp.Error.Code != privproto.CodeMalformed {
		t.Fatalf("oversized frame -> %+v", resp)
	}
	if _, err := client.reader.ReadBytes('\n'); !closedByPeer(err) {
		t.Fatalf("connection stayed open after an oversized frame: %v", err)
	}
	if commands := fx.runner.recorded(); len(commands) != 0 {
		t.Fatalf("malformed frames executed commands: %+v", commands)
	}
}

func Test_serve_repeated_interruptions_close_clients_remove_socket_and_reap_engines(t *testing.T) {
	requireRoot(t)
	fx := newFixture(t)
	fx.makeHome(t, alice)
	for round := range 3 {
		client, stop := fx.serve(t)
		e, rpcErr := fx.spawn(t, alice, nil)
		if rpcErr != nil {
			t.Fatalf("round %d spawn: %s", round, rpcErr.Message)
		}
		stop()
		if _, err := client.reader.ReadBytes('\n'); err != io.EOF {
			t.Fatalf("round %d: client still connected: %v", round, err)
		}
		if _, err := os.Lstat(fx.server.cfg.SocketPath); !os.IsNotExist(err) {
			t.Fatalf("round %d: socket left behind: %v", round, err)
		}
		select {
		case <-e.done:
		default:
			t.Fatalf("round %d: engine %d not reaped at shutdown", round, e.pid)
		}
		if syscall.Kill(e.pid, 0) == nil {
			t.Fatalf("round %d: engine pid %d still alive", round, e.pid)
		}
	}
}

func Test_loadConfig_requires_a_root_owned_strict_file(t *testing.T) {
	requireRoot(t)
	fx := newFixture(t)
	valid := `{"socketPath":"/run/s.sock","serverUser":"omo-webchat","homesDir":"/homes","rootDir":"/projects","stateDir":"/state","legacyAgentDir":"","uidMin":20000,"uidMax":59999,"omoBinary":"/usr/local/bin/omo","envPassthrough":["HTTPS_PROXY"]}`
	write := func(name, body string, mode os.FileMode, uid int) string {
		path := filepath.Join(fx.base, name)
		os.WriteFile(path, []byte(body), mode)
		os.Chmod(path, mode)
		os.Chown(path, uid, 0)
		return path
	}
	if _, err := loadConfig(write("ok.json", valid, 0o644, 0)); err != nil {
		t.Fatalf("valid config: %v", err)
	}
	bad := map[string]string{
		"group writable": write("gw.json", valid, 0o664, 0),
		"not root owned": write("owner.json", valid, 0o644, 20001),
		"unknown field":  write("unknown.json", strings.Replace(valid, `"uidMin"`, `"shell":"/bin/sh","uidMin"`, 1), 0o644, 0),
		"trailing data":  write("trailing.json", valid+"{}", 0o644, 0),
		"bad passthru":   write("env.json", strings.Replace(valid, "HTTPS_PROXY", "LD_PRELOAD", 1), 0o644, 0),
		"root server":    write("rootuser.json", strings.Replace(valid, `"omo-webchat"`, `"root"`, 1), 0o644, 0),
		"relative path":  write("rel.json", strings.Replace(valid, `"/homes"`, `"homes"`, 1), 0o644, 0),
		"uid range":      write("range.json", strings.Replace(valid, `20000`, `10`, 1), 0o644, 0),
	}
	os.Symlink(filepath.Join(fx.base, "ok.json"), filepath.Join(fx.base, "link.json"))
	bad["symlink"] = filepath.Join(fx.base, "link.json")
	for name, path := range bad {
		if _, err := loadConfig(path); err == nil {
			t.Errorf("%s: loadConfig accepted %s", name, path)
		}
	}
}

// closedByPeer accepts EOF or a reset (closing a socket with unread input
// makes the kernel reset it), or a broken pipe when the peer closed before a
// write landed.
func closedByPeer(err error) bool {
	return errors.Is(err, io.EOF) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE)
}
