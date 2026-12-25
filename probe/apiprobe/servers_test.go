package apiprobe

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/http2"
	"golang.org/x/net/http2/hpack"

	"go.cloud.me/test-agent/internal/testcert"
	"go.cloud.me/test-agent/netguard/netguardtest"
	"go.cloud.me/test-agent/probe/httpprobe"
	"go.cloud.me/test-agent/proto"
)

// secret stands in every place of a request and an answer that may hold one.
const secret = "cmtsecret-7f3a"

const host = "site.test"

var lo = netip.MustParseAddr("127.0.0.1")

// names is a resolver with a table; the i-th lookup of a name gets the i-th
// address, the last one repeats.
type names struct {
	mu    sync.Mutex
	table map[string][]string
	asked map[string]int
}

func resolver(table map[string][]string) *names {
	return &names{table: table, asked: map[string]int{}}
}

func (r *names) LookupNetIP(_ context.Context, _, name string) ([]netip.Addr, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	seq := r.table[name]
	if len(seq) == 0 {
		return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
	}
	r.asked[name]++
	return []netip.Addr{netip.MustParseAddr(seq[min(r.asked[name], len(seq))-1])}, nil
}

func (r *names) lookups(name string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.asked[name]
}

func testEnv(t testing.TB, roots *x509.CertPool) Env {
	return Env{TestID: "tTEST1", Env: httpprobe.Env{Guard: netguardtest.Loopback(t, lo), RootCAs: roots,
		Resolver: resolver(map[string][]string{host: {"127.0.0.1"}}), UserAgent: "CloudMeTest/9.9.9 (+https://www.cloud.me/bot)"}}
}

// target counts what reaches a server: the connections, and the requests that
// arrived whole.
type target struct {
	port     uint16
	conns    atomic.Int32
	requests atomic.Int32
}

func listen(t testing.TB) (net.Listener, uint16) {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	return ln, netip.MustParseAddrPort(ln.Addr().String()).Port()
}

// serve accepts TLS connections with the given ALPN until the test ends.
func serve(t testing.TB, ca *testcert.CA, alpn string, s *target, fn func(c *tls.Conn, tcp *net.TCPConn)) {
	ln, port := listen(t)
	s.port = port
	cfg := &tls.Config{Certificates: []tls.Certificate{ca.Leaf(t, time.Time{}, time.Time{}, host)}, NextProtos: []string{alpn}}
	go func() {
		for {
			tcp, err := ln.Accept()
			if err != nil {
				return
			}
			s.conns.Add(1)
			go func() {
				defer func() { _ = tcp.Close() }()
				c := tls.Server(tcp, cfg)
				if c.Handshake() == nil {
					fn(c, tcp.(*net.TCPConn))
				}
			}()
		}
	}()
}

// cutOff aborts the connection with a reset.
func cutOff(c *net.TCPConn) {
	_ = c.SetLinger(0)
	_ = c.Close()
}

// http1 is an HTTP/1.1 server that reads requests, counts the whole ones and
// lets act answer or not; act returns whether to read on.
func http1(t testing.TB, ca *testcert.CA, act func(c *tls.Conn, tcp *net.TCPConn, req *http.Request) bool) *target {
	s := &target{}
	serve(t, ca, "http/1.1", s, func(c *tls.Conn, tcp *net.TCPConn) {
		br := bufio.NewReader(c)
		for {
			req, err := http.ReadRequest(br)
			if err != nil {
				return
			}
			if _, err := io.Copy(io.Discard, req.Body); err != nil {
				return
			}
			s.requests.Add(1)
			if !act(c, tcp, req) {
				return
			}
		}
	})
	return s
}

// h2conn is the server's end of an HTTP/2 connection.
type h2conn struct {
	fr  *http2.Framer
	tcp *net.TCPConn
}

// respond answers stream id with status and body.
func (c *h2conn) respond(id uint32, status, body string) {
	var b bufferWriter
	_ = hpack.NewEncoder(&b).WriteField(hpack.HeaderField{Name: ":status", Value: status})
	_ = c.fr.WriteHeaders(http2.HeadersFrameParam{StreamID: id, BlockFragment: b, EndHeaders: true, EndStream: body == ""})
	if body != "" {
		_ = c.fr.WriteData(id, true, []byte(body))
	}
}

type bufferWriter []byte

func (b *bufferWriter) Write(p []byte) (int, error) { *b = append(*b, p...); return len(p), nil }

// http2server is an HTTP/2 server made of frames: it counts the streams whose
// request is complete and lets act do what it likes with each; act returns
// whether to read on.
func http2server(t testing.TB, ca *testcert.CA, act func(c *h2conn, id uint32) bool, settings ...http2.Setting) *target {
	s := &target{}
	serve(t, ca, "h2", s, func(c *tls.Conn, tcp *net.TCPConn) {
		preface := make([]byte, len(http2.ClientPreface))
		if _, err := io.ReadFull(c, preface); err != nil || string(preface) != http2.ClientPreface {
			t.Errorf("preface %q, %v", preface, err)
			return
		}
		h := &h2conn{fr: http2.NewFramer(c, c), tcp: tcp}
		_ = h.fr.WriteSettings(settings...)
		ends := map[uint32]bool{} // the header block of the stream is its end
		for {
			f, err := h.fr.ReadFrame()
			if err != nil {
				return
			}
			end := false
			switch f := f.(type) {
			case *http2.SettingsFrame:
				if !f.IsAck() {
					_ = h.fr.WriteSettingsAck()
				}
			case *http2.HeadersFrame:
				ends[f.StreamID] = f.StreamEnded()
				end = f.StreamEnded() && f.HeadersEnded()
			case *http2.ContinuationFrame:
				end = ends[f.StreamID] && f.HeadersEnded()
			case *http2.DataFrame:
				end = f.StreamEnded()
			}
			if end {
				s.requests.Add(1)
				if !act(h, f.Header().StreamID) {
					return
				}
			}
		}
	})
	return s
}

// hold keeps a connection open until the other side closes it.
func hold(c net.Conn) { _, _ = io.Copy(io.Discard, c) }

// call runs the probe with a valid set of parameters.
func call(t testing.TB, ctx context.Context, env Env, p proto.APIParams) (*proto.APIResult, error) {
	t.Helper()
	p.Normalize()
	if err := p.Validate(); err != nil {
		t.Fatalf("%s: %v", p.Method, err)
	}
	res, err := Run(ctx, env, p)
	if res == nil {
		t.Fatal("no result")
	}
	if len(res.Checks) != len(p.Checks) {
		t.Errorf("%d results for %d checks", len(res.Checks), len(p.Checks))
	}
	return res, err
}

// request is what the tests send: a write when method is one.
func request(method string, port uint16, body string) proto.APIParams {
	p := proto.APIParams{URL: "https://" + hostPort(port) + "/v1/items?key=" + secret, Method: method, Body: body, TimeoutMs: 5000,
		Headers: []proto.Header{{Name: "Authorization", Value: "Bearer " + secret}}}
	if proto.APIWriteMethod(method) {
		p.Once, p.IssuedAtMs = true, 1
	}
	return p
}

func hostPort(port uint16) string {
	return host + ":" + netip.AddrPortFrom(lo, port).String()[len("127.0.0.1:"):]
}

// shapes are the requests whose repetition a transport judges differently: with
// a body it could not read again, and without one.
var shapes = []struct{ name, method, body string }{
	{"POST with a body", "POST", `{"secret":"` + secret + `"}`},
	{"POST without a body", "POST", ""},
	{"PUT with a body", "PUT", "x"},
	{"DELETE", "DELETE", ""},
	{"GET", "GET", ""},
	{"OPTIONS", "OPTIONS", ""},
}

// settle gives a request that would be sent again the time to arrive. The
// transports that repeat do it at once, and the second time after a second.
func settle() { time.Sleep(150 * time.Millisecond) }
