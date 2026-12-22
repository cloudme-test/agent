//go:build linux

package rxstamp

import (
	"net"
	"testing"
	"time"
)

// On a real kernel (3.15 or later: the CI hosts, every OpenWrt image of the
// exec tests) a loopback connect has the kernel's round trip, within the
// agent's own time for it; anything that is not a TCP socket has none.
func TestConnectRTT(t *testing.T) {
	if !rttKernel() {
		t.Fatal("kernel older than 3.15 (no microsecond RTT): the CI hosts and the OpenWrt guests have newer ones")
	}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	for i := range 5 {
		start := time.Now()
		c, err := net.Dial("tcp4", l.Addr().String())
		user := time.Since(start)
		if err != nil {
			t.Fatal(err)
		}
		us, ok := ConnectRTT(c, user)
		c.Close()
		if !ok || us < 1 || time.Duration(us)*time.Microsecond > user+time.Microsecond {
			t.Fatalf("connect %d: kernel %d µs (ok %v), agent %v", i, us, ok, user)
		}
		t.Logf("connect %d: kernel %d µs, agent %v", i, us, user)
	}
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	u, err := net.Dial("udp4", pc.LocalAddr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer u.Close()
	if us, ok := ConnectRTT(u, time.Second); ok {
		t.Fatalf("a UDP socket gave a TCP round trip: %d µs", us)
	}
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	if _, ok := ConnectRTT(a, time.Second); ok {
		t.Fatal("a pipe gave a TCP round trip")
	}
}
