package icmpx

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync"
	"testing"
	"time"

	"go.cloud.me/test-agent/probe/rxstamp"
)

// idleSock is a socket that receives nothing until it is closed and cannot
// tell what the kernel queued, as the sockets outside Linux.
type idleSock struct {
	once   sync.Once
	closed chan struct{}
}

func (s *idleSock) writeTo([]byte, net.Addr) error { return nil }
func (s *idleSock) setTTL(int, int) error          { return nil }
func (s *idleSock) read([]byte) (int, netip.Addr, time.Time, time.Time, bool, error) {
	<-s.closed
	return 0, netip.Addr{}, time.Time{}, time.Time{}, false, net.ErrClosed
}
func (s *idleSock) hook(h readHooks)               { h.parked() }
func (s *idleSock) queued() (int, error)           { return 0, ErrSyncUnsupported }
func (s *idleSock) lastRead() readInfo             { return readInfo{} }
func (s *idleSock) clockSteady() bool              { return false }
func (s *idleSock) enableStamps(rxstamp.Mode) bool { return false }
func (s *idleSock) close() error {
	s.once.Do(func() { close(s.closed) })
	return nil
}

// TestSyncUnsupported: a socket that cannot tell what the kernel queued
// makes Sync say so at once (the caller then waits as before v1.5), and a
// closed Demux makes it return net.ErrClosed.
func TestSyncUnsupported(t *testing.T) {
	d := NewDemux(newConn(&idleSock{closed: make(chan struct{})}, 4, ModeRaw), netip.MustParseAddr("192.0.2.1"))
	if err := d.Sync(context.Background()); !errors.Is(err, ErrSyncUnsupported) {
		t.Fatalf("Sync = %v, want ErrSyncUnsupported", err)
	}
	d.Close()
	if err := d.Sync(context.Background()); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("Sync after Close = %v, want net.ErrClosed", err)
	}
}

// scriptSock is a socket whose queue never drains (queued is always 1) and
// whose messages come from msgs with the arrival stamps given there.
type scriptSock struct {
	msgs   chan int64 // arrival stamps (arrivalClock) of messages that answer nothing
	steady bool
	hooks  readHooks
	last   readInfo
	once   sync.Once
	closed chan struct{}
}

func newScriptSock(steady bool) *scriptSock {
	return &scriptSock{msgs: make(chan int64), steady: steady, closed: make(chan struct{})}
}

func (s *scriptSock) writeTo([]byte, net.Addr) error { return nil }
func (s *scriptSock) setTTL(int, int) error          { return nil }
func (s *scriptSock) read(b []byte) (int, netip.Addr, time.Time, time.Time, bool, error) {
	s.hooks.begins()
	select {
	case a := <-s.msgs:
		s.last = readInfo{arrival: a}
		now := time.Now()
		return copy(b, "x"), netip.MustParseAddr("192.0.2.9"), now, now, false, nil
	case <-s.closed:
		s.hooks.tookNone()
		return 0, netip.Addr{}, time.Time{}, time.Time{}, false, net.ErrClosed
	}
}
func (s *scriptSock) hook(h readHooks)               { s.hooks = h; h.parked() }
func (s *scriptSock) queued() (int, error)           { return 1, nil }
func (s *scriptSock) lastRead() readInfo             { return s.last }
func (s *scriptSock) clockSteady() bool              { return s.steady }
func (s *scriptSock) enableStamps(rxstamp.Mode) bool { return false }
func (s *scriptSock) close() error {
	s.once.Do(func() { close(s.closed) })
	return nil
}

// TestSyncDoneByALaterArrival: on a queue that never drains, Sync is done
// once the reader has handed on a message that arrived after Sync began (its
// kernel stamp is later), but only while the real-time clock was never set
// (a step back could make an older message look later), and not for a
// message stamped before Sync began.
func TestSyncDoneByALaterArrival(t *testing.T) {
	for _, c := range []struct {
		name    string
		steady  bool
		arrival time.Duration // from Sync's start
		done    bool
	}{
		{"later arrival, steady clock", true, time.Hour, true},
		{"later arrival, the clock was set", false, time.Hour, false},
		{"earlier arrival", true, -time.Hour, false},
	} {
		s := newScriptSock(c.steady)
		d := NewDemux(newConn(s, 4, ModeRaw), netip.MustParseAddr("192.0.2.1"))
		// A Sync that must finish gets 10 s, far more than it needs whatever the
		// host's load; one that must not finish is stopped by a short deadline,
		// which it can never beat.
		wait := 50 * time.Millisecond
		if c.done {
			wait = 10 * time.Second
		}
		ctx, cancel := context.WithTimeout(context.Background(), wait)
		began := time.Now()
		synced := make(chan error, 1)
		go func() { synced <- d.Sync(ctx) }()
		s.msgs <- arrivalClock(began.Add(c.arrival)) // handed on while Sync waits
		err := <-synced
		cancel()
		d.Close()
		if c.done && err != nil {
			t.Errorf("%s: Sync = %v, want done", c.name, err)
		}
		if !c.done && !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("%s: Sync = %v, want it to wait until its deadline", c.name, err)
		}
	}
}
