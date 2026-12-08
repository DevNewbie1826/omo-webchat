//go:build unix || darwin || linux

package privhelper

import (
	"net"
	"testing"
	"time"
)

type testReconnectClock struct {
	created chan *testReconnectTimer
}

type testReconnectTimer struct {
	delay time.Duration
	ch    chan time.Time
}

func newTestReconnectClock() *testReconnectClock {
	return &testReconnectClock{created: make(chan *testReconnectTimer, 4)}
}

func (c *testReconnectClock) NewTimer(delay time.Duration) reconnectTimer {
	timer := &testReconnectTimer{delay: delay, ch: make(chan time.Time, 1)}
	c.created <- timer
	return timer
}

func (t *testReconnectTimer) C() <-chan time.Time { return t.ch }
func (t *testReconnectTimer) Stop() bool          { return true }

func TestClient_Events_resets_backoff_after_successful_resubscription(t *testing.T) {
	listener, path := listenSupervisor(t)
	defer listener.Close()
	accepted := make(chan *net.UnixConn, 2)
	go func() {
		for range 2 {
			conn, err := listener.AcceptUnix()
			if err != nil {
				return
			}
			accepted <- conn
		}
	}()
	clock := newTestReconnectClock()
	client := NewClientWithConfig(path, Config{
		ReconnectInitial: time.Millisecond,
		ReconnectMax:     8 * time.Millisecond,
		clock:            clock,
	})
	defer client.Close()
	client.Events()

	first := receiveConn(t, accepted)
	assertSubscribe(t, first)
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	firstDelay := receiveReconnectTimer(t, clock.created)
	if firstDelay.delay != time.Millisecond {
		t.Fatalf("first reconnect delay = %s, want 1ms", firstDelay.delay)
	}
	firstDelay.ch <- time.Now()

	second := receiveConn(t, accepted)
	assertSubscribe(t, second)
	if err := second.Close(); err != nil {
		t.Fatal(err)
	}
	secondDelay := receiveReconnectTimer(t, clock.created)
	if secondDelay.delay != time.Millisecond {
		t.Fatalf("delay after successful resubscription = %s, want 1ms", secondDelay.delay)
	}
}

func receiveReconnectTimer(t *testing.T, timers <-chan *testReconnectTimer) *testReconnectTimer {
	t.Helper()
	select {
	case timer := <-timers:
		return timer
	case <-time.After(time.Second):
		t.Fatal("event client did not schedule reconnect")
		return nil
	}
}
