package encdnsprobe

import (
	"context"
	"crypto/tls"
	"encoding/hex"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/miekg/dns"

	"go.cloud.me/test-agent/internal/testcert"
	"go.cloud.me/test-agent/netguard"
	"go.cloud.me/test-agent/netguard/netguardtest"
	"go.cloud.me/test-agent/proto"
)

func dotParams(host string, port uint16, count int) proto.DoTParams {
	return proto.DoTParams{Host: host, Port: int(port), EncQuery: encQuery(count)}
}

func okAnswer(t *testing.T) func(int, *dns.Msg) []byte {
	return func(_ int, q *dns.Msg) []byte { return pack(t, reply(q)) }
}

// TestDoT: count queries on one TLS connection (one handshake, the later
// queries Reused), the query as asked (RD, CD, EDNS0 with DO, NSID and
// padding to a multiple of 128 bytes, a fresh ID the answer echoes), the
// first answer, the TLS session with the leaf key hash, and the timing.
func TestDoT(t *testing.T) {
	ca := testcert.NewCA(t)
	cert := ca.Leaf(t, time.Time{}, time.Time{}, "dot.test", "127.0.0.1")
	srv := startDoT(t, cert, okAnswer(t))
	r := newResolver(map[string][]string{"dot.test": {"127.0.0.1"}})
	p := dotParams("dot.test", srv.port, 3)
	p.DO, p.CD, p.NSID, p.Padding = true, true, true, true
	res, err := DoT(context.Background(), testEnv(t, r, ca.Pool), p)
	if err != nil {
		t.Fatal(err)
	}
	if res.Server != (proto.EncDNSServer{Host: "dot.test", IP: "127.0.0.1", Port: int(srv.port), SNI: "dot.test"}) {
		t.Errorf("server = %+v", res.Server)
	}
	if len(res.Queries) != 3 || res.Queries[0].Reused || !res.Queries[1].Reused || !res.Queries[2].Reused {
		t.Fatalf("queries = %+v, want 3, the later two reused", res.Queries)
	}
	for i, q := range res.Queries {
		if q.Ms <= 0 || q.Rcode != "NOERROR" {
			t.Errorf("query %d = %+v", i, q)
		}
	}
	if srv.handshakes.Load() != 1 || srv.queries.Load() != 3 {
		t.Errorf("server saw %d handshakes and %d queries, want 1 and 3", srv.handshakes.Load(), srv.queries.Load())
	}
	if r.count("dot.test") != 1 {
		t.Errorf("%d lookups, want 1", r.count("dot.test"))
	}
	tl := res.TLS
	if tl == nil || !tl.Verified || tl.VerifyError != "" || tl.ALPN != "dot" || tl.LeafSPKI != spki(t, cert) ||
		len(tl.Certs) != 2 || !slices.Contains(tl.Certs[0].SANs, "dot.test") {
		t.Fatalf("tls = %+v", tl)
	}
	d := res.DNS
	if d == nil || d.Rcode != "NOERROR" || !slices.Equal(d.Flags, []string{"rd", "ra", "cd"}) || len(d.Answers) != 1 ||
		d.Answers[0].Type != "A" || d.Answers[0].Data != "93.184.215.14" || d.Bytes == 0 || d.Padded || d.NSID != "" {
		t.Fatalf("dns = %+v", d)
	}
	tm := res.Timing
	if tm.ColdMs != res.Queries[0].Ms || tm.ConnectMs <= 0 || tm.TLSMs <= 0 || tm.FirstQueryMs <= 0 ||
		tm.FirstQueryMs >= tm.ColdMs || tm.TotalMs < tm.ColdMs || tm.DNSMs < 0 {
		t.Errorf("timing = %+v", tm)
	}
	got := srv.received()
	if len(got) != 3 {
		t.Fatalf("server decoded %d queries", len(got))
	}
	for i, q := range got {
		opt := q.IsEdns0()
		if !q.RecursionDesired || !q.CheckingDisabled || q.Response || opt == nil || opt.UDPSize() != ednsSize || !opt.Do() {
			t.Fatalf("query %d header/opt = %+v / %v", i, q.MsgHdr, opt)
		}
		var nsid, padding bool
		for _, o := range opt.Option {
			switch o.(type) {
			case *dns.EDNS0_NSID:
				nsid = true
			case *dns.EDNS0_PADDING:
				padding = true
			}
		}
		if !nsid || !padding || q.Question[0] != (dns.Question{Name: "example.com.", Qtype: dns.TypeA, Qclass: dns.ClassINET}) {
			t.Errorf("query %d: nsid %v padding %v question %v", i, nsid, padding, q.Question)
		}
	}
	srv.mu.Lock()
	for i, w := range srv.wires {
		if len(w)%padBlock != 0 {
			t.Errorf("query %d is %d bytes, not a multiple of %d", i, len(w), padBlock)
		}
	}
	if len(srv.alpns) != 1 || !slices.Equal(srv.alpns[0], []string{"dot"}) || srv.snis[0] != "dot.test" {
		t.Errorf("client hello: sni %v alpn %v", srv.snis, srv.alpns)
	}
	srv.mu.Unlock()
	valid(t, "result-dot.json", res)
}

// TestDoTIPLiteral: a resolver given as an IP literal is not looked up, sends
// no SNI and is verified against the certificate's IP addresses; tls_name
// replaces both.
func TestDoTIPLiteral(t *testing.T) {
	ca := testcert.NewCA(t)
	withIP := startDoT(t, ca.Leaf(t, time.Time{}, time.Time{}, "dot.test", "127.0.0.1"), okAnswer(t))
	nameOnly := startDoT(t, ca.Leaf(t, time.Time{}, time.Time{}, "dot.test"), okAnswer(t))
	r := newResolver(map[string][]string{})

	res, err := DoT(context.Background(), testEnv(t, r, ca.Pool), dotParams("127.0.0.1", withIP.port, 1))
	if err != nil || res.Server.SNI != "" || res.Timing.DNSMs != 0 || !res.TLS.Verified {
		t.Fatalf("ip literal: %+v, %v", res, err)
	}
	if sni := withIP.sni(0); sni != "" {
		t.Errorf("SNI %q sent for an IP literal", sni)
	}

	_, err = DoT(context.Background(), testEnv(t, r, ca.Pool), dotParams("127.0.0.1", nameOnly.port, 1))
	if !isFailure(err, proto.CodeTLSFailed, proto.ReasonTLSCertInvalid) {
		t.Fatalf("certificate without the IP: %v, want tls_failed/tls_cert_invalid", err)
	}

	p := dotParams("127.0.0.1", nameOnly.port, 1)
	p.TLSName = "dot.test"
	res, err = DoT(context.Background(), testEnv(t, r, ca.Pool), p)
	if err != nil || res.Server.SNI != "dot.test" || !res.TLS.Verified || nameOnly.sni(-1) != "dot.test" {
		t.Fatalf("tls_name: %+v, %v", res, err)
	}
	if n := r.count("127.0.0.1"); n != 0 {
		t.Errorf("%d lookups of the literal, want none", n)
	}
}

// TestDoTServerClosesAfterFirstQuery: the later queries fail (-1) and no
// further query is sent; the task is ok with the first answer.
func TestDoTServerClosesAfterFirstQuery(t *testing.T) {
	ca := testcert.NewCA(t)
	srv := startDoT(t, ca.Leaf(t, time.Time{}, time.Time{}, "127.0.0.1"), func(n int, q *dns.Msg) []byte {
		if n > 1 {
			return closeConn
		}
		return pack(t, reply(q))
	})
	res, err := DoT(context.Background(), testEnv(t, newResolver(nil), ca.Pool), dotParams("127.0.0.1", srv.port, 4))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Queries) != 2 || res.Queries[0].Ms <= 0 || res.Queries[1].Ms != -1 || !res.Queries[1].Reused ||
		res.Queries[1].Rcode != "" || res.DNS == nil {
		t.Fatalf("queries = %+v, dns %+v", res.Queries, res.DNS)
	}
	if srv.queries.Load() != 2 || srv.handshakes.Load() != 1 {
		t.Errorf("server saw %d queries over %d connections, want 2 over 1", srv.queries.Load(), srv.handshakes.Load())
	}
	valid(t, "result-dot.json", res)
}

// TestDoTLaterQueryRunsOutOfTime: a later query without an answer ends
// before the task's deadline (laterDeadline; here half the task's time before
// it, wideLaterMargin), so the task is ok when DoT returns (its context has not
// ended: the executor would report timeout otherwise) with the first answer,
// and that query is -1; no query follows it. A first answer that comes after
// laterDeadline leaves no time for another query: none is sent.
func TestDoTLaterQueryRunsOutOfTime(t *testing.T) {
	wideLaterMargin(t)
	ca := testcert.NewCA(t)
	cert := ca.Leaf(t, time.Time{}, time.Time{}, "127.0.0.1")
	srv := startDoT(t, cert, func(n int, q *dns.Msg) []byte {
		if n > 1 {
			return hold
		}
		return pack(t, reply(q))
	})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	res, err := DoT(ctx, testEnv(t, newResolver(nil), ca.Pool), dotParams("127.0.0.1", srv.port, 3))
	if err != nil || ctx.Err() != nil {
		t.Fatalf("err %v, context %v; want ok before the task's deadline", err, ctx.Err())
	}
	if len(res.Queries) != 2 || res.Queries[0].Ms <= 0 || res.Queries[1].Ms != -1 || !res.Queries[1].Reused ||
		res.DNS == nil || res.DNS.Rcode != "NOERROR" {
		t.Fatalf("queries %+v dns %+v", res.Queries, res.DNS)
	}
	if n := srv.queries.Load(); n != 2 {
		t.Errorf("%d queries reached the server, want 2", n)
	}
	valid(t, "result-dot.json", res)

	// A first answer that comes after laterDeadline: timeLeft stands in for the
	// clock (a real 250 ms window races a busy CI host), so no later query starts.
	defer func(f func(time.Time) bool) { timeLeft = f }(timeLeft)
	timeLeft = func(time.Time) bool { return false }
	fast := startDoT(t, cert, func(_ int, q *dns.Msg) []byte { return pack(t, reply(q)) })
	ctx, cancel = context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	res, err = DoT(ctx, testEnv(t, newResolver(nil), ca.Pool), dotParams("127.0.0.1", fast.port, 3))
	if err != nil || ctx.Err() != nil {
		t.Fatalf("first answer after the later deadline: err %v, context %v", err, ctx.Err())
	}
	if len(res.Queries) != 1 || res.Queries[0].Ms <= 0 || fast.queries.Load() != 1 {
		t.Fatalf("first answer after the later deadline: queries %+v, %d sent; want the first only", res.Queries, fast.queries.Load())
	}
}

// TestDoTBadCertificates: a certificate that does not verify ends the task
// before any query with tls_failed / tls_cert_invalid; the result carries the
// server, the timing and the certificate (verified false, the reason, the
// leaf key hash).
func TestDoTBadCertificates(t *testing.T) {
	ca, other := testcert.NewCA(t), testcert.NewCA(t)
	good := ca.Leaf(t, time.Time{}, time.Time{}, "dot.test", "127.0.0.1")
	expired := ca.Leaf(t, time.Now().Add(-48*time.Hour), time.Now().Add(-24*time.Hour), "dot.test", "127.0.0.1")
	r := newResolver(map[string][]string{"dot.test": {"127.0.0.1"}})
	for _, c := range []struct {
		name, tlsName string
		cert          tls.Certificate
		roots         *testcert.CA
		want          string
	}{
		{"unknown authority", "", good, other, proto.VerifyUnknownAuthority},
		{"name mismatch", "other.test", good, ca, proto.VerifyNameMismatch},
		{"expired", "", expired, ca, proto.VerifyExpired},
	} {
		srv := startDoT(t, c.cert, okAnswer(t))
		p := dotParams("dot.test", srv.port, 2)
		p.TLSName = c.tlsName
		res, err := DoT(context.Background(), testEnv(t, r, c.roots.Pool), p)
		if !isFailure(err, proto.CodeTLSFailed, proto.ReasonTLSCertInvalid) {
			t.Fatalf("%s: err = %v, want tls_failed/tls_cert_invalid", c.name, err)
		}
		wantReason(t, c.name, context.Background(), err, proto.CodeDNSFailed, proto.StatusFailed, proto.CodeTLSFailed, proto.ReasonTLSCertInvalid)
		if res == nil || res.TLS == nil || res.TLS.Verified || res.TLS.VerifyError != c.want || res.TLS.LeafSPKI != spki(t, c.cert) ||
			len(res.TLS.Certs) == 0 || res.Server.IP != "127.0.0.1" || len(res.Queries) != 0 || res.DNS != nil || res.Timing.ConnectMs <= 0 {
			t.Fatalf("%s: partial result = %+v (tls %+v)", c.name, res, res.TLS)
		}
		if n := srv.queries.Load(); n != 0 {
			t.Errorf("%s: %d queries sent despite the certificate", c.name, n)
		}
		valid(t, "result-dot.json", res)
	}
}

// TestDoTMalformedAnswers: an answer with another ID, for another question
// (a NOERROR answer without one too), without QR, or not a DNS message at
// all fails dns_failed / dns_malformed, with the TLS session in the result;
// an error answer without the question still needs the ID and QR.
func TestDoTMalformedAnswers(t *testing.T) {
	ca := testcert.NewCA(t)
	cert := ca.Leaf(t, time.Time{}, time.Time{}, "127.0.0.1")
	for _, c := range []struct {
		name   string
		answer func(q *dns.Msg) *dns.Msg
		raw    []byte
	}{
		{"other id", func(q *dns.Msg) *dns.Msg { m := reply(q); m.Id = q.Id + 1; return m }, nil},
		{"other name", func(q *dns.Msg) *dns.Msg { m := reply(q); m.Question[0].Name = "example.net."; return m }, nil},
		{"other type", func(q *dns.Msg) *dns.Msg { m := reply(q); m.Question[0].Qtype = dns.TypeAAAA; return m }, nil},
		{"no question", func(q *dns.Msg) *dns.Msg { m := reply(q); m.Question = nil; return m }, nil},
		{"not a response", func(q *dns.Msg) *dns.Msg { m := reply(q); m.Response = false; return m }, nil},
		{"error without question, other id", func(q *dns.Msg) *dns.Msg { return bareError(q.Id+1, true, dns.RcodeRefused) }, nil},
		{"error without question, not a response", func(q *dns.Msg) *dns.Msg { return bareError(q.Id, false, dns.RcodeRefused) }, nil},
		{"garbage", nil, []byte("<html>blocked</html>")},
	} {
		srv := startDoT(t, cert, func(_ int, q *dns.Msg) []byte {
			if c.raw != nil {
				return c.raw
			}
			return pack(t, c.answer(q))
		})
		res, err := DoT(context.Background(), testEnv(t, newResolver(nil), ca.Pool), dotParams("127.0.0.1", srv.port, 2))
		wantReason(t, c.name, context.Background(), err, proto.CodeDNSFailed, proto.StatusFailed, proto.CodeDNSFailed, proto.ReasonDNSMalformed)
		if res == nil || res.TLS == nil || !res.TLS.Verified || res.DNS != nil || len(res.Queries) != 1 || res.Queries[0].Ms != -1 {
			t.Fatalf("%s: partial result = %+v", c.name, res)
		}
		if n := srv.queries.Load(); n != 1 {
			t.Errorf("%s: %d queries, want 1 (none after a failed one)", c.name, n)
		}
	}
	// Case aside, the question is the same (RFC 4343).
	srv := startDoT(t, cert, func(_ int, q *dns.Msg) []byte {
		m := reply(q)
		m.Question[0].Name = "ExAmPlE.CoM."
		return pack(t, m)
	})
	if _, err := DoT(context.Background(), testEnv(t, newResolver(nil), ca.Pool), dotParams("127.0.0.1", srv.port, 1)); err != nil {
		t.Fatalf("question in other case: %v", err)
	}
}

// TestDoTEDNSAnswer: EDE (at most 8, texts printable and at most 256 bytes),
// NSID (printable as it is, otherwise hex, at most 128 bytes), padding, an
// rcode that is a result and not a failure.
func TestDoTEDNSAnswer(t *testing.T) {
	ca := testcert.NewCA(t)
	cert := ca.Leaf(t, time.Time{}, time.Time{}, "127.0.0.1")
	var edes []dns.EDNS0
	edes = append(edes, &dns.EDNS0_EDE{InfoCode: dns.ExtendedErrorCodeBlocked, ExtraText: "Blocked\x00 by\x7f policy\u200b"})
	edes = append(edes, &dns.EDNS0_EDE{InfoCode: dns.ExtendedErrorCodeFiltered, ExtraText: strings.Repeat("é", 200)})
	for i := 0; i < 9; i++ {
		edes = append(edes, &dns.EDNS0_EDE{InfoCode: uint16(i)})
	}
	for _, c := range []struct {
		name  string
		opts  []dns.EDNS0
		check func(t *testing.T, d *proto.EncDNSAnswer)
	}{
		{"ede", edes, func(t *testing.T, d *proto.EncDNSAnswer) {
			if len(d.EDE) != maxEDE || d.EDE[0] != (proto.EDE{Code: 15, Text: "Blocked by policy"}) ||
				d.EDE[1].Code != 17 || len(d.EDE[1].Text) != 256 || d.EDE[1].Text != strings.Repeat("é", 128) {
				t.Errorf("ede = %+v", d.EDE)
			}
		}},
		{"nsid printable", []dns.EDNS0{&dns.EDNS0_NSID{Code: dns.EDNS0NSID, Nsid: hex.EncodeToString([]byte("ns1.fra"))}}, func(t *testing.T, d *proto.EncDNSAnswer) {
			if d.NSID != "ns1.fra" {
				t.Errorf("nsid = %q", d.NSID)
			}
		}},
		{"nsid binary", []dns.EDNS0{&dns.EDNS0_NSID{Code: dns.EDNS0NSID, Nsid: "0102ff"}}, func(t *testing.T, d *proto.EncDNSAnswer) {
			if d.NSID != "0102ff" {
				t.Errorf("nsid = %q", d.NSID)
			}
		}},
		{"nsid long", []dns.EDNS0{&dns.EDNS0_NSID{Code: dns.EDNS0NSID, Nsid: hex.EncodeToString([]byte(strings.Repeat("n", 300)))}}, func(t *testing.T, d *proto.EncDNSAnswer) {
			if d.NSID != strings.Repeat("n", maxNSIDLen) {
				t.Errorf("nsid of %d bytes", len(d.NSID))
			}
		}},
		{"padding", []dns.EDNS0{&dns.EDNS0_PADDING{Padding: make([]byte, 40)}}, func(t *testing.T, d *proto.EncDNSAnswer) {
			if !d.Padded {
				t.Error("padding not seen")
			}
		}},
	} {
		srv := startDoT(t, cert, func(_ int, q *dns.Msg) []byte { return pack(t, reply(q, c.opts...)) })
		res, err := DoT(context.Background(), testEnv(t, newResolver(nil), ca.Pool), dotParams("127.0.0.1", srv.port, 1))
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		c.check(t, res.DNS)
		valid(t, "result-dot.json", res)
	}
	srv := startDoT(t, cert, func(_ int, q *dns.Msg) []byte {
		m := new(dns.Msg)
		m.SetRcode(q, dns.RcodeNameError)
		m.Authoritative = true
		return pack(t, m)
	})
	res, err := DoT(context.Background(), testEnv(t, newResolver(nil), ca.Pool), dotParams("127.0.0.1", srv.port, 2))
	if err != nil || res.DNS.Rcode != "NXDOMAIN" || res.Queries[1].Rcode != "NXDOMAIN" || len(res.DNS.Answers) != 0 ||
		res.DNS.Answers == nil || !slices.Equal(res.DNS.Flags, []string{"aa", "rd"}) {
		t.Fatalf("nxdomain: %+v, %v", res, err)
	}
}

// bareError is an error answer without the question (QDCOUNT 0).
func bareError(id uint16, response bool, rcode int) *dns.Msg {
	m := new(dns.Msg)
	m.Id, m.Response, m.Rcode = id, response, rcode
	return m
}

// TestDoTErrorWithoutQuestion: an error answer (FORMERR, NOTIMP, REFUSED)
// without the question is its rcode, the task ok; the ID must still match.
func TestDoTErrorWithoutQuestion(t *testing.T) {
	ca := testcert.NewCA(t)
	cert := ca.Leaf(t, time.Time{}, time.Time{}, "127.0.0.1")
	for rcode, want := range map[int]string{dns.RcodeFormatError: "FORMERR", dns.RcodeNotImplemented: "NOTIMP", dns.RcodeRefused: "REFUSED"} {
		srv := startDoT(t, cert, func(_ int, q *dns.Msg) []byte { return pack(t, bareError(q.Id, true, rcode)) })
		res, err := DoT(context.Background(), testEnv(t, newResolver(nil), ca.Pool), dotParams("127.0.0.1", srv.port, 2))
		if err != nil || res.DNS == nil || res.DNS.Rcode != want || len(res.DNS.Answers) != 0 || len(res.Queries) != 2 || res.Queries[1].Rcode != want {
			t.Fatalf("%s: %+v, %v", want, res, err)
		}
		valid(t, "result-dot.json", res)
	}
}

// TestDoTReasons: every phase fails with its own reason.
func TestDoTReasons(t *testing.T) {
	ca := testcert.NewCA(t)
	cert := ca.Leaf(t, time.Time{}, time.Time{}, "127.0.0.1")
	env := testEnv(t, newResolver(map[string][]string{"slow.test": {"127.0.0.1"}}), ca.Pool)
	deadline := func(t *testing.T) context.Context {
		ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
		t.Cleanup(cancel)
		return ctx
	}

	ctx := deadline(t)
	res, err := DoT(ctx, env, dotParams("127.0.0.1", silentServer(t), 1))
	<-ctx.Done()
	wantReason(t, "silent TLS", ctx, err, proto.CodeDNSFailed, proto.StatusTimeout, proto.CodeTimeout, proto.ReasonTLSTimeout)
	if res == nil || res.Server.IP != "127.0.0.1" || res.TLS != nil {
		t.Errorf("silent TLS: partial result = %+v", res)
	}

	held := startDoT(t, cert, func(int, *dns.Msg) []byte { return hold })
	ctx = deadline(t)
	_, err = DoT(ctx, env, dotParams("127.0.0.1", held.port, 1))
	<-ctx.Done()
	wantReason(t, "no answer", ctx, err, proto.CodeDNSFailed, proto.StatusTimeout, proto.CodeTimeout, proto.ReasonDNSTimeout)

	closing := startDoT(t, cert, func(int, *dns.Msg) []byte { return closeConn })
	_, err = DoT(context.Background(), env, dotParams("127.0.0.1", closing.port, 1))
	wantReason(t, "closed", context.Background(), err, proto.CodeDNSFailed, proto.StatusFailed, proto.CodeDNSFailed, proto.ReasonConnClosed)

	resetting := startDoT(t, cert, func(int, *dns.Msg) []byte { return resetConn })
	_, err = DoT(context.Background(), env, dotParams("127.0.0.1", resetting.port, 1))
	wantReason(t, "reset", context.Background(), err, proto.CodeDNSFailed, proto.StatusFailed, proto.CodeDNSFailed, proto.ReasonConnReset)

	res, err = DoT(context.Background(), env, dotParams("127.0.0.1", closedPort(t), 1))
	wantReason(t, "refused", context.Background(), err, proto.CodeDNSFailed, proto.StatusFailed, proto.CodeConnectRefused, proto.ReasonConnectRefused)
	if res == nil || res.Server.IP != "127.0.0.1" || len(res.Queries) != 0 {
		t.Errorf("refused: partial result = %+v", res)
	}

	res, err = DoT(context.Background(), env, dotParams("nx.test", 853, 1))
	wantReason(t, "nx", context.Background(), err, proto.CodeDNSFailed, proto.StatusFailed, proto.CodeDNSFailed, proto.ReasonDNSNotFound)
	// A failed bootstrap is reported, nothing else of the task that never connected.
	if res == nil || res.BootstrapClass != proto.BootstrapNXDomain || res.Server.IP != "" || len(res.Queries) != 0 || res.TLS != nil {
		t.Errorf("a task whose lookup failed has its bootstrap only, got %+v", res)
	}
}

// TestDoTGuard: a resolver whose name points into a private network is
// refused before anything is dialed (with its bootstrap class from v1.3, no
// address), and an address the dialer's re-check refuses is not reported.
func TestDoTGuard(t *testing.T) {
	ca := testcert.NewCA(t)
	srv := startDoT(t, ca.Leaf(t, time.Time{}, time.Time{}, "dot.test", "127.0.0.1"), okAnswer(t))
	r := newResolver(map[string][]string{"private.test": {"10.0.0.1"}, "dot.test": {"127.0.0.1"}})
	for _, host := range []string{"private.test", "10.0.0.1", "192.168.1.1"} {
		res, err := DoT(context.Background(), testEnv(t, r, ca.Pool), dotParams(host, 853, 1))
		switch {
		case !netguard.IsBlocked(err):
			t.Errorf("%s: %v, want blocked", host, err)
		case host == "private.test" && (res == nil || res.BootstrapClass != proto.BootstrapRefusedPrivate || res.Server.IP != "" ||
			res.BootstrapIPs != nil):
			t.Errorf("%s: %+v, want the bootstrap refused_private without an address", host, res)
		case host != "private.test" && res != nil:
			t.Errorf("%s: %+v, want no data for an IP literal", host, res)
		}
		wantReason(t, host, context.Background(), err, proto.CodeDNSFailed, proto.StatusFailed, proto.CodeBlockedByPolicy, "")
	}
	env := testEnv(t, r, ca.Pool)
	env.Guard = &flipGuard{inner: netguardtest.Loopback(t, lo)}
	res, err := DoT(context.Background(), env, dotParams("dot.test", srv.port, 1))
	if !netguard.IsBlocked(err) {
		t.Fatalf("refused at the dial: %v, want blocked", err)
	}
	if res == nil || res.Server.IP != "" || res.Server.Host != "dot.test" {
		t.Errorf("refused at the dial: result %+v, want the server without its address", res)
	}
	if n := srv.handshakes.Load(); n != 0 {
		t.Errorf("%d handshakes reached the server", n)
	}
	valid(t, "result-dot.json", res)
}
