//go:build linux

package privhelper

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
	"golang.org/x/sys/unix"
)

func TestClient_ConnectEngine_marks_received_descriptor_close_on_exec(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "ph-")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "s")
	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Errorf("remove fake supervisor directory: %v", err)
		}
	})
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := listener.Close(); err != nil {
			t.Errorf("close fake supervisor listener: %v", err)
		}
	})
	serverErr := make(chan error, 1)
	go func() {
		conn, err := listener.AcceptUnix()
		if err != nil {
			serverErr <- err
			return
		}
		defer conn.Close()
		var request privproto.Request
		if err := json.NewDecoder(bufio.NewReader(conn)).Decode(&request); err != nil {
			serverErr <- err
			return
		}
		target, err := os.Open("/dev/null")
		if err != nil {
			serverErr <- err
			return
		}
		defer target.Close()
		response, err := json.Marshal(privproto.Response{
			ID: request.ID, OK: true, Result: json.RawMessage(`{"fdAttached":true}`),
		})
		if err != nil {
			serverErr <- err
			return
		}
		response = append(response, '\n')
		written, _, err := conn.WriteMsgUnix(response, unix.UnixRights(int(target.Fd())), nil)
		if err == nil && written != len(response) {
			err = errors.New("short supervisor response write")
		}
		serverErr <- err
	}()

	client := NewClient(path)
	defer client.Close()
	attached, err := client.ConnectEngine(context.Background(), privproto.EngineArgs{
		EngineID: "0123456789abcdef0123456789abcdef",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer attached.Close()
	flags, err := unix.FcntlInt(attached.Fd(), unix.F_GETFD, 0)
	if err != nil {
		t.Fatal(err)
	}
	if flags&unix.FD_CLOEXEC == 0 {
		t.Fatal("received engine descriptor lacks FD_CLOEXEC")
	}
	if err := <-serverErr; err != nil {
		t.Fatal(err)
	}
}
