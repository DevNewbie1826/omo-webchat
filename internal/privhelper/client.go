package privhelper

import (
	"context"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

const (
	maxReconnectBackoff   = 5 * time.Second
	initialReconnectDelay = 100 * time.Millisecond
)

type Client interface {
	Ping(context.Context) error
	EnsureGroup(context.Context, privproto.EnsureGroupArgs) error
	DeleteGroup(context.Context, privproto.DeleteGroupArgs) error
	EnsureUser(context.Context, privproto.EnsureUserArgs) error
	LockUser(context.Context, privproto.UserArgs) error
	UnlockUser(context.Context, privproto.UserArgs) error
	DeleteUser(context.Context, privproto.DeleteUserArgs) error
	SetGroupMembers(context.Context, privproto.SetGroupMembersArgs) error
	ApplyACL(context.Context, privproto.ApplyACLArgs) error
	ProbeACL(context.Context, privproto.ProbeACLArgs) (privproto.ProbeACLResult, error)
	SpawnEngine(context.Context, privproto.SpawnEngineArgs) (privproto.SpawnEngineResult, error)
	StopEngine(context.Context, privproto.StopEngineArgs) error
	RestartEngine(context.Context, privproto.EngineArgs) (privproto.SpawnEngineResult, error)
	ConnectEngine(context.Context, privproto.EngineArgs) (*os.File, error)
	KillUserProcesses(context.Context, privproto.UserArgs) (privproto.KillUserProcessesResult, error)
	CopyFileAs(context.Context, privproto.CopyFileAsArgs) error
	WriteFileAs(context.Context, privproto.WriteFileAsArgs) error
	ReadFileAs(context.Context, privproto.ReadFileAsArgs) (privproto.ReadFileResult, error)
	ListDirAs(context.Context, privproto.ListDirAsArgs) (privproto.ListDirResult, error)
	MkdirAs(context.Context, privproto.MkdirAsArgs) error
	RemoveAs(context.Context, privproto.RemoveAsArgs) error
	ExtractZipAs(context.Context, privproto.ExtractZipAsArgs) error
	CloneAs(context.Context, privproto.CloneAsArgs) error
	CloneProjectAs(context.Context, privproto.CloneProjectAsArgs) error
	// Events reconnects and resubscribes after disconnects. Events published
	// during the disconnected interval are lost; consumers should reconcile
	// authoritative state when their own lifecycle requires gap recovery.
	Events() <-chan privproto.Event
	Close() error
}

type Config struct {
	ReconnectInitial time.Duration
	ReconnectMax     time.Duration
	clock            reconnectClock
}

type reconnectTimer interface {
	C() <-chan time.Time
	Stop() bool
}

type reconnectClock interface {
	NewTimer(time.Duration) reconnectTimer
}

type realReconnectClock struct{}

func (realReconnectClock) NewTimer(delay time.Duration) reconnectTimer {
	return realReconnectTimer{timer: time.NewTimer(delay)}
}

type realReconnectTimer struct{ timer *time.Timer }

func (t realReconnectTimer) C() <-chan time.Time { return t.timer.C }
func (t realReconnectTimer) Stop() bool          { return t.timer.Stop() }

type SocketClient struct {
	socketPath string
	config     Config
	nextID     atomic.Uint64

	mu        sync.Mutex
	lifecycle context.Context
	cancel    context.CancelFunc
	eventDone chan struct{}
	events    chan privproto.Event
	closed    bool
}

var _ Client = (*SocketClient)(nil)

func NewClient(socketPath string) *SocketClient {
	return NewClientWithConfig(socketPath, Config{})
}

func NewClientWithConfig(socketPath string, config Config) *SocketClient {
	if config.clock == nil {
		config.clock = realReconnectClock{}
	}
	if config.ReconnectInitial <= 0 {
		config.ReconnectInitial = initialReconnectDelay
	}
	if config.ReconnectMax <= 0 {
		config.ReconnectMax = maxReconnectBackoff
	}
	if config.ReconnectMax < config.ReconnectInitial {
		config.ReconnectMax = config.ReconnectInitial
	}
	lifecycle, cancel := context.WithCancel(context.Background())
	return &SocketClient{
		socketPath: socketPath, config: config, lifecycle: lifecycle, cancel: cancel,
		events: make(chan privproto.Event, 64),
	}
}

func (c *SocketClient) Events() <-chan privproto.Event {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.eventDone == nil && !c.closed {
		c.eventDone = make(chan struct{})
		go c.runEvents(c.lifecycle, c.eventDone)
	}
	return c.events
}

func (c *SocketClient) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	done := c.eventDone
	c.mu.Unlock()
	c.cancel()
	if done != nil {
		<-done
	}
	close(c.events)
	return nil
}
