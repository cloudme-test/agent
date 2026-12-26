package httpprobe

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"

	"golang.org/x/net/http2"

	"go.cloud.me/test-agent/internal/testcert"
	"go.cloud.me/test-agent/proto"
)

// TestHTTP2ReceiveWindows reads off the wire how much a server may send before
// the probe has read it, for the http kind and for a Call: what is read of a body
// and little more, and a small part of that for a HEAD.
func TestHTTP2ReceiveWindows(t *testing.T) {
	ca := testcert.NewCA(t)
	leaf := ca.Leaf(t, time.Time{}, time.Time{}, "127.0.0.1")
	run := map[string]func(env Env, p proto.HTTPParams){
		"http": func(env Env, p proto.HTTPParams) { _, _ = Run(t.Context(), env, p) },
		"call": func(env Env, p proto.HTTPParams) { _, _ = Do(t.Context(), env, Call{Params: p}) },
	}
	for name, do := range run {
		for method, want := range map[string]uint32{"GET": proto.MaxBodyBytes + 64<<10, "HEAD": 128 << 10} {
			ln, err := tls.Listen("tcp4", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{leaf}, NextProtos: []string{"h2"}})
			if err != nil {
				t.Fatal(err)
			}
			type windows struct{ stream, conn uint32 }
			got := make(chan windows, 1)
			go func() {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				defer c.Close()
				_ = c.SetDeadline(time.Now().Add(5 * time.Second))
				if _, err := io.ReadFull(c, make([]byte, len(http2.ClientPreface))); err != nil {
					return
				}
				w := windows{65535, 65535} // RFC 9113, 6.9.2
				for fr := http2.NewFramer(io.Discard, c); ; {
					f, err := fr.ReadFrame()
					if err != nil {
						return
					}
					switch f := f.(type) {
					case *http2.SettingsFrame:
						if v, ok := f.Value(http2.SettingInitialWindowSize); ok {
							w.stream = v
						}
					case *http2.WindowUpdateFrame:
						if f.StreamID == 0 {
							w.conn += f.Increment
						}
					case *http2.HeadersFrame: // the request: both were sent before it
						got <- w
						return
					}
				}
			}()
			p := params(fmt.Sprintf("https://127.0.0.1:%d/", netip.MustParseAddrPort(ln.Addr().String()).Port()))
			p.Method, p.HTTPVersion = method, "2"
			do(testEnv(t, newResolver(nil), ca.Pool), p)
			_ = ln.Close()
			select {
			case w := <-got:
				if w.stream != want || w.conn < want || w.conn > want+65535 {
					t.Errorf("%s %s: windows of %d for the stream and %d for the connection, want %d", name, method, w.stream, w.conn, want)
				}
			case <-time.After(5 * time.Second):
				t.Errorf("%s %s: no request", name, method)
			}
		}
	}
}

// longWay passes every connection to a loopback port on to the server at to, with
// all its bytes half a round trip later in each direction and no other limit:
// what takes longer than a round trip then waits for leave to be sent.
func longWay(t *testing.T, to net.Addr, rtt time.Duration) uint16 {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	type piece struct {
		due time.Time
		b   []byte
	}
	pass := func(dst, src net.Conn) {
		way := make(chan piece, 1<<16)
		go func() {
			defer close(way)
			for {
				b := make([]byte, 32<<10)
				n, err := src.Read(b)
				if n > 0 {
					way <- piece{time.Now().Add(rtt / 2), b[:n]}
				}
				if err != nil {
					return
				}
			}
		}()
		for p := range way {
			time.Sleep(time.Until(p.due))
			if _, err := dst.Write(p.b); err != nil {
				break
			}
		}
		_ = dst.Close()
		for range way { // until src ends
		}
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			s, err := net.Dial("tcp4", to.String())
			if err != nil {
				_ = c.Close()
				return
			}
			go pass(s, c)
			go pass(c, s)
		}
	}()
	return netip.MustParseAddrPort(ln.Addr().String()).Port()
}

// TestADownloadDoesNotWaitForTheWindow: a page as long as the probe reads, from a
// server 200 ms away, comes in as fast as the network carries it. With a window
// of 128 KiB it would take fifteen round trips more, three seconds.
func TestADownloadDoesNotWaitForTheWindow(t *testing.T) {
	const rtt = 200 * time.Millisecond
	ca := testcert.NewCA(t)
	body := make([]byte, proto.MaxBodyBytes)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(body) }))
	srv.EnableHTTP2 = true
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{ca.Leaf(t, time.Time{}, time.Time{}, "127.0.0.1")}, NextProtos: []string{"h2"}}
	srv.StartTLS()
	defer srv.Close()
	p := params(fmt.Sprintf("https://127.0.0.1:%d/", longWay(t, srv.Listener.Addr(), rtt)))
	p.HTTPVersion = "2"
	res, err := Run(context.Background(), testEnv(t, newResolver(nil), ca.Pool), p)
	if err != nil || res.BodyBytes != proto.MaxBodyBytes || res.Truncated {
		t.Fatalf("%+v, %v", res, err)
	}
	t.Logf("%d bytes in %.0f ms, the first byte after %.0f ms", res.BodyBytes, res.Timing.DownloadMs, res.Timing.TTFBMs)
	if res.Timing.TTFBMs < 200 {
		t.Fatalf("the first byte after %.0f ms: the way is not long", res.Timing.TTFBMs)
	}
	if res.Timing.DownloadMs > 1000 {
		t.Errorf("the download took %.0f ms", res.Timing.DownloadMs)
	}
}
