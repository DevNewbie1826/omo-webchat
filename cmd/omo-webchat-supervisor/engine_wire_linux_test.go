//go:build linux

package main

import (
	"bufio"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
	"golang.org/x/sys/unix"
)

func Test_engine_exit_emits_exactly_one_event_per_child(t *testing.T) {
	requireRoot(t)
	fx := newFixture(t)
	fx.makeHome(t, alice)
	client, stop := fx.serve(t)
	defer stop()
	client.request(t, "sub", privproto.OpSubscribe, privproto.PingArgs{})
	if resp := client.response(t); !resp.OK {
		t.Fatalf("subscribe: %+v", resp)
	}
	exited := map[string]privproto.EngineExited{}
	var order []string
	for i, mode := range []string{"exit", "exit3", "exit", "exit3", "exit", "sentinel"} {
		if mode == "sentinel" {
			mode = "exit"
		}
		client.request(t, fmt.Sprint(i), privproto.OpSpawnEngine, privproto.SpawnEngineArgs{Username: alice, AgentDir: filepath.Join(fx.homes, alice, ".omo", "agent"), Env: map[string]string{"OMO_TEST_ENGINE": mode}})
		var spawned privproto.SpawnEngineResult
		for {
			frame := client.frame(t)
			if name, isEvent := frame["event"]; isEvent {
				var data privproto.EngineExited
				decode(t, frame["data"], &data)
				if string(name) != `"engine.exited"` {
					t.Fatalf("event %s", name)
				}
				if _, dup := exited[data.EngineID]; dup {
					t.Fatalf("duplicate engine.exited for %s", data.EngineID)
				}
				exited[data.EngineID] = data
				order = append(order, data.EngineID)
				if spawned.EngineID != "" && data.EngineID == spawned.EngineID {
					break
				}
				continue
			}
			if string(frame["ok"]) != "true" {
				t.Fatalf("spawn %d: %s", i, frame["error"])
			}
			decode(t, frame["result"], &spawned)
			if _, seen := exited[spawned.EngineID]; seen {
				break
			}
		}
		want := 0
		if mode == "exit3" {
			want = 3
		}
		if got := exited[spawned.EngineID]; got.Status.Code != want || got.Username != alice {
			t.Fatalf("engine %d exit = %+v, want code %d", i, got, want)
		}
	}
	if len(exited) != 6 || len(order) != 6 {
		t.Fatalf("events = %d for 6 children", len(order))
	}
}

func Test_connectEngine_hands_over_only_an_authenticated_engine_socket(t *testing.T) {
	requireRoot(t)
	fx := newFixture(t)
	aliceSock := startListeningEngine(t, fx, alice)
	startListeningEngine(t, fx, bob)
	client, stop := fx.serve(t)
	defer stop()

	engineID := engineOf(t, fx, alice)
	client.request(t, "c", privproto.OpConnectEngine, privproto.EngineArgs{EngineID: engineID})
	line, fd := readWithRights(t, client.conn)
	if !strings.Contains(line, `"fdAttached":true`) || fd < 0 {
		t.Fatalf("connect-engine response %s fd=%d", line, fd)
	}
	engineConn := os.NewFile(uintptr(fd), "engine")
	defer engineConn.Close()
	greeting, _ := bufio.NewReader(engineConn).ReadString('\n')
	if greeting != "hello from uid 20001\n" {
		t.Fatalf("greeting = %q", greeting)
	}

	os.Remove(aliceSock)
	if err := os.Symlink(filepath.Join(fx.homes, bob, ".omo", "agent", "rpc", "rpc.sock"), aliceSock); err != nil {
		t.Fatal(err)
	}
	client.request(t, "spoof", privproto.OpConnectEngine, privproto.EngineArgs{EngineID: engineID})
	line, fd = readWithRights(t, client.conn)
	if fd >= 0 || !strings.Contains(line, `"code":"rejected"`) {
		t.Fatalf("spoofed socket -> %s fd=%d, want rejection without a descriptor", line, fd)
	}
}

func startListeningEngine(t *testing.T, fx *fixture, user string) string {
	t.Helper()
	home := fx.makeHome(t, user)
	ready := filepath.Join(home, "ready.fifo")
	if err := unix.Mkfifo(ready, 0o600); err != nil {
		t.Fatal(err)
	}
	os.Chown(ready, testUIDs[user], testUIDs[user])
	if _, rpcErr := fx.spawn(t, user, map[string]string{"OMO_TEST_ENGINE": "listen", "OMO_TEST_READY": ready}); rpcErr != nil {
		t.Fatal(rpcErr.Message)
	}
	fifo, err := os.Open(ready)
	if err != nil {
		t.Fatal(err)
	}
	defer fifo.Close()
	if line, _ := bufio.NewReader(fifo).ReadString('\n'); line != "ready\n" {
		t.Fatalf("engine readiness = %q", line)
	}
	return filepath.Join(home, ".omo", "agent", "rpc", "rpc.sock")
}

func engineOf(t *testing.T, fx *fixture, user string) string {
	t.Helper()
	for _, e := range fx.server.engines.all() {
		if e.username == user {
			return e.id
		}
	}
	t.Fatalf("no engine for %s", user)
	return ""
}

func readWithRights(t *testing.T, conn *net.UnixConn) (string, int) {
	t.Helper()
	buf, oob := make([]byte, 4096), make([]byte, unix.CmsgSpace(4))
	n, oobn, _, _, err := conn.ReadMsgUnix(buf, oob)
	if err != nil {
		t.Fatal(err)
	}
	if oobn == 0 {
		return string(buf[:n]), -1
	}
	messages, err := unix.ParseSocketControlMessage(oob[:oobn])
	if err != nil || len(messages) != 1 {
		t.Fatalf("control messages: %v %d", err, len(messages))
	}
	fds, err := unix.ParseUnixRights(&messages[0])
	if err != nil || len(fds) != 1 {
		t.Fatalf("rights: %v %v", err, fds)
	}
	return string(buf[:n]), fds[0]
}
