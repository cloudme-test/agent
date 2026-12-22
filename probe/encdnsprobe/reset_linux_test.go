//go:build linux

package encdnsprobe

import (
	"context"
	"fmt"
	"io"
	"net"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"go.cloud.me/test-agent/proto"
)

// resettingServer accepts TCP connections and resets each one (SO_LINGER 0,
// what an on-path filter sends): after reading the client's first TLS record
// (the ClientHello) when afterHello is set, else at once. Without afterHello
// the probe waits, once connected, until the reset has reached its socket
// (afterConnect): it has written nothing then.
func resettingServer(t *testing.T, afterHello bool) uint16 {
	t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	gone := make(chan struct{})
	var once sync.Once
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func(c *net.TCPConn) {
				if afterHello {
					hdr := make([]byte, 5)
					if _, err := io.ReadFull(c, hdr); err == nil && hdr[0] == 22 {
						_, _ = io.CopyN(io.Discard, c, int64(hdr[3])<<8|int64(hdr[4]))
					}
				}
				_ = c.SetLinger(0)
				_ = c.Close()
				once.Do(func() { close(gone) })
			}(c.(*net.TCPConn))
		}
	}()
	if !afterHello {
		afterConnect = func(c net.Conn) {
			<-gone
			resetTaken(t, c)
		}
		t.Cleanup(func() { afterConnect = nil })
	}
	return uint16(l.Addr().(*net.TCPAddr).Port)
}

// resetTaken waits until the kernel has taken the peer's reset of c (TCP_INFO
// state TCP_CLOSE; unlike SO_ERROR it leaves the error for the next write).
func resetTaken(t *testing.T, c net.Conn) {
	t.Helper()
	rc, err := c.(syscall.Conn).SyscallConn()
	if err != nil {
		t.Error(err)
		return
	}
	const tcpClose = 7 // include/net/tcp_states.h
	for end := time.Now().Add(2 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
		state := -1
		_ = rc.Control(func(fd uintptr) {
			if info, err := unix.GetsockoptTCPInfo(int(fd), unix.IPPROTO_TCP, unix.TCP_INFO); err == nil {
				state = int(info.State)
			}
		})
		if state == tcpClose {
			return
		}
	}
	t.Error("the client never saw the server's reset")
}

// A reset is tls_reset (the center's verdict sni_reset: blocked) only when the
// ClientHello, with its SNI, was written before it. A reset before the probe
// wrote anything on the connection is connect_failed / conn_reset, as a reset
// the dial itself sees: whatever reset the connection, it did not see the
// name.
func TestResetBeforeAndAfterTheClientHello(t *testing.T) {
	env := testEnv(t, newResolver(nil), nil)
	for _, c := range []struct {
		name       string
		afterHello bool
		code       proto.ErrorCode // DoT, DoH (the fallbacks the executor uses)
		reason     proto.FailReason
	}{
		{"after the ClientHello", true, "", proto.ReasonTLSReset},
		{"before anything was written", false, proto.CodeConnectFailed, proto.ReasonConnReset},
	} {
		dotCode, dohCode := c.code, c.code
		if c.code == "" {
			dotCode, dohCode = proto.CodeDNSFailed, proto.CodeHTTPFailed
		}
		res, err := DoT(context.Background(), env, dotParams("127.0.0.1", resettingServer(t, c.afterHello), 1))
		wantReason(t, "dot "+c.name, context.Background(), err, proto.CodeDNSFailed, proto.StatusFailed, dotCode, c.reason)
		if res == nil || res.Server.IP != "127.0.0.1" || len(res.Queries) != 0 || res.Timing.ConnectMs <= 0 {
			t.Errorf("dot %s: partial result %+v", c.name, res)
		}
		valid(t, "result-dot.json", res)

		url := fmt.Sprintf("https://127.0.0.1:%d/dns-query", resettingServer(t, c.afterHello))
		res, err = DoH(context.Background(), env, dohParams(url, "post", "auto", 1))
		wantReason(t, "doh "+c.name, context.Background(), err, proto.CodeHTTPFailed, proto.StatusFailed, dohCode, c.reason)
		if res == nil || res.Server.IP != "127.0.0.1" || len(res.Queries) != 0 {
			t.Errorf("doh %s: partial result %+v", c.name, res)
		}
		valid(t, "result-doh.json", res)
	}
}
