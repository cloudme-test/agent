package httpprobe

import (
	"bufio"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"go.cloud.me/test-agent/internal/testcert"
	"go.cloud.me/test-agent/probe/core"
	"go.cloud.me/test-agent/proto"
)

// rawServer accepts TCP connections on 127.0.0.1 and hands each one to fn on
// its own goroutine; it returns the port. Connections and listener close
// when the test ends.
func rawServer(t *testing.T, fn func(c *net.TCPConn)) uint16 {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				fn(c.(*net.TCPConn))
			}()
		}
	}()
	return netip.MustParseAddrPort(ln.Addr().String()).Port()
}

// reset aborts c with a TCP RST (SO_LINGER 0), what an on-path filter sends.
func reset(c *net.TCPConn) {
	_ = c.SetLinger(0)
	_ = c.Close()
}

// readClientHello reads the first TLS record (the ClientHello) and drains
// anything else the client sent, so that a Close afterwards sends a FIN and
// not the RST a socket with unread data would send.
func readClientHello(t *testing.T, c *net.TCPConn) {
	hdr := make([]byte, 5)
	if _, err := io.ReadFull(c, hdr); err != nil {
		t.Errorf("server: read record header: %v", err)
		return
	}
	if hdr[0] != 22 { // handshake
		t.Errorf("server: first record type %d, want a TLS handshake", hdr[0])
	}
	if _, err := io.CopyN(io.Discard, c, int64(hdr[3])<<8|int64(hdr[4])); err != nil {
		t.Errorf("server: read ClientHello: %v", err)
	}
	drain(c)
}

// readRequest reads one HTTP/1.1 request head (GET or HEAD, no body) and
// drains what follows, like readClientHello.
func readRequest(t *testing.T, c *net.TCPConn) {
	br := bufio.NewReader(c)
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			t.Errorf("server: read request: %v", err)
			return
		}
		if line == "\r\n" {
			break
		}
	}
	drain(c)
}

func drain(c *net.TCPConn) {
	_ = c.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
	_, _ = io.Copy(io.Discard, c)
	_ = c.SetReadDeadline(time.Time{})
}

// hold keeps c open, answering nothing, until the client goes away.
func hold(c *net.TCPConn) {
	_, _ = io.Copy(io.Discard, c)
}

// explain runs the probe and returns what the executor would report.
func explain(t *testing.T, ctx context.Context, env Env, p proto.HTTPParams) (*proto.HTTPResult, proto.Status, proto.ErrorCode, proto.FailReason) {
	t.Helper()
	res, err := Run(ctx, env, p)
	if err == nil {
		t.Fatalf("%s: no error, result %+v", p.URL, res)
	}
	st, code, reason := core.Explain(ctx, err, proto.CodeHTTPFailed)
	return res, st, code, reason
}

func wantReason(t *testing.T, name string, st proto.Status, code proto.ErrorCode, reason proto.FailReason,
	wst proto.Status, wcode proto.ErrorCode, wreason proto.FailReason) {
	t.Helper()
	if st != wst || code != wcode || reason != wreason {
		t.Errorf("%s: %s/%s/%q, want %s/%s/%q", name, st, code, reason, wst, wcode, wreason)
	}
}

// TestReasonTLSReset is the SNI-filtering case: TCP connects, then the peer
// resets the connection during the TLS handshake. The code stays http_failed;
// the reason says what happened.
func TestReasonTLSReset(t *testing.T) {
	for _, c := range []struct {
		name  string
		serve func(*testing.T, *net.TCPConn)
	}{
		// The server has the ClientHello before it resets. A reset before the
		// client wrote it is no reset of the handshake
		// (TestResetBeforeAnythingWasWritten).
		{"after the ClientHello", func(t *testing.T, c *net.TCPConn) { readClientHello(t, c); reset(c) }},
	} {
		port := rawServer(t, func(conn *net.TCPConn) { c.serve(t, conn) })
		res, st, code, reason := explain(t, context.Background(), testEnv(t, nil, nil), params(fmt.Sprintf("https://127.0.0.1:%d/", port)))
		wantReason(t, c.name, st, code, reason, proto.StatusFailed, proto.CodeHTTPFailed, proto.ReasonTLSReset)
		if res == nil || res.RemoteIP != "127.0.0.1" || res.Timing.ConnectMs <= 0 {
			t.Errorf("%s: partial result %+v", c.name, res)
		}
		valid(t, "result-http.json", res)
	}
}

func TestReasonTLSClosed(t *testing.T) {
	port := rawServer(t, func(c *net.TCPConn) { readClientHello(t, c) }) // then Close: a FIN
	_, st, code, reason := explain(t, context.Background(), testEnv(t, nil, nil), params(fmt.Sprintf("https://127.0.0.1:%d/", port)))
	wantReason(t, "closed in the handshake", st, code, reason, proto.StatusFailed, proto.CodeHTTPFailed, proto.ReasonTLSClosed)
}

// The task's deadline ends a handshake the server never answers: the result
// is timeout/timeout as before, and the reason names the TLS phase.
func TestReasonTLSTimeout(t *testing.T) {
	port := rawServer(t, func(c *net.TCPConn) { readClientHello(t, c); hold(c) })
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	_, st, code, reason := explain(t, ctx, testEnv(t, nil, nil), params(fmt.Sprintf("https://127.0.0.1:%d/", port)))
	wantReason(t, "silent handshake", st, code, reason, proto.StatusTimeout, proto.CodeTimeout, proto.ReasonTLSTimeout)
}

// A server that answers the ClientHello with something that is not TLS.
func TestReasonTLSHandshakeFailed(t *testing.T) {
	port := rawServer(t, func(c *net.TCPConn) {
		readClientHello(t, c)
		_, _ = io.WriteString(c, "HTTP/1.1 400 Bad Request\r\nContent-Length: 0\r\n\r\n")
		hold(c)
	})
	_, st, code, reason := explain(t, context.Background(), testEnv(t, nil, nil), params(fmt.Sprintf("https://127.0.0.1:%d/", port)))
	wantReason(t, "not TLS", st, code, reason, proto.StatusFailed, proto.CodeTLSFailed, proto.ReasonTLSHandshakeFailed)
}

func TestReasonTLSCertInvalid(t *testing.T) {
	ca := testcert.NewCA(t)
	_, port := tlsServer(t, ca)
	r := newResolver(map[string][]string{"site.test": {"127.0.0.1"}, "other.test": {"127.0.0.1"}})
	for _, c := range []struct{ name, url string }{
		{"unknown authority", fmt.Sprintf("https://site.test:%d/", port)},
		{"wrong host", fmt.Sprintf("https://other.test:%d/", port)},
	} {
		roots := ca.Pool
		if c.name == "unknown authority" {
			roots = testcert.NewCA(t).Pool
		}
		_, st, code, reason := explain(t, context.Background(), testEnv(t, r, roots), params(c.url))
		wantReason(t, c.name, st, code, reason, proto.StatusFailed, proto.CodeTLSFailed, proto.ReasonTLSCertInvalid)
	}
}

// http_version "2" against a server without h2 is http_failed without a
// reason: the handshake did not fail for a network reason.
func TestReasonNoH2HasNoReason(t *testing.T) {
	ca := testcert.NewCA(t)
	r := newResolver(map[string][]string{"site.test": {"127.0.0.1"}})
	for _, protos := range [][]string{nil, {"http/1.1"}} {
		var served atomic.Int32
		p := params(fmt.Sprintf("https://site.test:%d/", tlsServerALPN(t, ca, protos, &served)))
		p.HTTPVersion = "2"
		_, st, code, reason := explain(t, context.Background(), testEnv(t, r, ca.Pool), p)
		wantReason(t, fmt.Sprintf("ALPN %v", protos), st, code, reason, proto.StatusFailed, proto.CodeHTTPFailed, "")
	}
}

func TestReasonConnectRefused(t *testing.T) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	for _, scheme := range []string{"http", "https"} {
		_, st, code, reason := explain(t, context.Background(), testEnv(t, nil, nil), params(scheme+"://"+addr+"/"))
		wantReason(t, scheme, st, code, reason, proto.StatusFailed, proto.CodeConnectRefused, proto.ReasonConnectRefused)
	}
}

// A TLS error after the handshake (here a record that does not authenticate,
// in the middle of the body) is not a TLS handshake failure: the result is
// http_failed as before, without a reason.
func TestReasonTLSErrorAfterHandshake(t *testing.T) {
	ca := testcert.NewCA(t)
	cert := ca.Leaf(t, time.Time{}, time.Time{}, "site.test", "127.0.0.1")
	port := rawServer(t, func(c *net.TCPConn) {
		tc := tls.Server(c, &tls.Config{Certificates: []tls.Certificate{cert}, NextProtos: []string{"http/1.1"}})
		if err := tc.Handshake(); err != nil {
			t.Errorf("server: handshake: %v", err)
			return
		}
		br := bufio.NewReader(tc)
		for {
			line, err := br.ReadString('\n')
			if err != nil {
				t.Errorf("server: read request: %v", err)
				return
			}
			if line == "\r\n" {
				break
			}
		}
		if _, err := io.WriteString(tc, "HTTP/1.1 200 OK\r\nContent-Length: 1000\r\n\r\n"+strings.Repeat("x", 10)); err != nil {
			t.Errorf("server: write: %v", err)
			return
		}
		// An application data record the client cannot decrypt, written
		// past the TLS layer.
		_, _ = c.Write(append([]byte{23, 3, 3, 0, 32}, make([]byte, 32)...))
		hold(c)
	})
	r := newResolver(map[string][]string{"site.test": {"127.0.0.1"}})
	res, st, code, reason := explain(t, context.Background(), testEnv(t, r, ca.Pool), params(fmt.Sprintf("https://site.test:%d/", port)))
	wantReason(t, "bad record mid-body", st, code, reason, proto.StatusFailed, proto.CodeHTTPFailed, "")
	if res == nil || res.Status != 200 || res.BodyBytes != 10 {
		t.Errorf("partial result %+v", res)
	}
}

// A reset after the request was sent is not a TLS reset.
func TestReasonConnReset(t *testing.T) {
	port := rawServer(t, func(c *net.TCPConn) { readRequest(t, c); reset(c) })
	res, st, code, reason := explain(t, context.Background(), testEnv(t, nil, nil), params(fmt.Sprintf("http://127.0.0.1:%d/", port)))
	wantReason(t, "reset after the request", st, code, reason, proto.StatusFailed, proto.CodeHTTPFailed, proto.ReasonConnReset)
	if res == nil || res.RemoteIP != "127.0.0.1" {
		t.Errorf("partial result %+v", res)
	}
}

func TestReasonConnClosed(t *testing.T) {
	port := rawServer(t, func(c *net.TCPConn) { readRequest(t, c) }) // then Close: a FIN, no response
	_, st, code, reason := explain(t, context.Background(), testEnv(t, nil, nil), params(fmt.Sprintf("http://127.0.0.1:%d/", port)))
	wantReason(t, "closed before a response", st, code, reason, proto.StatusFailed, proto.CodeHTTPFailed, proto.ReasonConnClosed)

	// The response starts, then the connection closes in the middle of the body.
	port = rawServer(t, func(c *net.TCPConn) {
		readRequest(t, c)
		_, _ = io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Length: 1000\r\n\r\n"+strings.Repeat("x", 10))
	})
	res, st, code, reason := explain(t, context.Background(), testEnv(t, nil, nil), params(fmt.Sprintf("http://127.0.0.1:%d/", port)))
	wantReason(t, "body cut short", st, code, reason, proto.StatusFailed, proto.CodeHTTPFailed, proto.ReasonConnClosed)
	if res == nil || res.Status != 200 || res.BodyBytes != 10 {
		t.Errorf("body cut short: partial result %+v", res)
	}
}

func TestReasonHTTPTimeout(t *testing.T) {
	port := rawServer(t, func(c *net.TCPConn) { readRequest(t, c); hold(c) })
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	_, st, code, reason := explain(t, ctx, testEnv(t, nil, nil), params(fmt.Sprintf("http://127.0.0.1:%d/", port)))
	wantReason(t, "no response", st, code, reason, proto.StatusTimeout, proto.CodeTimeout, proto.ReasonHTTPTimeout)
}

// slowResolver answers nothing until the lookup's context ends.
type slowResolver struct{}

func (slowResolver) LookupNetIP(ctx context.Context, _, host string) ([]netip.Addr, error) {
	<-ctx.Done()
	return nil, &net.DNSError{Err: "i/o timeout", Name: host, IsTimeout: true, UnwrapErr: ctx.Err()}
}

func TestReasonDNS(t *testing.T) {
	_, st, code, reason := explain(t, context.Background(), testEnv(t, newResolver(map[string][]string{}), nil), params("http://nx.test/"))
	wantReason(t, "no such host", st, code, reason, proto.StatusFailed, proto.CodeDNSFailed, proto.ReasonDNSNotFound)

	v6 := testEnv(t, newResolver(map[string][]string{"v4only.test": {"127.0.0.1"}}), nil)
	v6.Family = 6
	_, st, code, reason = explain(t, context.Background(), v6, params("http://v4only.test/"))
	wantReason(t, "no address of the family", st, code, reason, proto.StatusFailed, proto.CodeDNSFailed, proto.ReasonDNSNoAddress)

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	_, st, code, reason = explain(t, ctx, testEnv(t, slowResolver{}, nil), params("http://slow.test/"))
	wantReason(t, "resolver silent until the deadline", st, code, reason, proto.StatusTimeout, proto.CodeTimeout, proto.ReasonDNSTimeout)
}

// A redirect hop fails on its own phase: the first hop's success does not
// leak into the reason of the second.
func TestReasonOnRedirectHop(t *testing.T) {
	target := rawServer(t, func(c *net.TCPConn) { readClientHello(t, c); reset(c) })
	first := rawServer(t, func(c *net.TCPConn) {
		readRequest(t, c)
		_, _ = fmt.Fprintf(c, "HTTP/1.1 302 Found\r\nLocation: https://127.0.0.1:%d/\r\nContent-Length: 0\r\nConnection: close\r\n\r\n", target)
	})
	p := params(fmt.Sprintf("http://127.0.0.1:%d/", first))
	p.MaxRedirects = 3
	res, st, code, reason := explain(t, context.Background(), testEnv(t, nil, nil), p)
	wantReason(t, "second hop reset in TLS", st, code, reason, proto.StatusFailed, proto.CodeHTTPFailed, proto.ReasonTLSReset)
	if res == nil || len(res.Hops) != 1 {
		t.Errorf("partial result %+v", res)
	}
}
