//go:build http3

package httpprobe

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quic-go/quic-go/http3"

	"go.cloud.me/test-agent/internal/testcert"
	"go.cloud.me/test-agent/netguard"
	"go.cloud.me/test-agent/netguard/netguardtest"
	"go.cloud.me/test-agent/probe/core"
	"go.cloud.me/test-agent/proto"
)

// h3Server serves h over HTTP/3 on a loopback UDP port, with a certificate
// for site.test and 127.0.0.1 signed by ca, until the test ends.
func h3Server(t *testing.T, ca *testcert.CA, h http.Handler) uint16 {
	t.Helper()
	udp, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	srv := &http3.Server{
		Handler: h,
		TLSConfig: http3.ConfigureTLSConfig(&tls.Config{
			Certificates: []tls.Certificate{ca.Leaf(t, time.Time{}, time.Time{}, "site.test", "127.0.0.1")},
		}),
	}
	go srv.Serve(udp)
	t.Cleanup(func() { srv.Close() })
	return netip.MustParseAddrPort(udp.LocalAddr().String()).Port()
}

func TestHTTP3(t *testing.T) {
	ca := testcert.NewCA(t)
	udp, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	srv := &http3.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, page) }),
		TLSConfig: http3.ConfigureTLSConfig(&tls.Config{
			Certificates: []tls.Certificate{ca.Leaf(t, time.Time{}, time.Time{}, "site.test", "127.0.0.1")},
		}),
	}
	go srv.Serve(udp)
	defer srv.Close()
	port := netip.MustParseAddrPort(udp.LocalAddr().String()).Port()
	r := newResolver(map[string][]string{"site.test": {"127.0.0.1"}})
	p := params(fmt.Sprintf("https://site.test:%d/", port))
	p.HTTPVersion = "3"
	res, err := Run(context.Background(), testEnv(t, r, ca.Pool), p)
	if err != nil {
		t.Fatal(err)
	}
	if res.Proto != "HTTP/3.0" || res.Status != 200 || res.TLS == nil || res.TLS.ALPN != "h3" || res.Title != "Hello & World" {
		t.Fatalf("h3 result = %+v", res)
	}
	// The body is read after doH3 returns; it must arrive whole.
	if res.BodyBytes != int64(len(page)) || res.BodySHA256 == "" || res.Truncated {
		t.Fatalf("h3 body: %d bytes, sha %q, truncated %v (want %d bytes)", res.BodyBytes, res.BodySHA256, res.Truncated, len(page))
	}
	if res.Timing.ConnectMs != 0 || res.Timing.TLSMs <= 0 || res.Timing.TotalMs <= 0 {
		t.Fatalf("h3 timing = %+v", res.Timing)
	}
	valid(t, "result-http.json", res)
	p.URL = "https://10.0.0.1/"
	if _, err := Run(context.Background(), testEnv(t, r, ca.Pool), p); !netguard.IsBlocked(err) {
		t.Fatalf("h3 to a private address: %v, want blocked", err)
	}
}

// TestHTTP3LargeBody: a body that spans many QUIC packets and several reads is
// still delivered whole after doH3 has returned, and HEAD (no body read at
// all) works and closes the connection.
func TestHTTP3LargeBody(t *testing.T) {
	ca := testcert.NewCA(t)
	body := bytes.Repeat([]byte("0123456789abcdef"), 64<<10) // 1 MiB
	port := h3Server(t, ca, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(body)
	}))
	r := newResolver(map[string][]string{"site.test": {"127.0.0.1"}})
	p := params(fmt.Sprintf("https://site.test:%d/", port))
	p.HTTPVersion = "3"
	res, err := Run(context.Background(), testEnv(t, r, ca.Pool), p)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(body)
	if res.Status != 200 || res.BodyBytes != int64(len(body)) || res.Truncated || res.BodySHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("large body: status %d, %d bytes, truncated %v, sha %s (want %d bytes, %x)",
			res.Status, res.BodyBytes, res.Truncated, res.BodySHA256, len(body), sum)
	}
	p.Method = "HEAD"
	res, err = Run(context.Background(), testEnv(t, r, ca.Pool), p)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != 200 || res.Proto != "HTTP/3.0" || res.BodyBytes != 0 || res.BodySHA256 != "" {
		t.Fatalf("HEAD result = %+v", res)
	}
}

// Over HTTP/3 too a body that stops ends the test after the wait for more of it. The QUIC
// handshake keeps the library's own limits.
func TestHTTP3BodyThatStops(t *testing.T) {
	ca := testcert.NewCA(t)
	port := h3Server(t, ca, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "data: 1\n\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	p := params(fmt.Sprintf("https://site.test:%d/", port))
	p.HTTPVersion = "3"
	w := core.Waits{Connect: long, Answer: long, Handshake: long, Body: 500 * time.Millisecond}
	env := testEnv(t, newResolver(map[string][]string{"site.test": {"127.0.0.1"}}), ca.Pool)
	res, took, st, code, why, _ := paced(t, t.Context(), env, p, w)
	wantReason(t, "a body that stops", st, code, why, proto.StatusTimeout, proto.CodeTimeout, proto.ReasonHTTPTimeout)
	within(t, "a body that stops", took, 500*time.Millisecond, 5*time.Second)
	if res == nil || res.Status != 200 || res.BodyBytes != 9 {
		t.Errorf("%+v", res)
	}
}

// TestHTTP3RedirectChain: hops over HTTP/3 are closed one by one and each is
// resolved and checked again; the final body arrives.
func TestHTTP3RedirectChain(t *testing.T) {
	ca := testcert.NewCA(t)
	port := h3Server(t, ca, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			http.Redirect(w, r, "/next", http.StatusFound)
			return
		}
		fmt.Fprint(w, page)
	}))
	r := newResolver(map[string][]string{"site.test": {"127.0.0.1"}})
	p := params(fmt.Sprintf("https://site.test:%d/", port))
	p.HTTPVersion, p.MaxRedirects = "3", 3
	res, err := Run(context.Background(), testEnv(t, r, ca.Pool), p)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != 200 || len(res.Hops) != 1 || res.Hops[0].Status != http.StatusFound || res.BodyBytes != int64(len(page)) ||
		res.URL != fmt.Sprintf("https://site.test:%d/next", port) {
		t.Fatalf("redirect result = %+v", res)
	}
	if r.count("site.test") != 1 || res.Timing.DNSClock != proto.DNSClockEarlier {
		t.Fatalf("lookups = %d, want 1; %+v", r.count("site.test"), res.Timing)
	}
	valid(t, "result-http.json", res)
}

// TestHTTP3NeedsHTTPS: HTTP/3 exists only over TLS, so with http_version "3" a
// URL that is not https, the first one or a redirect hop, ends the task as
// failed/http_failed before anything is sent, not even a DNS query for the
// hop.
func TestHTTP3NeedsHTTPS(t *testing.T) {
	ca := testcert.NewCA(t)
	var served atomic.Int32
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		served.Add(1)
		fmt.Fprint(w, page)
	}))
	defer plain.Close()
	plainPort := netip.MustParseAddrPort(plain.Listener.Addr().String()).Port()
	wantFailure := func(t *testing.T, err error) {
		t.Helper()
		var f *core.Failure
		if !errors.As(err, &f) || f.Status != proto.StatusFailed || f.Code != proto.CodeHTTPFailed ||
			!strings.Contains(err.Error(), "HTTP/3 needs an https URL") {
			t.Fatalf("err = %v, want failed/http_failed \"HTTP/3 needs an https URL\"", err)
		}
	}

	t.Run("first URL is http", func(t *testing.T) {
		r := newResolver(map[string][]string{"site.test": {"127.0.0.1"}})
		p := params(fmt.Sprintf("http://site.test:%d/", plainPort))
		p.HTTPVersion = "3"
		res, err := Run(context.Background(), testEnv(t, r, nil), p)
		wantFailure(t, err)
		if res != nil {
			t.Errorf("result = %+v, want nil: nothing was attempted", res)
		}
		if n := r.count("site.test"); n != 0 {
			t.Errorf("%d lookups, want 0", n)
		}
		if n := served.Load(); n != 0 {
			t.Errorf("%d requests reached the plain server, want 0", n)
		}
	})

	t.Run("https redirects to http", func(t *testing.T) {
		h3Port := h3Server(t, ca, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, fmt.Sprintf("http://site.test:%d/", plainPort), http.StatusFound)
		}))
		r := newResolver(map[string][]string{"site.test": {"127.0.0.1"}})
		p := params(fmt.Sprintf("https://site.test:%d/", h3Port))
		p.HTTPVersion, p.MaxRedirects = "3", 5
		res, err := Run(context.Background(), testEnv(t, r, ca.Pool), p)
		wantFailure(t, err)
		if res == nil || len(res.Hops) != 1 || res.Hops[0].Status != http.StatusFound || res.URL != fmt.Sprintf("http://site.test:%d/", plainPort) {
			t.Fatalf("partial result = %+v, want the https hop and the refused http URL", res)
		}
		if n := r.count("site.test"); n != 1 {
			t.Errorf("%d lookups, want 1 (the http hop is refused before it is resolved)", n)
		}
		if n := served.Load(); n != 0 {
			t.Errorf("%d requests reached the plain server, want 0", n)
		}
	})
}

// TestHTTP3BlockedAtDial: the guard is asked again right before the UDP
// socket is opened (the dialer's re-check on the TCP path); a refusal is
// failed/blocked_by_policy and no datagram reaches the server.
func TestHTTP3BlockedAtDial(t *testing.T) {
	ca := testcert.NewCA(t)
	var served atomic.Int32
	port := h3Server(t, ca, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		served.Add(1)
		fmt.Fprint(w, page)
	}))
	g := &flipGuard{inner: netguardtest.Loopback(t, lo)}
	env := testEnv(t, newResolver(map[string][]string{"site.test": {"127.0.0.1"}}), ca.Pool)
	env.Guard = g
	p := params(fmt.Sprintf("https://site.test:%d/", port))
	p.HTTPVersion = "3"
	_, err := Run(context.Background(), env, p)
	if !netguard.IsBlocked(err) {
		t.Fatalf("err = %v, want a *netguard.BlockedError in the chain", err)
	}
	if st, code := core.Classify(context.Background(), err, proto.CodeHTTPFailed); st != proto.StatusFailed || code != proto.CodeBlockedByPolicy {
		t.Fatalf("%v → %s/%s, want failed/blocked_by_policy", err, st, code)
	}
	if g.count() != 2 {
		t.Errorf("%d address checks, want 2 (target check, then doH3's re-check)", g.count())
	}
	if n := served.Load(); n != 0 {
		t.Errorf("%d requests reached the server, want 0", n)
	}
}

// TestHTTP3TLSFailure: a certificate the node does not trust is
// failed/tls_failed, as on the TCP path, and the chain is still reported.
func TestHTTP3TLSFailure(t *testing.T) {
	ca, other := testcert.NewCA(t), testcert.NewCA(t)
	port := h3Server(t, ca, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, page) }))
	r := newResolver(map[string][]string{"site.test": {"127.0.0.1"}})
	p := params(fmt.Sprintf("https://site.test:%d/", port))
	p.HTTPVersion = "3"
	res, err := Run(context.Background(), testEnv(t, r, other.Pool), p)
	var f *core.Failure
	if !errors.As(err, &f) || f.Status != proto.StatusFailed || f.Code != proto.CodeTLSFailed {
		t.Fatalf("err = %v, want failed/tls_failed", err)
	}
	if res == nil || res.TLS == nil || len(res.TLS.Certs) == 0 {
		t.Fatalf("partial result = %+v, want the certificate chain", res)
	}
}

// TestHTTP3Reasons: the QUIC handshake is the connect until the server
// answers. A server that never answers over UDP (UDP blocked on the way, or a
// closed port: the socket is not connected, so no error comes back either) is
// a connect timeout, not a TLS one; once something came back from the server,
// a handshake that does not finish is a TLS timeout. A certificate that does
// not verify is tls_cert_invalid, as over TCP.
func TestHTTP3Reasons(t *testing.T) {
	r := newResolver(map[string][]string{"site.test": {"127.0.0.1"}, "other.test": {"127.0.0.1"}})
	h3 := func(host string, port uint16) proto.HTTPParams {
		p := params(fmt.Sprintf("https://%s:%d/", host, port))
		p.HTTPVersion = "3"
		return p
	}
	listen := func(t *testing.T) (*net.UDPConn, uint16) {
		udp, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { udp.Close() })
		return udp, netip.MustParseAddrPort(udp.LocalAddr().String()).Port()
	}
	deadline := func(t *testing.T) context.Context {
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		t.Cleanup(cancel)
		return ctx
	}

	t.Run("silent server", func(t *testing.T) {
		_, port := listen(t) // reads nothing, answers nothing
		ctx := deadline(t)
		_, st, code, reason := explain(t, ctx, testEnv(t, r, nil), h3("site.test", port))
		wantReason(t, "silent", st, code, reason, proto.StatusTimeout, proto.CodeTimeout, proto.ReasonConnectTimeout)
	})

	t.Run("closed port", func(t *testing.T) {
		udp, port := listen(t)
		udp.Close()
		ctx := deadline(t)
		_, st, code, reason := explain(t, ctx, testEnv(t, r, nil), h3("site.test", port))
		// Should a port unreachable ever surface (ECONNREFUSED), it is a refusal.
		if reason == proto.ReasonConnectRefused {
			wantReason(t, "closed port", st, code, reason, proto.StatusFailed, proto.CodeConnectRefused, proto.ReasonConnectRefused)
		} else {
			wantReason(t, "closed port", st, code, reason, proto.StatusTimeout, proto.CodeTimeout, proto.ReasonConnectTimeout)
		}
	})

	t.Run("server answers, handshake never completes", func(t *testing.T) {
		udp, port := listen(t)
		go func() {
			buf := make([]byte, 2048)
			for {
				_, addr, err := udp.ReadFrom(buf)
				if err != nil {
					return
				}
				_, _ = udp.WriteTo([]byte("not a QUIC packet"), addr)
			}
		}()
		ctx := deadline(t)
		_, st, code, reason := explain(t, ctx, testEnv(t, r, nil), h3("site.test", port))
		wantReason(t, "answered", st, code, reason, proto.StatusTimeout, proto.CodeTimeout, proto.ReasonTLSTimeout)
	})

	t.Run("certificate", func(t *testing.T) {
		ca, other := testcert.NewCA(t), testcert.NewCA(t)
		port := h3Server(t, ca, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, page) }))
		for _, c := range []struct {
			name, host string
			ca         *testcert.CA
		}{{"unknown authority", "site.test", other}, {"wrong name", "other.test", ca}} {
			_, st, code, reason := explain(t, context.Background(), testEnv(t, r, c.ca.Pool), h3(c.host, port))
			wantReason(t, c.name, st, code, reason, proto.StatusFailed, proto.CodeTLSFailed, proto.ReasonTLSCertInvalid)
		}
	})
}

// TestHTTP3ReceiveWindows: over QUIC the windows end where HTTP/2's do, and what a
// server may send before anything is read is no more than the library's default.
func TestHTTP3ReceiveWindows(t *testing.T) {
	for method, want := range map[string]struct{ first, firstConn, most uint64 }{
		"GET":  {512 << 10, 768 << 10, proto.MaxBodyBytes + 64<<10},
		"HEAD": {128 << 10, 128 << 10, 128 << 10},
	} {
		c := quicConfig(method)
		if c.InitialStreamReceiveWindow != want.first || c.InitialConnectionReceiveWindow != want.firstConn ||
			c.MaxStreamReceiveWindow != want.most || c.MaxConnectionReceiveWindow != want.most || c.MaxIncomingStreams != -1 {
			t.Errorf("%s: %+v", method, c)
		}
	}
}

// TestH3BodyClosesOnce: the transport and the socket go down with the body,
// exactly once, however often Close is called.
func TestH3BodyClosesOnce(t *testing.T) {
	var cleaned int
	b := &h3Body{ReadCloser: io.NopCloser(strings.NewReader("x")), cleanup: func() { cleaned++ }}
	b.Close()
	b.Close()
	if cleaned != 1 {
		t.Fatalf("cleanup ran %d times, want 1", cleaned)
	}
}
