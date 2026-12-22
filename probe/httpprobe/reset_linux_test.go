//go:build linux

package httpprobe

import (
	"context"
	"fmt"
	"net"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"go.cloud.me/test-agent/proto"
)

// resetTaken waits until the kernel has taken the peer's reset of c: the
// socket is closed (TCP_INFO state TCP_CLOSE). TCP_INFO, unlike SO_ERROR,
// leaves the pending error for the next read or write.
func resetTaken(t *testing.T, c net.Conn) {
	t.Helper()
	sc, ok := c.(syscall.Conn)
	if !ok {
		t.Errorf("connection %T has no file descriptor", c)
		return
	}
	rc, err := sc.SyscallConn()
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

// resetBeforeWrite starts a server that resets every connection as soon as
// it is accepted, and makes the probe wait, once connected, until that reset
// has reached its socket: the client has written nothing yet.
func resetBeforeWrite(t *testing.T) uint16 {
	gone := make(chan struct{})
	var once sync.Once
	port := rawServer(t, func(c *net.TCPConn) { reset(c); once.Do(func() { close(gone) }) })
	afterConnect = func(c net.Conn) {
		<-gone
		resetTaken(t, c)
	}
	t.Cleanup(func() { afterConnect = nil })
	return port
}

// A connection the peer reset before the probe wrote anything on it was reset
// in the connect phase: connect_failed / conn_reset, the same as a reset the
// dial itself sees. Nothing of the TLS handshake was sent, so it is never
// tls_reset (which the center's encrypted DNS verdict reads as SNI filtering),
// and for plain HTTP nothing of the request.
func TestResetBeforeAnythingWasWritten(t *testing.T) {
	for _, scheme := range []string{"https", "http"} {
		port := resetBeforeWrite(t)
		res, st, code, reason := explain(t, context.Background(), testEnv(t, nil, nil), params(fmt.Sprintf("%s://127.0.0.1:%d/", scheme, port)))
		wantReason(t, scheme, st, code, reason, proto.StatusFailed, proto.CodeConnectFailed, proto.ReasonConnReset)
		if res == nil || res.RemoteIP != "127.0.0.1" || res.Timing.ConnectMs <= 0 {
			t.Errorf("%s: partial result %+v", scheme, res)
		}
		valid(t, "result-http.json", res)
	}
}
