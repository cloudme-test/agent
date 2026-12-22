//go:build linux && netlab

package netlab

import (
	"errors"
	"net"
	"net/netip"
	"syscall"
	"testing"
	"time"
)

func connectRTT(t *testing.T, addr string) time.Duration {
	t.Helper()
	t0 := time.Now()
	c, err := net.DialTimeout("tcp", addr, 3*time.Second)
	d := time.Since(t0)
	if err == nil {
		c.Close()
	} else if !errors.Is(err, syscall.ECONNREFUSED) {
		t.Fatalf("connect %s: %v", addr, err)
	}
	return d
}

func TestDelayPorts(t *testing.T) {
	delayed, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer delayed.Close()
	plain, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer plain.Close()
	DelayPorts(t, 20*time.Millisecond, delayed.Addr().(*net.TCPAddr).Port)
	if d := connectRTT(t, delayed.Addr().String()); d < 38*time.Millisecond || d > 60*time.Millisecond {
		t.Fatalf("delayed connect took %v, want about 40 ms", d)
	}
	if d := connectRTT(t, plain.Addr().String()); d > 10*time.Millisecond {
		t.Fatalf("other port delayed too: %v", d)
	}
}

func TestChain(t *testing.T) {
	c := NewChain(t, 2, 15*time.Millisecond)
	if len(c.Routers) != 2 || c.Routers[0] != netip.MustParseAddr("10.231.0.2") || c.Target != netip.MustParseAddr("10.231.2.2") {
		t.Fatalf("chain = %+v", c)
	}
	// Port 9 is closed on the target: the RST comes back after one round trip.
	if d := connectRTT(t, netip.AddrPortFrom(c.Target, 9).String()); d < 28*time.Millisecond || d > 60*time.Millisecond {
		t.Fatalf("connect to target took %v, want about 30 ms", d)
	}
	if c.Target6.IsValid() {
		connectRTT(t, netip.AddrPortFrom(c.Target6, 9).String())
	} else {
		t.Log("IPv6 could not be enabled in this container; IPv6 chain parts are skipped")
	}
}
