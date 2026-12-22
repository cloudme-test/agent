package encdnsprobe

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/miekg/dns"

	"go.cloud.me/test-agent/netguard"
	"go.cloud.me/test-agent/netguard/netguardtest"
	"go.cloud.me/test-agent/probe/core"
	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/proto/schemacheck"
)

const testUA = "CloudMeTest/9.9.9 (+https://www.cloud.me/bot)"

var lo = netip.MustParseAddr("127.0.0.1")

// wideLaterMargin makes the later queries of the test end half the task's
// time before its deadline (laterMarginOf), so a test that checks the task's
// context has not ended when the probe returns has that much room (1.5 s for
// a task of 3 s), not the real margin's 250 ms at most, which a busy CI host
// can miss.
func wideLaterMargin(t *testing.T) {
	t.Helper()
	prev := laterMarginOf
	t.Cleanup(func() { laterMarginOf = prev })
	laterMarginOf = func(start, dl time.Time) time.Duration { return dl.Sub(start) / 2 }
}

// valid fails the test unless v, marshalled to JSON, matches the protocol
// schema file.
func valid(t *testing.T, schema string, v any) {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if err := schemacheck.ValidateFile(schema, b); err != nil {
		t.Fatalf("%s: %v", schema, err)
	}
}

// mapResolver answers names from a table; the i-th lookup of a name gets the
// i-th address (the last one repeats). It counts lookups per name.
type mapResolver struct {
	mu    sync.Mutex
	names map[string][]string
	calls map[string]int
}

func newResolver(names map[string][]string) *mapResolver {
	return &mapResolver{names: names, calls: map[string]int{}}
}

func (r *mapResolver) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls[host]++
	seq := r.names[host]
	if len(seq) == 0 {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	return []netip.Addr{netip.MustParseAddr(seq[min(r.calls[host], len(seq))-1])}, nil
}

func (r *mapResolver) count(host string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.calls[host]
}

func testEnv(t *testing.T, r netguard.Resolver, roots *x509.CertPool) Env {
	return Env{Guard: netguardtest.Loopback(t, lo), Resolver: r, UserAgent: testUA, RootCAs: roots}
}

func encQuery(count int) proto.EncQuery {
	return proto.EncQuery{Name: "example.com", Type: "A", Count: count, TimeoutMs: proto.EncTimeoutMs}
}

// reply is the usual answer to q: one A record, RA set, and an OPT record
// with opts when there are any.
func reply(q *dns.Msg, opts ...dns.EDNS0) *dns.Msg {
	m := new(dns.Msg)
	m.SetReply(q)
	m.RecursionAvailable = true
	rr, _ := dns.NewRR(q.Question[0].Name + " 60 IN A 93.184.215.14")
	m.Answer = append(m.Answer, rr)
	if len(opts) > 0 {
		o := &dns.OPT{Hdr: dns.RR_Header{Name: ".", Rrtype: dns.TypeOPT}}
		o.SetUDPSize(ednsSize)
		o.Option = opts
		m.Extra = append(m.Extra, o)
	}
	return m
}

func pack(t *testing.T, m *dns.Msg) []byte {
	t.Helper()
	b, err := m.Pack()
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// spki is what LeafSPKI must report for cert.
func spki(t *testing.T, cert tls.Certificate) string {
	t.Helper()
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(leaf.RawSubjectPublicKeyInfo)
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// Answers of a dotServer besides a message: hold never answers, closeConn
// closes the connection, resetConn resets it.
var (
	hold      = []byte("hold")
	closeConn = []byte("close")
	resetConn = []byte("reset")
)

// dotServer is a DNS over TLS server on 127.0.0.1.
type dotServer struct {
	port       uint16
	handshakes atomic.Int32
	queries    atomic.Int32

	mu    sync.Mutex
	wires [][]byte // the queries received, in order
	snis  []string // the server name of every handshake
	alpns [][]string
}

// startDoT serves cert with ALPN "dot". answer returns what to send for the
// n-th query (from 1, over every connection): a message, or hold, closeConn
// or resetConn.
func startDoT(t *testing.T, cert tls.Certificate, answer func(n int, q *dns.Msg) []byte) *dotServer {
	t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &dotServer{port: netip.MustParseAddrPort(l.Addr().String()).Port()}
	cfg := &tls.Config{Certificates: []tls.Certificate{cert}, NextProtos: []string{"dot"},
		GetConfigForClient: func(hi *tls.ClientHelloInfo) (*tls.Config, error) {
			s.mu.Lock()
			s.snis, s.alpns = append(s.snis, hi.ServerName), append(s.alpns, hi.SupportedProtos)
			s.mu.Unlock()
			return nil, nil
		}}
	var conns sync.WaitGroup
	done := make(chan struct{})
	t.Cleanup(func() {
		close(done)
		l.Close()
		conns.Wait()
	})
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			conns.Add(1)
			go func() {
				defer conns.Done()
				s.serve(tls.Server(c, cfg), answer, done)
			}()
		}
	}()
	return s
}

func (s *dotServer) serve(c *tls.Conn, answer func(int, *dns.Msg) []byte, done chan struct{}) {
	defer c.Close()
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		select {
		case <-done:
			c.NetConn().Close()
		case <-stop:
		}
	}()
	if c.Handshake() != nil {
		return
	}
	s.handshakes.Add(1)
	for {
		var n [2]byte
		if _, err := io.ReadFull(c, n[:]); err != nil {
			return
		}
		wire := make([]byte, binary.BigEndian.Uint16(n[:]))
		if _, err := io.ReadFull(c, wire); err != nil {
			return
		}
		s.mu.Lock()
		s.wires = append(s.wires, wire)
		s.mu.Unlock()
		q := new(dns.Msg)
		if q.Unpack(wire) != nil {
			return
		}
		a := answer(int(s.queries.Add(1)), q)
		switch {
		case same(a, hold):
			io.Copy(io.Discard, c)
			return
		case same(a, closeConn):
			return
		case same(a, resetConn):
			c.NetConn().(*net.TCPConn).SetLinger(0)
			c.NetConn().Close()
			return
		}
		out := make([]byte, 2+len(a))
		binary.BigEndian.PutUint16(out, uint16(len(a)))
		copy(out[2:], a)
		if _, err := c.Write(out); err != nil {
			return
		}
	}
}

// sni is the server name of the i-th handshake (-1: the last one).
func (s *dotServer) sni(i int) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i < 0 {
		i += len(s.snis)
	}
	if i < 0 || i >= len(s.snis) {
		return "<none>"
	}
	return s.snis[i]
}

// same reports whether a is the very slice b (the sentinels above).
func same(a, b []byte) bool { return len(a) > 0 && len(b) > 0 && &a[0] == &b[0] }

func (s *dotServer) received() []*dns.Msg {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []*dns.Msg
	for _, w := range s.wires {
		m := new(dns.Msg)
		if m.Unpack(w) == nil {
			out = append(out, m)
		}
	}
	return out
}

// silentServer accepts TCP connections on 127.0.0.1 and never sends a byte:
// a TLS handshake against it times out.
func silentServer(t *testing.T) uint16 {
	t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var held []net.Conn
	t.Cleanup(func() {
		l.Close()
		mu.Lock()
		for _, c := range held {
			c.Close()
		}
		mu.Unlock()
	})
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			held = append(held, c)
			mu.Unlock()
		}
	}()
	return netip.MustParseAddrPort(l.Addr().String()).Port()
}

// closedPort is a TCP port on 127.0.0.1 nothing listens on.
func closedPort(t *testing.T) uint16 {
	t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := netip.MustParseAddrPort(l.Addr().String()).Port()
	l.Close()
	return port
}

// wantReason checks the executor's view of a probe error (core.Explain).
func wantReason(t *testing.T, name string, ctx context.Context, err error, fallback proto.ErrorCode,
	st proto.Status, code proto.ErrorCode, reason proto.FailReason) {
	t.Helper()
	gst, gcode, greason := core.Explain(ctx, err, fallback)
	if gst != st || gcode != code || greason != reason {
		t.Errorf("%s: %v → %s/%s/%q, want %s/%s/%q", name, err, gst, gcode, greason, st, code, reason)
	}
}

// flipGuard passes the first address check and refuses every later one: the
// target check succeeds, the dialer's re-check refuses.
type flipGuard struct {
	mu    sync.Mutex
	inner netguard.Checker
	calls int
}

func (g *flipGuard) Check(ip netip.Addr) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.calls++
	if g.calls == 1 {
		return g.inner.Check(ip)
	}
	return &netguard.BlockedError{IP: ip, Reason: netguard.ReasonLocalSubnet}
}

func isFailure(err error, code proto.ErrorCode, reason proto.FailReason) bool {
	var f *core.Failure
	return errors.As(err, &f) && f.Status == proto.StatusFailed && f.Code == code && f.Reason == reason
}
