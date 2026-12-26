//go:build linux

package tlsprobe

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/netip"
	"syscall"
	"testing"
	"time"

	"go.cloud.me/test-agent/internal/testcert"
	"go.cloud.me/test-agent/proto"
)

// A server that lets the first connection in and drops the packets of the next ones, as a rate limit of a firewall does,
// has still been inspected: the version checks end before the task and are unknown. The server here is one whose queue
// of connections is full; Linux drops the SYN then.
func TestRunDroppedConnections(t *testing.T) {
	prev := softMarginOf
	t.Cleanup(func() { softMarginOf = prev })
	softMarginOf = func(start, dl time.Time) time.Duration { return dl.Sub(start) / 2 } // room a busy host cannot miss
	ca := testcert.NewCA(t)
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	rc, err := ln.(*net.TCPListener).SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var lerr error
	if err := rc.Control(func(fd uintptr) { lerr = syscall.Listen(int(fd), 0) }); err != nil || lerr != nil {
		t.Fatal(err, lerr)
	}
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		waiting, err := net.Dial("tcp4", ln.Addr().String()) // nobody accepts it: the queue is full
		if err != nil {
			t.Error(err)
			return
		}
		defer waiting.Close()
		if extra, err := net.DialTimeout("tcp4", ln.Addr().String(), 300*time.Millisecond); err == nil {
			extra.Close()
			t.Error("the queue takes more connections: the test shows nothing")
		}
		s := tls.Server(c, tlsCfg(ca.Leaf(t, time.Time{}, time.Time{}, "tls.test"), tls.VersionTLS10, tls.VersionTLS13))
		if s.Handshake() == nil {
			_, _ = io.Copy(io.Discard, s)
		}
		time.Sleep(4 * time.Second) // the queue stays full
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	res, err := Run(ctx, testEnv(t, ca.Pool), params(netip.MustParseAddrPort(ln.Addr().String()).Port()))
	if err != nil || ctx.Err() != nil || res.TLS == nil || res.TLS.Version != "TLS 1.3" {
		t.Fatalf("%+v, %v, the task's time: %v", res, err, ctx.Err())
	}
	if len(res.Versions) != len(proto.TLSVersions()) {
		t.Fatalf("versions %+v", res.Versions)
	}
	for i, v := range res.Versions {
		want := proto.TLSSupportUnknown
		if v.Version == "TLS 1.3" {
			want = proto.TLSSupportYes
		}
		if v.Support != want || i == 1 && v.Reason != proto.ReasonConnectTimeout {
			t.Errorf("%+v, want %s", v, want)
		}
	}
}
