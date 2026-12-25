//go:build http3

package apiprobe

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/http3"

	"go.cloud.me/test-agent/internal/testcert"
	"go.cloud.me/test-agent/probe/core"
	"go.cloud.me/test-agent/proto"
)

// http3server serves h over HTTP/3. The TCP port of the same number is taken
// by a listener that only counts (s.conns): the way back to HTTP/2.
func http3server(t testing.TB, ca *testcert.CA, h http.HandlerFunc) *target {
	t.Helper()
	s := &target{}
	ln, port := listen(t)
	s.port = port
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			s.conns.Add(1)
			_ = c.Close()
		}
	}()
	udp, err := net.ListenUDP("udp4", net.UDPAddrFromAddrPort(netip.AddrPortFrom(lo, port)))
	if err != nil {
		t.Skipf("UDP port %d is taken: %v", port, err)
	}
	srv := &http3.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := io.Copy(io.Discard, r.Body); err != nil {
			return
		}
		s.requests.Add(1)
		h(w, r)
	}), TLSConfig: http3.ConfigureTLSConfig(&tls.Config{Certificates: []tls.Certificate{ca.Leaf(t, time.Time{}, time.Time{}, host)}})}
	go func() { _ = srv.Serve(udp) }()
	t.Cleanup(func() { _ = srv.Close(); _ = udp.Close() })
	return s
}

// An HTTP/3 server that has the request and then misbehaves: no second request,
// neither over HTTP/3 nor over TCP.
func TestOneRequestHTTP3(t *testing.T) {
	ca := testcert.NewCA(t)
	reset := func(code http3.ErrCode) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			str := w.(http3.HTTPStreamer).HTTPStream()
			str.CancelRead(quic.StreamErrorCode(code))
			str.CancelWrite(quic.StreamErrorCode(code))
		}
	}
	for _, c := range []struct {
		name   string
		h      http.HandlerFunc
		status int
	}{
		{"H3_REQUEST_REJECTED", reset(http3.ErrCodeRequestRejected), 0},
		{"H3_VERSION_FALLBACK", reset(http3.ErrCodeVersionFallback), 0},
		{"H3_INTERNAL_ERROR", func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }, 0},
		{"no answer", func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }, 0},
		{"307", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Location", "/again")
			w.WriteHeader(307)
		}, 307},
		{"an answer", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") }, 200},
	} {
		for _, sh := range shapes {
			t.Run(c.name+"/"+sh.name, func(t *testing.T) {
				t.Parallel()
				s := http3server(t, ca, c.h)
				p := request(sh.method, s.port, sh.body)
				p.HTTPVersion = "3"
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()
				res, err := call(t, ctx, testEnv(t, ca.Pool), p)
				settle()
				if n := s.requests.Load(); n != 1 || !res.Sent {
					t.Errorf("%d requests, sent %v", n, res.Sent)
				}
				if n := s.conns.Load(); n != 0 {
					t.Errorf("%d connections over TCP", n)
				}
				if res.HTTP.Status != c.status || (err == nil) != (c.status != 0) {
					t.Errorf("status %d, %v; want %d", res.HTTP.Status, err, c.status)
				}
				if c.status != 0 && res.HTTP.Proto != "HTTP/3.0" {
					t.Errorf("proto %s", res.HTTP.Proto)
				}
			})
		}
	}
}

// Without an answer over UDP the task fails; TCP is not tried.
func TestHTTP3DoesNotFallBack(t *testing.T) {
	ca := testcert.NewCA(t)
	s := http1(t, ca, func(*tls.Conn, *net.TCPConn, *http.Request) bool { return true })
	p := request("POST", s.port, "x")
	p.HTTPVersion = "3"
	ctx, cancel := context.WithTimeout(context.Background(), 600*time.Millisecond)
	defer cancel()
	res, err := call(t, ctx, testEnv(t, ca.Pool), p)
	if _, _, reason := core.Explain(ctx, err, proto.CodeHTTPFailed); reason != proto.ReasonConnectTimeout && reason != proto.ReasonConnectRefused {
		t.Errorf("%v, reason %q", err, reason)
	}
	settle()
	if s.conns.Load() != 0 || res.Sent {
		t.Errorf("%d connections over TCP, sent %v", s.conns.Load(), res.Sent)
	}
}

func TestHTTP3CertificateMustBeValid(t *testing.T) {
	ca, other := testcert.NewCA(t), testcert.NewCA(t)
	s := http3server(t, other, func(http.ResponseWriter, *http.Request) {})
	for _, sh := range shapes {
		p := request(sh.method, s.port, sh.body)
		p.HTTPVersion = "3"
		res, err := call(t, context.Background(), testEnv(t, ca.Pool), p)
		if _, code, reason := core.Explain(context.Background(), err, proto.CodeHTTPFailed); code != proto.CodeTLSFailed || reason != proto.ReasonTLSCertInvalid || res.Sent {
			t.Errorf("%s: %s/%s, sent %v", sh.name, code, reason, res.Sent)
		}
	}
	if n := s.requests.Load(); n != 0 {
		t.Errorf("%d requests", n)
	}
}

func TestHTTP3SentIsTrueWhenTheServerGotIt(t *testing.T) {
	ca := testcert.NewCA(t)
	var mu sync.Mutex
	got := map[string]int{}
	udp, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	port := netip.MustParseAddrPort(udp.LocalAddr().String()).Port()
	tcp, err := net.Listen("tcp4", udp.LocalAddr().String()) // checkCancelled measures over HTTP/2
	if err != nil {
		t.Skip(err)
	}
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := io.Copy(io.Discard, r.Body); err != nil {
			return
		}
		mu.Lock()
		got[r.Header.Get("X-Id")]++
		mu.Unlock()
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Millisecond):
		}
	})
	leaf := ca.Leaf(t, time.Time{}, time.Time{}, host)
	srv := &http3.Server{Handler: h, TLSConfig: http3.ConfigureTLSConfig(&tls.Config{Certificates: []tls.Certificate{leaf}})}
	go func() { _ = srv.Serve(udp) }()
	defer srv.Close()
	plain := &http.Server{Handler: h, ErrorLog: quiet}
	go func() {
		_ = plain.Serve(tls.NewListener(tcp, &tls.Config{Certificates: []tls.Certificate{leaf}, NextProtos: []string{"http/1.1"}}))
	}()
	defer plain.Close()
	checkCancelled(t, ca, port, []string{"3"}, func(id string) int {
		mu.Lock()
		defer mu.Unlock()
		return got[id]
	})
}
