//go:build linux

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/privhelper"
	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
	"golang.org/x/sys/unix"
)

const supervisorSocket = "/run/omo-webchat/supervisor.sock"

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return errors.New("expected spawn, inspect, probe, wait, or stop")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	client := privhelper.NewClient(supervisorSocket)
	defer client.Close()

	switch args[0] {
	case "spawn":
		if len(args) != 3 {
			return errors.New("usage: t40-connect-probe spawn <username> <agent-dir>")
		}
		engine, err := client.SpawnEngine(ctx, privproto.SpawnEngineArgs{
			Username: args[1],
			AgentDir: args[2],
		})
		if err != nil {
			return fmt.Errorf("spawn engine: %w", err)
		}
		return json.NewEncoder(os.Stdout).Encode(engine)
	case "probe":
		if len(args) != 2 {
			return errors.New("usage: t40-connect-probe probe <socket-path>")
		}
		if err := waitForSocket(args[1]); err != nil {
			return err
		}
		conn, err := net.DialTimeout("unix", args[1], 15*time.Second)
		if err != nil {
			return fmt.Errorf("dial engine socket: %w", err)
		}
		defer conn.Close()
		return probe(conn, nil)
	case "wait":
		if len(args) != 2 {
			return errors.New("usage: t40-connect-probe wait <socket-path>")
		}
		if err := waitForSocket(args[1]); err != nil {
			return err
		}
		fmt.Fprintln(os.Stdout, "socket ready")
		return nil
	case "stop":
		if len(args) != 2 {
			return errors.New("usage: t40-connect-probe stop <engine-id>")
		}
		if err := client.StopEngine(ctx, privproto.StopEngineArgs{
			EngineID: args[1],
			Graceful: false,
		}); err != nil {
			return fmt.Errorf("stop engine: %w", err)
		}
		fmt.Fprintln(os.Stdout, "engine stopped")
		return nil
	case "inspect":
		if len(args) != 2 {
			return errors.New("usage: t40-connect-probe inspect <engine-id>")
		}
		return inspect(ctx, client, args[1])
	default:
		return fmt.Errorf("unknown command %q", args[0])
	}
}

func inspect(ctx context.Context, client privhelper.Client, engineID string) error {
	file, err := client.ConnectEngine(ctx, privproto.EngineArgs{EngineID: engineID})
	if err != nil {
		return fmt.Errorf("brokered connect: %w", err)
	}
	defer file.Close()

	peer, err := unix.GetsockoptUcred(int(file.Fd()), unix.SOL_SOCKET, unix.SO_PEERCRED)
	if err != nil {
		return fmt.Errorf("read engine SO_PEERCRED: %w", err)
	}

	conn, err := net.FileConn(file)
	if err != nil {
		return fmt.Errorf("open transferred descriptor: %w", err)
	}
	defer conn.Close()
	return probe(conn, peer)
}

func probe(conn net.Conn, peer *unix.Ucred) error {
	if err := conn.SetDeadline(time.Now().Add(15 * time.Second)); err != nil {
		return fmt.Errorf("set RPC deadline: %w", err)
	}

	wire := rpcProbe{conn: conn, reader: bufio.NewReader(conn)}
	if _, err := wire.request("protocol", map[string]any{"type": "get_protocol_info"}); err != nil {
		return err
	}
	if _, err := conn.Write([]byte("{\"type\":\"set_client_info\",\"id\":\"t40-client\",\"width\":80,\"capabilities\":[]}\n")); err != nil {
		return fmt.Errorf("send client handshake: %w", err)
	}
	openData, err := wire.request("open", map[string]any{
		"type": "open_session",
		"cwd":  "/projects",
	})
	if err != nil {
		return err
	}
	var opened struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(openData, &opened); err != nil {
		return fmt.Errorf("decode open_session response: %w", err)
	}
	if opened.SessionID == "" {
		return errors.New("open_session returned an empty sessionId")
	}
	sessionData, sessionErr := wire.request("session-name", map[string]any{
		"type":      "set_session_name",
		"sessionId": opened.SessionID,
		"name":      "t40 session persistence probe",
	})
	commandData, err := wire.request("commands", map[string]any{
		"type":      "get_commands",
		"sessionId": opened.SessionID,
	})
	if err != nil {
		return err
	}
	result := map[string]any{
		"fdAttached":  true,
		"handshake":   true,
		"sessionData": sessionData,
		"commands":    json.RawMessage(commandData),
	}
	if peer != nil {
		result["engineUid"] = peer.Uid
	}
	if sessionErr != nil {
		result["sessionError"] = sessionErr.Error()
	}
	return json.NewEncoder(os.Stdout).Encode(result)
}

type rpcProbe struct {
	conn   net.Conn
	reader *bufio.Reader
}

func (p rpcProbe) request(id string, fields map[string]any) (json.RawMessage, error) {
	request := make(map[string]any, len(fields)+1)
	for key, value := range fields {
		request[key] = value
	}
	request["id"] = "t40-" + id
	encoded, err := json.Marshal(request)
	if err != nil {
		return nil, fmt.Errorf("encode %s: %w", id, err)
	}
	if _, err := p.conn.Write(append(encoded, '\n')); err != nil {
		return nil, fmt.Errorf("write %s: %w", id, err)
	}

	for {
		line, err := p.reader.ReadBytes('\n')
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", id, err)
		}
		var response struct {
			Type    string          `json:"type"`
			ID      string          `json:"id"`
			Command string          `json:"command"`
			Success bool            `json:"success"`
			Data    json.RawMessage `json:"data"`
			Error   string          `json:"error"`
		}
		if err := json.Unmarshal(line, &response); err != nil {
			return nil, fmt.Errorf("decode %s: %w", id, err)
		}
		if response.Type != "response" || response.ID != "t40-"+id {
			continue
		}
		if !response.Success {
			return nil, fmt.Errorf("%s failed: %s", response.Command, response.Error)
		}
		return response.Data, nil
	}
}
