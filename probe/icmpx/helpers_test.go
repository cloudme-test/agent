package icmpx

import (
	"net/netip"
	"testing"
	"time"
)

// loopback is the loopback address of family fam.
func loopback(fam int) netip.Addr {
	if fam == 6 {
		return netip.IPv6Loopback()
	}
	return netip.MustParseAddr("127.0.0.1")
}

// hold stops the reader at one point until released.
type hold struct {
	entered chan struct{} // a value each time the reader stops
	release chan struct{}
	done    bool
}

func newHold() *hold { return &hold{entered: make(chan struct{}, 64), release: make(chan struct{})} }

func (h *hold) wait() {
	select {
	case h.entered <- struct{}{}:
	default:
	}
	<-h.release
}

// let releases the reader for good (once; on the test's goroutine).
func (h *hold) let() {
	if !h.done {
		h.done = true
		close(h.release)
	}
}

// waitUntil fails the test unless ok becomes true within 5 s.
func waitUntil(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !ok(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%s: not within 5 s", what)
		}
	}
}

// echoStamped sends one echo through d and returns the packet and its send time.
func echoStamped(t *testing.T, d *Demux, seq int, timeout time.Duration) (Packet, time.Time, bool) {
	t.Helper()
	k := d.EchoKey(seq)
	ch := d.Register(k)
	defer d.Unregister(k)
	sent, err := d.SendEcho(seq, 0, make([]byte, 56))
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	select {
	case p := <-ch:
		return p, sent, true
	case <-time.After(timeout):
		return Packet{}, sent, false
	}
}
