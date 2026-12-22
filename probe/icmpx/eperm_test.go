package icmpx

import (
	"net"
	"net/netip"
	"syscall"
	"testing"
	"time"

	"go.cloud.me/test-agent/probe/rxstamp"
)

// failSock refuses the first fails writes with err.
type failSock struct {
	fails  int
	err    error
	writes int
}

func (s *failSock) writeTo([]byte, net.Addr) error {
	s.writes++
	if s.writes <= s.fails {
		return s.err
	}
	return nil
}
func (s *failSock) setTTL(int, int) error { return nil }
func (s *failSock) read([]byte) (int, netip.Addr, time.Time, time.Time, bool, error) {
	return 0, netip.Addr{}, time.Time{}, time.Time{}, false, net.ErrClosed
}
func (s *failSock) hook(h readHooks)               { h.parked() }
func (s *failSock) queued() (int, error)           { return 0, ErrSyncUnsupported }
func (s *failSock) lastRead() readInfo             { return readInfo{} }
func (s *failSock) clockSteady() bool              { return false }
func (s *failSock) enableStamps(rxstamp.Mode) bool { return false }
func (s *failSock) close() error                   { return nil }

// A ping-socket send refused with EPERM is retried once, 50 ms later, and
// counted; a second refusal is returned; raw sockets and other errors are
// not retried.
func TestPingSendEPERMRetry(t *testing.T) {
	dst := netip.MustParseAddr("192.0.2.1")
	before := PingEPERMRetries()
	s := &failSock{fails: 1, err: syscall.EPERM}
	start := time.Now()
	at, err := newConn(s, 4, ModePing).sendEcho(dst, 1, 0, nil)
	if err != nil || s.writes != 2 || at.Sub(start) < epermRetryAfter || PingEPERMRetries() != before+1 {
		t.Fatalf("one EPERM: err %v, %d writes, send time %v after the start, %d retries", err, s.writes, at.Sub(start), PingEPERMRetries()-before)
	}
	s = &failSock{fails: 2, err: syscall.EPERM}
	if _, err := newConn(s, 4, ModePing).sendEcho(dst, 1, 0, nil); err == nil || s.writes != 2 {
		t.Fatalf("two EPERMs: err %v, %d writes", err, s.writes)
	}
	for name, c := range map[string]*failSock{"raw socket": {fails: 1, err: syscall.EPERM}, "other error": {fails: 1, err: syscall.ENETUNREACH}} {
		mode := ModePing
		if name == "raw socket" {
			mode = ModeRaw
		}
		if _, err := newConn(c, 4, mode).sendEcho(dst, 1, 0, nil); err == nil || c.writes != 1 {
			t.Fatalf("%s: err %v, %d writes", name, err, c.writes)
		}
	}
}
