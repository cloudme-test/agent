//go:build http3

package encdnsprobe

import (
	"context"
	"crypto/tls"
	"encoding/binary"
	"io"
	"net"
	"net/netip"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/miekg/dns"
	"github.com/quic-go/quic-go"

	"go.cloud.me/test-agent/internal/testcert"
	"go.cloud.me/test-agent/netguard"
	"go.cloud.me/test-agent/netguard/netguardtest"
	"go.cloud.me/test-agent/proto"
)

// doqServer is a DNS over QUIC server (RFC 9250) on a loopback UDP port.
type doqServer struct {
	port    uint16
	conns   atomic.Int32 // connections whose handshake completed
	streams atomic.Int32 // queries received, one per stream

	mu    sync.Mutex
	ids   []uint16 // the message ID of every query, in order
	alpns []string // the negotiated protocol of every connection
	snis  []string
	fins  []bool // whether the client ended the stream after its query (the FIN RFC 9250 4.2 asks for)

	leaveOpen bool // the server does not end its side of a stream: the client gets no leave for another in its place
}

// startDoQ serves cert with ALPN "doq". answer returns what to send for the
// n-th query (from 1, over every connection): a message, or hold (no answer),
// closeConn (the connection is closed with DOQ_NO_ERROR before an answer).
func startDoQ(t *testing.T, cert tls.Certificate, answer func(n int, q *dns.Msg) []byte) *doqServer {
	t.Helper()
	return startDoQStreams(t, cert, 0, answer)
}

// startDoQStreams is startDoQ with a server that lets a client open so many
// streams in all (0: no such limit).
func startDoQStreams(t *testing.T, cert tls.Certificate, streams int64, answer func(n int, q *dns.Msg) []byte) *doqServer {
	t.Helper()
	udp, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	s := &doqServer{port: netip.MustParseAddrPort(udp.LocalAddr().String()).Port(), leaveOpen: streams > 0}
	tc := &tls.Config{Certificates: []tls.Certificate{cert}, NextProtos: []string{"doq"},
		GetConfigForClient: func(hi *tls.ClientHelloInfo) (*tls.Config, error) {
			s.mu.Lock()
			s.snis = append(s.snis, hi.ServerName)
			s.mu.Unlock()
			return nil, nil
		}}
	tr := &quic.Transport{Conn: udp}
	ln, err := tr.Listen(tc, &quic.Config{MaxIncomingStreams: streams})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	t.Cleanup(func() {
		cancel()
		ln.Close()
		tr.Close()
		udp.Close()
		wg.Wait()
	})
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			c, err := ln.Accept(ctx)
			if err != nil {
				return
			}
			s.conns.Add(1)
			s.mu.Lock()
			s.alpns = append(s.alpns, c.ConnectionState().TLS.NegotiatedProtocol)
			s.mu.Unlock()
			wg.Add(1)
			go func() {
				defer wg.Done()
				s.serve(ctx, c, answer)
			}()
		}
	}()
	return s
}

func (s *doqServer) serve(ctx context.Context, c *quic.Conn, answer func(int, *dns.Msg) []byte) {
	for {
		st, err := c.AcceptStream(ctx)
		if err != nil {
			return
		}
		var n [2]byte
		if _, err := io.ReadFull(st, n[:]); err != nil {
			return
		}
		wire := make([]byte, binary.BigEndian.Uint16(n[:]))
		if _, err := io.ReadFull(st, wire); err != nil {
			return
		}
		var one [1]byte
		st.SetReadDeadline(time.Now().Add(time.Second))
		_, ferr := st.Read(one[:])
		q := new(dns.Msg)
		if q.Unpack(wire) != nil {
			return
		}
		s.mu.Lock()
		s.ids, s.fins = append(s.ids, q.Id), append(s.fins, ferr == io.EOF)
		s.mu.Unlock()
		a := answer(int(s.streams.Add(1)), q)
		switch {
		case same(a, hold):
			continue
		case same(a, closeConn):
			c.CloseWithError(0, "")
			return
		}
		out := binary.BigEndian.AppendUint16(nil, uint16(len(a)))
		st.Write(append(out, a...))
		if !s.leaveOpen {
			st.Close()
		}
	}
}

func doqParams(host string, port uint16, count int) proto.DoTParams {
	return proto.DoTParams{Host: host, Port: int(port), EncQuery: encQuery(count)}
}

// TestDoQ: one QUIC connection (ALPN "doq"), count queries each on a stream
// of its own with message ID 0 and the stream ended after the query (RFC
// 9250 4.2), the later queries Reused; the TLS session with its leaf key; the
// QUIC handshake is the connect phase (TLSMs 0).
func TestDoQ(t *testing.T) {
	ca := testcert.NewCA(t)
	cert := ca.Leaf(t, time.Time{}, time.Time{}, "doq.test", "127.0.0.1")
	srv := startDoQ(t, cert, okAnswer(t))
	r := newResolver(map[string][]string{"doq.test": {"127.0.0.1"}})
	p := doqParams("doq.test", srv.port, 3)
	p.NSID, p.Padding = true, true
	res, err := DoQ(context.Background(), testEnv(t, r, ca.Pool), p)
	if err != nil {
		t.Fatal(err)
	}
	if res.Server != (proto.EncDNSServer{Host: "doq.test", IP: "127.0.0.1", Port: int(srv.port), SNI: "doq.test"}) ||
		res.BootstrapClass != proto.BootstrapExpected {
		t.Errorf("server = %+v, bootstrap %q (want expected: the session verified)", res.Server, res.BootstrapClass)
	}
	if len(res.Queries) != 3 || res.Queries[0].Reused || !res.Queries[1].Reused || !res.Queries[2].Reused {
		t.Fatalf("queries = %+v, want 3, the later two reused", res.Queries)
	}
	for i, q := range res.Queries {
		if q.Ms <= 0 || q.Rcode != "NOERROR" {
			t.Errorf("query %d = %+v", i, q)
		}
	}
	if srv.conns.Load() != 1 || srv.streams.Load() != 3 {
		t.Errorf("server saw %d connections and %d streams, want 1 and 3", srv.conns.Load(), srv.streams.Load())
	}
	srv.mu.Lock()
	ids, fins, alpns, snis := slices.Clone(srv.ids), slices.Clone(srv.fins), slices.Clone(srv.alpns), slices.Clone(srv.snis)
	srv.mu.Unlock()
	if !slices.Equal(ids, []uint16{0, 0, 0}) || !slices.Equal(fins, []bool{true, true, true}) {
		t.Errorf("message IDs %v and stream ends %v, want ID 0 and a FIN after every query", ids, fins)
	}
	if !slices.Equal(alpns, []string{"doq"}) || !slices.Equal(snis, []string{"doq.test"}) {
		t.Errorf("ALPN %v, SNI %v", alpns, snis)
	}
	tl := res.TLS
	if tl == nil || !tl.Verified || tl.VerifyError != "" || tl.ALPN != "doq" || tl.Version != "TLS 1.3" || tl.LeafSPKI != spki(t, cert) ||
		len(tl.Certs) != 2 {
		t.Fatalf("tls = %+v", tl)
	}
	if d := res.DNS; d == nil || d.Rcode != "NOERROR" || len(d.Answers) != 1 || d.Answers[0].Data != "93.184.215.14" {
		t.Fatalf("dns = %+v", d)
	}
	if res.HTTP != nil {
		t.Errorf("a DoQ result with an HTTP part: %+v", res.HTTP)
	}
	tm := res.Timing
	if tm.TLSMs != 0 || tm.ConnectMs <= 0 || tm.ColdMs != res.Queries[0].Ms || tm.FirstQueryMs <= 0 || tm.FirstQueryMs >= tm.ColdMs ||
		tm.TotalMs < tm.ColdMs {
		t.Errorf("timing = %+v", tm)
	}
	valid(t, "result-doq.json", res)
}

// TestDoQIPLiteral: an IP target without tls_name sends no SNI and is checked
// against the certificate's IP addresses; the port defaults to 853 (not
// dialed here: the probe's own port).
func TestDoQIPLiteral(t *testing.T) {
	ca := testcert.NewCA(t)
	srv := startDoQ(t, ca.Leaf(t, time.Time{}, time.Time{}, "127.0.0.1"), okAnswer(t))
	res, err := DoQ(context.Background(), testEnv(t, newResolver(nil), ca.Pool), doqParams("127.0.0.1", srv.port, 1))
	if err != nil {
		t.Fatal(err)
	}
	if res.Server.SNI != "" || res.Timing.DNSMs != 0 || !res.TLS.Verified || len(res.Queries) != 1 {
		t.Fatalf("result = %+v", res)
	}
	srv.mu.Lock()
	defer srv.mu.Unlock()
	if !slices.Equal(srv.snis, []string{""}) {
		t.Errorf("SNI %q, want none", srv.snis)
	}
}

// TestDoQBadCertificates: a certificate that does not verify fails the
// handshake (tls_failed / tls_cert_invalid) with its details in the result,
// and no query is sent.
func TestDoQBadCertificates(t *testing.T) {
	ca, other := testcert.NewCA(t), testcert.NewCA(t)
	good := ca.Leaf(t, time.Time{}, time.Time{}, "doq.test", "127.0.0.1")
	r := newResolver(map[string][]string{"doq.test": {"127.0.0.1"}})
	for _, c := range []struct {
		name, tlsName string
		roots         *testcert.CA
		want          string
	}{
		{"unknown authority", "", other, proto.VerifyUnknownAuthority},
		{"name mismatch", "other.test", ca, proto.VerifyNameMismatch},
	} {
		srv := startDoQ(t, good, okAnswer(t))
		p := doqParams("doq.test", srv.port, 2)
		p.TLSName = c.tlsName
		res, err := DoQ(context.Background(), testEnv(t, r, c.roots.Pool), p)
		wantReason(t, c.name, context.Background(), err, proto.CodeDNSFailed, proto.StatusFailed, proto.CodeTLSFailed, proto.ReasonTLSCertInvalid)
		if res == nil || res.TLS == nil || res.TLS.Verified || res.TLS.VerifyError != c.want || res.TLS.LeafSPKI != spki(t, good) ||
			res.Server.IP != "127.0.0.1" || len(res.Queries) != 0 || res.DNS != nil || res.Timing.ConnectMs <= 0 {
			t.Fatalf("%s: partial result = %+v (tls %+v)", c.name, res, res.TLS)
		}
		if n := srv.streams.Load(); n != 0 {
			t.Errorf("%s: %d queries sent despite the certificate", c.name, n)
		}
		valid(t, "result-doq.json", res)
	}
}

// TestDoQReasons: a silent UDP port times out in the connect phase (no
// datagram came back: UDP blocked or nothing there); a server that never
// answers a query times out in the DNS phase; a server that closes the
// connection before answering fails conn_closed; a name that does not exist
// fails before connecting, without data.
func TestDoQReasons(t *testing.T) {
	ca := testcert.NewCA(t)
	cert := ca.Leaf(t, time.Time{}, time.Time{}, "127.0.0.1")
	env := testEnv(t, newResolver(nil), ca.Pool)
	deadline := func(t *testing.T) context.Context {
		ctx, cancel := context.WithTimeout(context.Background(), 600*time.Millisecond)
		t.Cleanup(cancel)
		return ctx
	}

	silent, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	ctx := deadline(t)
	res, err := DoQ(ctx, env, doqParams("127.0.0.1", netip.MustParseAddrPort(silent.LocalAddr().String()).Port(), 1))
	<-ctx.Done()
	wantReason(t, "silent", ctx, err, proto.CodeDNSFailed, proto.StatusTimeout, proto.CodeTimeout, proto.ReasonConnectTimeout)
	if res == nil || res.Server.IP != "127.0.0.1" || res.TLS != nil || len(res.Queries) != 0 {
		t.Errorf("silent: partial result = %+v", res)
	}

	held := startDoQ(t, cert, func(int, *dns.Msg) []byte { return hold })
	ctx = deadline(t)
	res, err = DoQ(ctx, env, doqParams("127.0.0.1", held.port, 1))
	<-ctx.Done()
	wantReason(t, "no answer", ctx, err, proto.CodeDNSFailed, proto.StatusTimeout, proto.CodeTimeout, proto.ReasonDNSTimeout)
	if res == nil || res.TLS == nil || len(res.Queries) != 1 || res.Queries[0].Ms != -1 {
		t.Errorf("no answer: partial result = %+v", res)
	}

	closing := startDoQ(t, cert, func(int, *dns.Msg) []byte { return closeConn })
	_, err = DoQ(context.Background(), env, doqParams("127.0.0.1", closing.port, 1))
	wantReason(t, "closed", context.Background(), err, proto.CodeDNSFailed, proto.StatusFailed, proto.CodeDNSFailed, proto.ReasonConnClosed)

	res, err = DoQ(context.Background(), testEnv(t, newResolver(nil), ca.Pool), doqParams("nx.test", 853, 1))
	wantReason(t, "nx", context.Background(), err, proto.CodeDNSFailed, proto.StatusFailed, proto.CodeDNSFailed, proto.ReasonDNSNotFound)
	// As DoT: a failed bootstrap is reported, nothing else of the task that never connected.
	if res == nil || res.BootstrapClass != proto.BootstrapNXDomain || res.Server.IP != "" || len(res.Queries) != 0 || res.TLS != nil {
		t.Errorf("a task whose lookup failed has its bootstrap only, got %+v", res)
	}
}

// TestDoQLaterQueryFails: a later query that gets no answer is -1 and ends
// the queries; the task stays ok with the first answer.
func TestDoQLaterQueryFails(t *testing.T) {
	wideLaterMargin(t)
	ca := testcert.NewCA(t)
	srv := startDoQ(t, ca.Leaf(t, time.Time{}, time.Time{}, "127.0.0.1"), func(n int, q *dns.Msg) []byte {
		if n == 1 {
			return pack(t, reply(q))
		}
		return hold
	})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	res, err := DoQ(ctx, testEnv(t, newResolver(nil), ca.Pool), doqParams("127.0.0.1", srv.port, 3))
	if err != nil || ctx.Err() != nil {
		t.Fatalf("err %v, ctx %v", err, ctx.Err())
	}
	if len(res.Queries) != 2 || res.Queries[0].Ms <= 0 || res.Queries[1].Ms != -1 || !res.Queries[1].Reused || res.DNS == nil {
		t.Fatalf("queries = %+v", res.Queries)
	}
}

// TestDoQNoLeaveForAnotherStream: a server that answers the first query and never
// lets the client open a second stream costs the later queries, not the first
// answer: they end before the task does.
func TestDoQNoLeaveForAnotherStream(t *testing.T) {
	wideLaterMargin(t)
	ca := testcert.NewCA(t)
	srv := startDoQStreams(t, ca.Leaf(t, time.Time{}, time.Time{}, "127.0.0.1"), 1, func(_ int, q *dns.Msg) []byte { return pack(t, reply(q)) })
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	res, err := DoQ(ctx, testEnv(t, newResolver(nil), ca.Pool), doqParams("127.0.0.1", srv.port, 3))
	if err != nil || ctx.Err() != nil {
		t.Fatalf("err %v, ctx %v", err, ctx.Err())
	}
	if len(res.Queries) != 2 || res.Queries[0].Ms <= 0 || res.Queries[1].Ms != -1 || res.DNS == nil || srv.streams.Load() != 1 {
		t.Fatalf("queries = %+v, %d streams", res.Queries, srv.streams.Load())
	}
}

// TestDoQGuard: a resolver whose name points into a private network is
// refused before anything is sent; an address the socket's re-check refuses
// is not reported, and no datagram reaches the server.
func TestDoQGuard(t *testing.T) {
	ca := testcert.NewCA(t)
	srv := startDoQ(t, ca.Leaf(t, time.Time{}, time.Time{}, "doq.test", "127.0.0.1"), okAnswer(t))
	r := newResolver(map[string][]string{"private.test": {"10.0.0.1"}, "doq.test": {"127.0.0.1"}})
	for _, host := range []string{"private.test", "10.0.0.1"} {
		res, err := DoQ(context.Background(), testEnv(t, r, ca.Pool), doqParams(host, 853, 1))
		switch {
		case !netguard.IsBlocked(err):
			t.Errorf("%s: %v, want blocked", host, err)
		case host == "private.test" && (res == nil || res.BootstrapClass != proto.BootstrapRefusedPrivate || res.Server.IP != ""):
			t.Errorf("%s: %+v, want the bootstrap refused_private without an address (as DoT)", host, res)
		case host != "private.test" && res != nil:
			t.Errorf("%s: %+v, want no data for an IP literal", host, res)
		}
	}
	env := testEnv(t, r, ca.Pool)
	env.Guard = &flipGuard{inner: netguardtest.Loopback(t, lo)}
	res, err := DoQ(context.Background(), env, doqParams("doq.test", srv.port, 1))
	if !netguard.IsBlocked(err) {
		t.Fatalf("refused at the socket: %v, want blocked", err)
	}
	if res == nil || res.Server.IP != "" || res.Server.Host != "doq.test" || len(res.Queries) != 0 {
		t.Errorf("refused at the socket: result %+v, want the server without its address", res)
	}
	if n := srv.conns.Load(); n != 0 {
		t.Errorf("%d connections reached the server", n)
	}
	valid(t, "result-doq.json", res)
}
