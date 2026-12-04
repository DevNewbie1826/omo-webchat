//go:build linux

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"sync"
	"syscall"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
	"golang.org/x/sys/unix"
)

type toolPaths struct {
	setfacl, getfacl, useradd, usermod, userdel, groupadd, groupdel, gpasswd, git string
}

var defaultTools = toolPaths{
	setfacl: "/usr/bin/setfacl", getfacl: "/usr/bin/getfacl", useradd: "/usr/sbin/useradd",
	usermod: "/usr/sbin/usermod", userdel: "/usr/sbin/userdel", groupadd: "/usr/sbin/groupadd",
	groupdel: "/usr/sbin/groupdel",
	gpasswd:  "/usr/bin/gpasswd", git: "/usr/bin/git",
}

// Server is the root supervisor. allowedUID is the only peer uid served.
type Server struct {
	cfg        Config
	allowedUID int
	helperExe  string
	tools      toolPaths
	run        commandRunner
	accounts   accountDB
	procRoot   string
	signal     func(pid int, sig syscall.Signal) error
	log        *slog.Logger
	engines    *engineTable
	events     *eventHub
}

func newServer(cfg Config, allowedUID int, helperExe string) *Server {
	return &Server{
		cfg: cfg, allowedUID: allowedUID, helperExe: helperExe, tools: defaultTools,
		run: execRunner{}, accounts: systemAccounts{}, procRoot: "/proc", signal: syscall.Kill,
		log:     slog.New(slog.NewJSONHandler(os.Stderr, nil)),
		engines: newEngineTable(), events: newEventHub(),
	}
}

// Serve accepts connections until ctx ends, then closes every connection,
// stops every engine and returns.
func (s *Server) Serve(ctx context.Context, ln *net.UnixListener) error {
	var conns sync.WaitGroup
	defer func() {
		conns.Wait()
		s.stopAllEngines()
	}()
	go func() {
		<-ctx.Done()
		ln.Close()
	}()
	for {
		conn, err := ln.AcceptUnix()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("accept: %w", err)
		}
		conns.Add(1)
		go func() {
			defer conns.Done()
			s.serveConn(ctx, conn)
		}()
	}
}

func (s *Server) serveConn(ctx context.Context, conn *net.UnixConn) {
	defer conn.Close()
	uid, err := peerUID(conn)
	if err != nil || uid != s.allowedUID {
		s.log.Warn("peer rejected", "peerUid", uid, "err", errString(err))
		return
	}
	connCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		<-connCtx.Done()
		conn.Close()
	}()
	writer := &frameWriter{conn: conn}
	defer s.events.remove(writer)
	var inflight sync.WaitGroup
	defer inflight.Wait()
	reader := bufio.NewReaderSize(conn, 64<<10)
	for {
		line, err := readFrame(reader)
		if errors.Is(err, errFrameTooLarge) {
			writer.respond(privproto.Response{Error: &privproto.Error{Code: privproto.CodeMalformed, Message: err.Error()}}, nil)
			return
		}
		if err != nil {
			return
		}
		req, err := privproto.ParseRequest(line)
		if err != nil {
			writer.respond(privproto.Response{ID: req.ID, Error: &privproto.Error{Code: privproto.CodeMalformed, Message: err.Error()}}, nil)
			continue
		}
		if req.Op == privproto.OpSubscribe {
			s.events.add(writer)
			writer.respond(privproto.Response{ID: req.ID, OK: true}, nil)
			continue
		}
		inflight.Add(1)
		go func() {
			defer inflight.Done()
			s.handle(connCtx, writer, req)
		}()
	}
}

var errFrameTooLarge = errors.New("frame exceeds maximum size")

func readFrame(reader *bufio.Reader) ([]byte, error) {
	var frame []byte
	for {
		chunk, err := reader.ReadSlice('\n')
		if len(frame)+len(chunk) > privproto.MaxFrameBytes {
			return nil, errFrameTooLarge
		}
		frame = append(frame, chunk...)
		switch {
		case err == nil:
			return frame, nil
		case errors.Is(err, bufio.ErrBufferFull):
			continue
		case errors.Is(err, io.EOF) && len(frame) > 0:
			return frame, nil
		default:
			return nil, err
		}
	}
}

// peerUID reads SO_PEERCRED of an accepted connection.
func peerUID(conn *net.UnixConn) (int, error) {
	raw, err := conn.SyscallConn()
	if err != nil {
		return -1, err
	}
	var cred *unix.Ucred
	var credErr error
	if err := raw.Control(func(fd uintptr) {
		cred, credErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
	}); err != nil {
		return -1, err
	}
	if credErr != nil {
		return -1, fmt.Errorf("SO_PEERCRED: %w", credErr)
	}
	return int(cred.Uid), nil
}

// frameWriter serializes frames on one connection; attach travels as one
// SCM_RIGHTS descriptor with the line.
type frameWriter struct {
	mu   sync.Mutex
	conn *net.UnixConn
}

const frameWriteTimeout = 10 * time.Second

func (w *frameWriter) write(frame any, attach *os.File) error {
	line, err := json.Marshal(frame)
	if err != nil {
		return err
	}
	line = append(line, '\n')
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := w.conn.SetWriteDeadline(time.Now().Add(frameWriteTimeout)); err != nil {
		return err
	}
	if attach == nil {
		_, err = w.conn.Write(line)
		return err
	}
	_, _, err = w.conn.WriteMsgUnix(line, unix.UnixRights(int(attach.Fd())), nil)
	return err
}

func (w *frameWriter) respond(resp privproto.Response, attach *os.File) {
	if err := w.write(resp, attach); err != nil {
		w.conn.Close()
	}
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
