package dnsprobe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/miekg/dns"

	"go.cloud.me/test-agent/netguard"
	"go.cloud.me/test-agent/netguard/netguardtest"
	"go.cloud.me/test-agent/probe/core"
	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/proto/schemacheck"
)

// valid fails the test unless v, marshalled to JSON, matches the protocol
// schema file (proto/schemacheck).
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

type fakeDNS struct {
	addr    netip.AddrPort
	queries atomic.Int32
}

// startDNS serves h over UDP and TCP on addr ("127.0.0.1:0" picks a port).
// With port 0 the UDP port the kernel picks may already be taken for TCP by
// another process, so it retries with a new port (fixed ports fail at once).
func startDNS(t *testing.T, addr string, h dns.HandlerFunc) *fakeDNS {
	t.Helper()
	netguardtest.NeedLoopback(t, netip.MustParseAddrPort(addr).Addr().String())
	pc, ln, ap := listenUDPTCP(t, addr)
	f := &fakeDNS{addr: ap}
	wrapped := dns.HandlerFunc(func(w dns.ResponseWriter, r *dns.Msg) {
		f.queries.Add(1)
		h(w, r)
	})
	for _, srv := range []*dns.Server{{PacketConn: pc, Handler: wrapped}, {Listener: ln, Handler: wrapped}} {
		started := make(chan struct{})
		srv.NotifyStartedFunc = func() { close(started) }
		go srv.ActivateAndServe()
		<-started
		t.Cleanup(func() { srv.Shutdown() })
	}
	return f
}

// listenUDPTCP opens a UDP and a TCP listener on the same address.
func listenUDPTCP(t *testing.T, addr string) (net.PacketConn, net.Listener, netip.AddrPort) {
	t.Helper()
	tries := 1
	if netip.MustParseAddrPort(addr).Port() == 0 {
		tries = 20
	}
	var lastErr error
	for i := 0; i < tries; i++ {
		pc, err := net.ListenPacket("udp", addr)
		if err != nil {
			t.Fatal(err)
		}
		ap := netip.MustParseAddrPort(pc.LocalAddr().String())
		ln, err := net.Listen("tcp", ap.String())
		if err == nil {
			return pc, ln, ap
		}
		pc.Close()
		lastErr = err
	}
	t.Fatal(lastErr)
	return nil, nil, netip.AddrPort{}
}

func rr(t *testing.T, s string) dns.RR {
	t.Helper()
	r, err := dns.NewRR(s)
	if err != nil {
		t.Fatalf("NewRR(%q): %v", s, err)
	}
	return r
}

// answerWith answers every question with "<qname> 300 IN <qtype> <data[qtype]>".
func answerWith(t *testing.T, data map[string]string) dns.HandlerFunc {
	return func(w dns.ResponseWriter, r *dns.Msg) {
		m := new(dns.Msg)
		m.SetReply(r)
		q := r.Question[0]
		typ := dns.TypeToString[q.Qtype]
		if d, ok := data[typ]; ok {
			m.Answer = append(m.Answer, rr(t, fmt.Sprintf("%s 300 IN %s %s", q.Name, typ, d)))
		} else {
			m.Rcode = dns.RcodeNameError
		}
		w.WriteMsg(m)
	}
}

func env(t *testing.T, allow ...netip.Addr) Env {
	return Env{Guard: netguardtest.Loopback(t, allow...), QueryTimeout: 500 * time.Millisecond, PollutionWait: 300 * time.Millisecond}
}

var loAddr = netip.MustParseAddr("127.0.0.1")

func TestQueryAllRecordTypes(t *testing.T) {
	data := map[string]string{
		"A":     "93.184.215.14",
		"AAAA":  "2606:2800:21f:cb07:6820:80da:af6b:8b2c",
		"CNAME": "target.example.com.",
		"MX":    "10 mx.example.com.",
		"NS":    "ns1.example.com.",
		"TXT":   `"v=spf1 -all"`,
		"SRV":   "10 5 443 svc.example.com.",
		"PTR":   "dns.google.",
		"CAA":   `0 issue "letsencrypt.org"`,
		"SOA":   "ns1.example.com. admin.example.com. 1 7200 3600 1209600 300",
	}
	srv := startDNS(t, "127.0.0.1:0", answerWith(t, data))
	for typ, want := range data {
		name := "example.com"
		wantName := "example.com."
		if typ == "PTR" {
			name, wantName = "8.8.8.8", "8.8.8.8.in-addr.arpa."
		}
		res, err := Query(context.Background(), env(t, loAddr), proto.DNSParams{Name: name, Type: typ, Resolver: srv.addr.String(), Transport: "udp"})
		if err != nil {
			t.Fatalf("%s: %v", typ, err)
		}
		if res.Rcode != "NOERROR" || res.Resolver != srv.addr.String() || res.Transport != "udp" || res.TimeMs <= 0 {
			t.Fatalf("%s: result %+v", typ, res)
		}
		if len(res.Answers) != 1 || res.Answers[0].Type != typ || res.Answers[0].Name != wantName || res.Answers[0].TTL != 300 {
			t.Fatalf("%s: answers %+v", typ, res.Answers)
		}
		if got := res.Answers[0].Data; got != want {
			t.Errorf("%s data = %q, want %q", typ, got, want)
		}
		valid(t, "result-dns.json", res)
	}
}

func TestQueryTCPAndTruncation(t *testing.T) {
	tcpSrv := startDNS(t, "127.0.0.1:0", answerWith(t, map[string]string{"A": "192.0.2.4"}))
	res, err := Query(context.Background(), env(t, loAddr), proto.DNSParams{Name: "example.com", Type: "A", Resolver: tcpSrv.addr.String(), Transport: "tcp"})
	if err != nil || res.Transport != "tcp" || len(res.Answers) != 1 {
		t.Fatalf("tcp: %+v, %v", res, err)
	}
	// Over UDP the server only says "truncated"; over TCP it answers.
	trunc := startDNS(t, "127.0.0.1:0", func(w dns.ResponseWriter, r *dns.Msg) {
		m := new(dns.Msg)
		m.SetReply(r)
		if w.LocalAddr().Network() == "udp" {
			m.Truncated = true
		} else {
			m.Answer = append(m.Answer, rr(t, r.Question[0].Name+" 60 IN A 198.51.100.8"))
		}
		w.WriteMsg(m)
	})
	res, err = Query(context.Background(), env(t, loAddr), proto.DNSParams{Name: "example.com", Type: "A", Resolver: trunc.addr.String(), Transport: "udp"})
	// The answer came over TCP: its time is the read's (rx_clock user).
	if err != nil || res.Transport != "tcp" || len(res.Answers) != 1 || res.Answers[0].Data != "198.51.100.8" ||
		res.RxClock != proto.RxClockUser {
		t.Fatalf("truncation fallback: %+v, %v", res, err)
	}
}

func TestQueryRcodeAndSystemResolver(t *testing.T) {
	srv := startDNS(t, "127.0.0.1:0", answerWith(t, map[string]string{}))
	e := Env{
		// The real guard (no loopback allowance): the system resolver is exempt.
		Guard:        netguardtest.Guard(t, netguard.LocalNets{}),
		SystemDNS:    func() (netip.AddrPort, error) { return srv.addr, nil },
		QueryTimeout: 500 * time.Millisecond,
	}
	res, err := Query(context.Background(), e, proto.DNSParams{Name: "nx.example.com", Type: "A", Transport: "udp"})
	// The system resolver is the hoster's (often its home router): the result
	// names it "system", never by its address.
	if err != nil || res.Rcode != "NXDOMAIN" || res.Resolver != "system" {
		t.Fatalf("system resolver NXDOMAIN: %+v, %v", res, err)
	}
	// The same address given as the task's resolver is blocked: only the
	// hoster-configured resolver may be private.
	_, err = Query(context.Background(), e, proto.DNSParams{Name: "example.com", Type: "A", Resolver: srv.addr.String(), Transport: "udp"})
	if !netguard.IsBlocked(err) {
		t.Fatalf("task resolver on loopback: %v, want blocked", err)
	}
	if srv.queries.Load() != 1 {
		t.Fatalf("server saw %d queries, want 1 (the blocked one must send nothing)", srv.queries.Load())
	}
}

// TestSystemResolverAnswersAreChecked: the system resolver is the hoster's and
// may answer from its own network (split-horizon DNS, the router's dnsmasq
// leases and /etc/hosts, a company or cluster resolver). When an answer points
// there — an address the guard refuses (private, loopback, link-local, the
// node's own subnets, gateways or public address, also inside an IPv4-mapped
// or NAT64 address), in the answer or the additional section, an SVCB/HTTPS
// address hint, or a CNAME, SRV, MX, NS or SVCB target that is a local name —
// the lookup still ends ok, with its rcode and time, but without any record and
// with answers_blocked and the reason local_answer: the hoster's network stays
// hidden, and a hijack test can still conclude (a sinkhole or a captive page in
// the LAN answers like that). Public answers are reported, the resolver is
// "system".
func TestSystemResolverAnswersAreChecked(t *testing.T) {
	var answers []string
	var mu sync.Mutex
	srv := startDNS(t, "127.0.0.1:0", func(w dns.ResponseWriter, r *dns.Msg) {
		m := new(dns.Msg)
		m.SetReply(r)
		mu.Lock()
		for _, a := range answers {
			if x, ok := strings.CutPrefix(a, "EXTRA "); ok {
				m.Extra = append(m.Extra, rr(t, x))
			} else {
				m.Answer = append(m.Answer, rr(t, r.Question[0].Name+" 300 IN "+a))
			}
		}
		mu.Unlock()
		w.WriteMsg(m)
	})
	guard := netguardtest.Guard(t, netguard.LocalNets{Prefixes: []netip.Prefix{netip.MustParsePrefix("45.76.10.0/24")},
		Gateways: []netip.Addr{netip.MustParseAddr("61.140.1.1")}}, "93.184.0.7/32")
	e := Env{Guard: guard, SystemDNS: func() (netip.AddrPort, error) { return srv.addr, nil }, QueryTimeout: 500 * time.Millisecond}
	query := func(e Env, typ string, set ...string) (*proto.DNSResult, error) {
		mu.Lock()
		answers = set
		mu.Unlock()
		name := "db.corp.example.com"
		if typ == "PTR" {
			name = "93.184.215.14"
		}
		return Query(context.Background(), e, proto.DNSParams{Name: name, Type: typ, Transport: "udp"})
	}
	for _, c := range []struct {
		typ string
		set []string
	}{
		{"A", []string{"A 10.0.0.5"}},
		{"A", []string{"A 93.184.215.14", "A 192.168.1.20"}},
		{"A", []string{"A 0.0.0.0"}},
		{"A", []string{"A 127.0.0.1"}},
		{"A", []string{"A 100.64.3.4"}},
		{"AAAA", []string{"AAAA fd00::5"}},
		{"AAAA", []string{"AAAA fe80::1"}},
		{"AAAA", []string{"AAAA ::ffff:10.0.0.5"}},
		{"AAAA", []string{"AAAA 64:ff9b::a00:5"}},
		{"A", []string{"A 45.76.10.20"}}, // the node's own subnet
		{"A", []string{"A 61.140.1.1"}},  // its gateway
		{"A", []string{"A 93.184.0.7"}},  // its own public address (blocklist)
		{"A", []string{"CNAME db.corp.example.com.", "A 172.16.0.9"}},
		{"A", []string{"HTTPS 1 . alpn=h2 ipv4hint=10.0.0.1"}},
		{"A", []string{"SVCB 1 svc.example.com. ipv6hint=fd00::1"}},
		{"SRV", []string{"SRV 0 5 443 svc.example.com.", "EXTRA svc.example.com. 300 IN A 10.1.2.3"}},
		{"MX", []string{"MX 10 mx.example.com.", "EXTRA mx.example.com. 300 IN AAAA fd00::25"}},
		{"CNAME", []string{"CNAME nas.lan."}},
		{"SRV", []string{"SRV 0 5 389 dc1.corp."}},
		{"MX", []string{"MX 10 mail.localdomain."}},
		{"NS", []string{"NS ns1.fritz.box."}},
		{"A", []string{"SVCB 1 printer.local."}},
		{"PTR", []string{"PTR nas.lan."}},
		{"PTR", []string{"PTR nas."}}, // a single label: a name only the LAN knows
		{"SOA", []string{"SOA dc01.corp. hostmaster.example.com. 7 900 600 86400 3600"}},
		{"SOA", []string{"SOA ns1.example.com. admin.corp. 7 900 600 86400 3600"}},
		{"SOA", []string{"SOA nas. . 7 900 600 86400 3600"}},
	} {
		res, err := query(e, c.typ, c.set...)
		if err != nil || res == nil {
			t.Errorf("%v: %v, want ok", c.set, err)
			continue
		}
		if !res.AnswersBlocked || res.BlockedReason != proto.BlockedLocalAnswer || len(res.Answers) != 0 ||
			res.Resolver != SystemResolverName || res.Rcode != "NOERROR" || res.TimeMs <= 0 {
			t.Errorf("%v: %+v, want no records, answers_blocked and %s", c.set, res, proto.BlockedLocalAnswer)
		}
		valid(t, "result-dns.json", res)
	}
	res, err := query(e, "A", "A 93.184.215.14", "AAAA 2606:2800:21f:cb07:6820:80da:af6b:8b2c", "TXT \"v=spf1 -all\"",
		"EXTRA ns1.example.com. 300 IN A 93.184.215.15", "MX 10 mail.example.com.", "SVCB 0 svc.example.net.")
	if err != nil || len(res.Answers) != 5 || res.AnswersBlocked || res.BlockedReason != "" || res.Resolver != SystemResolverName {
		t.Fatalf("public answers: %+v, %v", res, err)
	}
	valid(t, "result-dns.json", res)
	// Public answers that only look odd stay: an address of the well-known
	// NAT64 prefix around a public IPv4 (DNS64), the null MX and the SVCB
	// target "." (the owner itself), a public reverse name.
	for _, c := range []struct {
		typ string
		set []string
	}{
		{"AAAA", []string{"AAAA 64:ff9b::808:808"}},
		{"MX", []string{"MX 0 ."}},
		{"A", []string{"HTTPS 1 . alpn=h2 ipv4hint=93.184.215.14"}},
		{"CNAME", []string{"CNAME edge.example.net."}},
		{"PTR", []string{"PTR dns.google."}},
		{"SOA", []string{"SOA ns1.example.com. hostmaster.example.com. 7 900 600 86400 3600"}},
		{"SOA", []string{"SOA . . 7 900 600 86400 3600"}},
	} {
		if res, err := query(e, c.typ, c.set...); err != nil || res.AnswersBlocked || len(res.Answers) != len(c.set) {
			t.Errorf("%v: %+v, %v; want the answer shown", c.set, res, err)
		}
	}
	// A fake-IP resolver (Clash/OpenClash answer from the benchmarking range
	// 198.18.0.0/15) or a local NAT64 prefix (64:ff9b:1::/48, RFC 8215) answers
	// every name with a synthetic address. From 1.3.0 the lookup stays ok with
	// the records as they came and the flag synthetic: the center keeps such an
	// answer only where it is exactly its own answer for a full recursion
	// task's one-time name, and fails every other one on the node as older
	// agents did. The guard is not asked about the synthetic address.
	for _, set := range [][]string{{"A 198.18.0.7"}, {"A 198.19.255.254"}, {"A 93.184.215.14", "A 198.18.3.4"}, {"AAAA 64:ff9b:1::a00:1"},
		{"CNAME edge.example.net.", "A 198.19.4.5"}} {
		typ := strings.Fields(set[0])[0]
		if typ == "CNAME" {
			typ = "A"
		}
		res, err := query(e, typ, set...)
		if err != nil || res == nil {
			t.Errorf("%v: %+v, %v; want ok", set, res, err)
			continue
		}
		if !res.Synthetic || res.AnswersBlocked || res.BlockedReason != "" || len(res.Answers) != len(set) || res.Resolver != SystemResolverName ||
			res.Rcode != "NOERROR" || res.TimeMs <= 0 {
			t.Errorf("%v: %+v, want the records as they came, flagged synthetic", set, res)
		}
		valid(t, "result-dns.json", res)
	}
	// A synthetic address next to one of the node's own network: the answer is
	// still withheld (local_answer), and flagged.
	if res, err := query(e, "A", "A 198.18.0.7", "A 10.0.0.5"); err != nil || !res.AnswersBlocked || len(res.Answers) != 0 || !res.Synthetic {
		t.Errorf("synthetic and local: %+v, %v; want withheld and flagged", res, err)
	}
	// Ordinary public answers carry no flag.
	if res, err := query(e, "A", "A 93.184.215.14"); err != nil || res.Synthetic {
		t.Errorf("public answer flagged: %+v, %v", res, err)
	}
	// Without its own networks the node cannot tell a local answer from a
	// public one: that is a failure on the node (internal), never local_answer.
	blind, err := netguard.New(netguard.Options{LocalNets: func() (netguard.LocalNets, error) { return netguard.LocalNets{}, errors.New("no /proc") }})
	if err != nil {
		t.Fatal(err)
	}
	unknown := e
	unknown.Guard = blind
	res, err = query(unknown, "A", "A 93.184.215.14")
	if err == nil || res != nil {
		t.Errorf("local networks unavailable: %+v, %v; want failed/internal", res, err)
	} else if st, code := core.Classify(context.Background(), err, proto.CodeDNSFailed); st != proto.StatusFailed || code != proto.CodeInternal {
		t.Errorf("local networks unavailable: %v → %s/%s, want failed/internal", err, st, code)
	}
	if err != nil && (strings.Contains(err.Error(), "93.184") || netguard.IsBlocked(err)) {
		t.Errorf("local networks unavailable: error %q names the answer or is a block", err)
	}
	// A resolver the task names answers as it does; only the hoster's own
	// resolver speaks for the node's network.
	mu.Lock()
	answers = []string{"A 10.0.0.5"}
	mu.Unlock()
	named := Env{Guard: netguardtest.Loopback(t, loAddr), QueryTimeout: 500 * time.Millisecond}
	if res, err := Query(context.Background(), named, proto.DNSParams{Name: "db.corp.example.com", Type: "A", Resolver: srv.addr.String(), Transport: "udp"}); err != nil ||
		len(res.Answers) != 1 || res.AnswersBlocked || res.Resolver != srv.addr.String() {
		t.Fatalf("task resolver: %+v, %v", res, err)
	}
	// Nor is a named resolver's synthetic-range answer flagged: the flag is
	// about the hoster's resolver only, and the answer comes as it is (as before).
	mu.Lock()
	answers = []string{"A 198.19.4.5"}
	mu.Unlock()
	if res, err := Query(context.Background(), named, proto.DNSParams{Name: "db.corp.example.com", Type: "A", Resolver: srv.addr.String(), Transport: "udp"}); err != nil ||
		len(res.Answers) != 1 || res.Synthetic || res.AnswersBlocked {
		t.Fatalf("task resolver, benchmarking answer: %+v, %v", res, err)
	}
}

// TestRecordsAreCapped: one packet (up to 64 KB over TCP, names compressed to
// two bytes each) can hold thousands of records; only MaxRecords of them are
// converted, so a hostile server cannot make a small node render megabytes.
func TestRecordsAreCapped(t *testing.T) {
	var rrs []dns.RR
	for i := 0; i < 3*MaxRecords; i++ {
		rrs = append(rrs, rr(t, fmt.Sprintf("a%d.example.com. 300 IN A 93.184.215.14", i)))
	}
	if got := Records(rrs); len(got) != MaxRecords {
		t.Fatalf("records = %d, want %d", len(got), MaxRecords)
	}
}

func TestQueryBlockedResolvers(t *testing.T) {
	e := Env{Guard: netguardtest.Guard(t, netguard.LocalNets{}), QueryTimeout: 200 * time.Millisecond}
	for _, r := range []string{"192.168.1.1", "10.0.0.1:53", "169.254.169.254", "[::1]:53", "100.100.100.200", "0.0.0.0"} {
		if _, err := Query(context.Background(), e, proto.DNSParams{Name: "example.com", Type: "A", Resolver: r, Transport: "udp"}); !netguard.IsBlocked(err) {
			t.Errorf("resolver %s: %v, want blocked", r, err)
		}
	}
}

func TestQuerySilentResolverTimesOut(t *testing.T) {
	silent := startDNS(t, "127.0.0.1:0", func(dns.ResponseWriter, *dns.Msg) {})
	start := time.Now()
	_, err := Query(context.Background(), env(t, loAddr), proto.DNSParams{Name: "example.com", Type: "A", Resolver: silent.addr.String(), Transport: "udp"})
	if st, code := core.Classify(context.Background(), err, proto.CodeDNSFailed); st != proto.StatusFailed || code != proto.CodeTimeout {
		t.Fatalf("silent resolver: %v → %s/%s, want failed/timeout", err, st, code)
	}
	if silent.queries.Load() != 2 {
		t.Fatalf("UDP must be tried twice, server saw %d", silent.queries.Load())
	}
	if d := time.Since(start); d < 900*time.Millisecond || d > 3*time.Second {
		t.Fatalf("took %v, want about 2 × 500 ms", d)
	}
}

func TestParseResolvConf(t *testing.T) {
	got := ParseResolvConf([]byte("# generated\nsearch lan\nnameserver 202.96.128.86\nnameserver  2001:4860:4860::8888\nnameserver bogus\noptions edns0\n"))
	if len(got) != 2 || got[0].String() != "202.96.128.86" || got[1].String() != "2001:4860:4860::8888" {
		t.Fatalf("resolv.conf = %v", got)
	}
	got = ParseResolvConf([]byte("server=114.114.114.114\nserver=/lan/192.168.1.1\nserver=8.8.8.8#5353\n"))
	if len(got) != 1 || got[0].String() != "114.114.114.114" {
		t.Fatalf("dnsmasq = %v", got)
	}
}

// budgetGuard passes the first n checks for loopback and refuses every later
// one, like a guard whose background refresh of the local networks failed
// between Query's own check of the resolver and the dialer's re-check.
type budgetGuard struct {
	inner netguard.Checker
	left  atomic.Int32
}

func newBudgetGuard(t *testing.T, n int32) *budgetGuard {
	g := &budgetGuard{inner: netguardtest.Loopback(t, loAddr)}
	g.left.Store(n)
	return g
}

func (g *budgetGuard) Check(ip netip.Addr) error {
	if g.left.Add(-1) < 0 {
		return &netguard.BlockedError{IP: ip, Reason: netguard.ReasonLocalUnknown}
	}
	return g.inner.Check(ip)
}

// wantBlockedPolicy fails the test unless err is what the executor turns into
// failed/blocked_by_policy, and not into a timeout or a lost query.
func wantBlockedPolicy(t *testing.T, err error) {
	t.Helper()
	if !netguard.IsBlocked(err) {
		t.Fatalf("err = %v, want a netguard block", err)
	}
	if st, code := core.Classify(context.Background(), err, proto.CodeDNSFailed); st != proto.StatusFailed || code != proto.CodeBlockedByPolicy {
		t.Fatalf("classified as %s/%s, want failed/blocked_by_policy", st, code)
	}
}

func TestQueryBlockedAtDialIsNotTimeout(t *testing.T) {
	srv := startDNS(t, "127.0.0.1:0", answerWith(t, map[string]string{"A": "192.0.2.4"}))
	for _, transport := range []string{"udp", "tcp"} {
		before := srv.queries.Load()
		g := newBudgetGuard(t, 1) // Query's check passes, the dialer's re-check does not
		start := time.Now()
		res, err := Query(context.Background(), Env{Guard: g, QueryTimeout: 500 * time.Millisecond},
			proto.DNSParams{Name: "example.com", Type: "A", Resolver: srv.addr.String(), Transport: transport})
		wantBlockedPolicy(t, err)
		if res != nil {
			t.Errorf("%s: result %+v with a block", transport, res)
		}
		if d := time.Since(start); d > 300*time.Millisecond {
			t.Errorf("%s: took %v; a block must end the query at once, not wait for a timeout", transport, d)
		}
		if n := srv.queries.Load() - before; n != 0 {
			t.Errorf("%s: server saw %d queries, want 0", transport, n)
		}
	}
}

func TestQueryBlockedOnUDPRetryIsNotTimeout(t *testing.T) {
	silent := startDNS(t, "127.0.0.1:0", func(dns.ResponseWriter, *dns.Msg) {})
	g := newBudgetGuard(t, 2) // Query's check and the first UDP dial pass; the retry's dial is refused
	_, err := Query(context.Background(), Env{Guard: g, QueryTimeout: 300 * time.Millisecond},
		proto.DNSParams{Name: "example.com", Type: "A", Resolver: silent.addr.String(), Transport: "udp"})
	wantBlockedPolicy(t, err)
	if n := silent.queries.Load(); n != 1 {
		t.Fatalf("server saw %d queries, want 1 (the retry was blocked)", n)
	}
}

func TestQueryBlockedOnTCPFallbackIsNotTimeout(t *testing.T) {
	trunc := startDNS(t, "127.0.0.1:0", func(w dns.ResponseWriter, r *dns.Msg) {
		m := new(dns.Msg)
		m.SetReply(r)
		m.Truncated = true
		w.WriteMsg(m)
	})
	g := newBudgetGuard(t, 2) // Query's check and the UDP dial pass; the TCP re-query's dial is refused
	_, err := Query(context.Background(), Env{Guard: g, QueryTimeout: 500 * time.Millisecond},
		proto.DNSParams{Name: "example.com", Type: "A", Resolver: trunc.addr.String(), Transport: "udp"})
	wantBlockedPolicy(t, err)
	if n := trunc.queries.Load(); n != 1 {
		t.Fatalf("server saw %d queries, want 1 (only the UDP one)", n)
	}
}

func TestQueryInvalidParamsFailNotRejected(t *testing.T) {
	e := env(t, loAddr)
	for name, p := range map[string]proto.DNSParams{
		"type":      {Name: "example.com", Type: "BOGUS", Transport: "udp"},
		"transport": {Name: "example.com", Type: "A", Resolver: "127.0.0.1:53", Transport: "sctp"},
		"resolver":  {Name: "example.com", Type: "A", Resolver: "not-an-ip", Transport: "udp"},
	} {
		_, err := Query(context.Background(), e, p)
		if st, code := core.Classify(context.Background(), err, proto.CodeDNSFailed); st != proto.StatusFailed || code != proto.CodeInvalidParams {
			t.Errorf("%s: %v → %s/%s, want failed/invalid_params", name, err, st, code)
		}
	}
}

func TestSystemResolverFiles(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	old, oldUID := ResolvConfPaths, trustedUID
	trustedUID = uint32(os.Getuid()) // t.TempDir() may be under /tmp
	t.Cleanup(func() { ResolvConfPaths, trustedUID = old, oldUID })
	// A missing file and a file without a resolver are skipped; the first
	// resolver of the first file that has one wins, on port 53.
	ResolvConfPaths = []string{
		filepath.Join(dir, "missing"),
		write("empty", "# nothing\nsearch lan\n"),
		write("isp", "nameserver 202.96.128.86\nnameserver 8.8.8.8\n"),
		write("local", "nameserver 127.0.0.1\n"),
	}
	if ap, err := SystemResolver(); err != nil || ap != netip.MustParseAddrPort("202.96.128.86:53") {
		t.Fatalf("SystemResolver = %v, %v", ap, err)
	}
	ResolvConfPaths = ResolvConfPaths[:2]
	if ap, err := SystemResolver(); err == nil {
		t.Fatalf("SystemResolver without any resolver = %v, want an error", ap)
	}
	// A DNS task then fails with dns_failed instead of guessing a resolver.
	_, err := Query(context.Background(), env(t), proto.DNSParams{Name: "example.com", Type: "A", Transport: "udp"})
	if st, code := core.Classify(context.Background(), err, proto.CodeInternal); st != proto.StatusFailed || code != proto.CodeDNSFailed {
		t.Fatalf("no system resolver: %v → %s/%s, want failed/dns_failed", err, st, code)
	}
}

// cancelReturnBudget is how long after a cancel a probe may take to return.
// A probe that only notices the cancel when its socket deadline passes takes
// the whole wait (3 s in the tests that use it); one that closes its socket
// at the cancel takes milliseconds. The aim is 200 ms; the budget is 500 ms so
// that a busy test runner does not fail a probe that returned at once, while a
// probe that regressed to 300-900 ms still does.
const cancelReturnBudget = 500 * time.Millisecond

// cancelOnQuery returns a DNS handler that never answers and cancels the task
// the moment the first query reaches it, so the probe is certainly waiting for
// an answer then, and the time it did that (nil until a query came).
func cancelOnQuery(cancel context.CancelFunc) (dns.HandlerFunc, *atomic.Pointer[time.Time]) {
	var at atomic.Pointer[time.Time]
	return func(dns.ResponseWriter, *dns.Msg) {
		now := time.Now()
		if at.CompareAndSwap(nil, &now) {
			cancel()
		}
	}, &at
}

// wantReturnedAtOnce fails the test unless a probe that returned at returned
// did so within cancelReturnBudget of the cancel cancelOnQuery made.
func wantReturnedAtOnce(t *testing.T, cancelledAt *atomic.Pointer[time.Time], returned time.Time) {
	t.Helper()
	at := cancelledAt.Load()
	if at == nil {
		t.Fatal("the server never saw the query: the probe was not waiting for an answer")
	}
	if d := returned.Sub(*at); d > cancelReturnBudget {
		t.Errorf("returned %v after the cancel, want within %v", d, cancelReturnBudget)
	}
}

// TestQueryCancelDuringWaitReturnsAtOnce: a task cancelled while the query
// waits for the answer ends at once, over UDP and over TCP. miekg/dns only
// obeys the context's deadline, so without closing the connection at the
// cancel the probe returned only when its read deadline (the whole query
// timeout, 3 s here) passed.
func TestQueryCancelDuringWaitReturnsAtOnce(t *testing.T) {
	for _, transport := range []string{"udp", "tcp"} {
		t.Run(transport, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			h, cancelledAt := cancelOnQuery(cancel)
			srv := startDNS(t, "127.0.0.1:0", h)
			e := env(t, loAddr)
			e.QueryTimeout = 3 * time.Second
			_, err := Query(ctx, e, proto.DNSParams{Name: "example.com", Type: "A", Resolver: srv.addr.String(), Transport: transport})
			returned := time.Now()
			wantReturnedAtOnce(t, cancelledAt, returned)
			if st, _ := core.Classify(ctx, err, proto.CodeDNSFailed); st != proto.StatusCancelled || !errors.Is(err, context.Canceled) {
				t.Errorf("err = %v (%s), want the task's cancellation", err, st)
			}
		})
	}
}

// hungDialer returns a dialer whose connect to a network starting with
// prefix ("" = every network) never completes by itself: ControlContext runs
// before the kernel connect, so nothing is ever sent, and waits for the
// dial's context. That is how a resolver that silently drops SYNs looks to
// the caller, without any packet leaving the test. The 5 s cap turns an
// unbounded connect into a test failure instead of a hang. dials counts the
// connects that hung.
func hungDialer(dials *atomic.Int32, prefix string) *net.Dialer {
	return &net.Dialer{ControlContext: func(ctx context.Context, network, _ string, _ syscall.RawConn) error {
		if !strings.HasPrefix(network, prefix) {
			return nil
		}
		dials.Add(1)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Second):
			return errors.New("test: the connect was never bounded")
		}
	}}
}

var hungServer = netip.MustParseAddrPort("127.0.0.1:53")

func TestExchangeBoundsHungConnect(t *testing.T) {
	const attempt = 300 * time.Millisecond
	for _, tc := range []struct {
		transport string
		tries     int
	}{{"tcp", 1}, {"udp", 2}} {
		var dials atomic.Int32
		ctx := context.Background() // no task deadline: only the attempt's own bound can end the connect
		start := time.Now()
		_, _, _, err := exchange(ctx, hungDialer(&dials, ""), hungServer, newQuery("example.com.", dns.TypeA, true), tc.transport, attempt, tc.tries, nil)
		d, want := time.Since(start), time.Duration(tc.tries)*attempt
		if !isTimeout(err) {
			t.Errorf("%s: err = %v, want a timeout", tc.transport, err)
		}
		// An attempt that runs out is a lost query (failed/timeout), not the task running out.
		if st, code := core.Classify(ctx, err, proto.CodeDNSFailed); st != proto.StatusFailed || code != proto.CodeTimeout {
			t.Errorf("%s: %v → %s/%s, want failed/timeout", tc.transport, err, st, code)
		}
		if d < want-50*time.Millisecond || d > want+700*time.Millisecond {
			t.Errorf("%s: took %v, want about %d × %v", tc.transport, d, tc.tries, attempt)
		}
		if int(dials.Load()) != tc.tries {
			t.Errorf("%s: %d connects, want %d (one per attempt)", tc.transport, dials.Load(), tc.tries)
		}
	}
}

// The task's own deadline still ends everything at once: no retry, and the
// caller classifies it from its context as the task running out.
func TestExchangeHungConnectTaskDeadlineWins(t *testing.T) {
	var dials atomic.Int32
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, _, _, err := exchange(ctx, hungDialer(&dials, ""), hungServer, newQuery("example.com.", dns.TypeA, true), "udp", 5*time.Second, 2, nil)
	if d := time.Since(start); d > time.Second {
		t.Errorf("took %v, want about the task's 200 ms", d)
	}
	if dials.Load() != 1 {
		t.Errorf("%d connects, want 1 (no retry once the task is over)", dials.Load())
	}
	if st, code := core.Classify(ctx, err, proto.CodeDNSFailed); st != proto.StatusTimeout || code != proto.CodeTimeout {
		t.Errorf("%v → %s/%s, want timeout/timeout", err, st, code)
	}
}

// A truncated UDP answer is re-asked over TCP; a TCP connect that hangs is
// bounded by the attempt too.
func TestExchangeTCPFallbackConnectIsBounded(t *testing.T) {
	trunc := startDNS(t, "127.0.0.1:0", func(w dns.ResponseWriter, r *dns.Msg) {
		m := new(dns.Msg)
		m.SetReply(r)
		m.Truncated = true
		w.WriteMsg(m)
	})
	var dials atomic.Int32
	start := time.Now()
	_, _, _, err := exchange(context.Background(), hungDialer(&dials, "tcp"), trunc.addr, newQuery("example.com.", dns.TypeA, true), "udp", 300*time.Millisecond, 2, nil)
	if !isTimeout(err) {
		t.Fatalf("err = %v, want a timeout", err)
	}
	if d := time.Since(start); d < 250*time.Millisecond || d > time.Second {
		t.Errorf("took %v, want about one 300 ms attempt", d)
	}
	if dials.Load() != 1 || trunc.queries.Load() != 1 {
		t.Errorf("%d TCP connects, %d queries seen, want 1 and 1", dials.Load(), trunc.queries.Load())
	}
}

// TestQuerySystemResolverErrorHidesResolver: the error of a failed query to
// the node's own resolver (miekg's *net.OpError, with the resolver as Addr)
// reaches Result.Message through SafeMessage, and a failed query has no
// DNSResult for the result writer to scrub, so the probe itself must hide the
// hoster's resolver address.
func TestQuerySystemResolverErrorHidesResolver(t *testing.T) {
	silent, err := net.ListenPacket("udp", "127.0.0.1:0") // answers nothing; no TCP listener on its port
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	ap := netip.MustParseAddrPort(silent.LocalAddr().String())
	e := Env{
		Guard:        netguardtest.Guard(t, netguard.LocalNets{}),
		SystemDNS:    func() (netip.AddrPort, error) { return ap, nil },
		QueryTimeout: 150 * time.Millisecond,
	}
	for _, c := range []struct {
		transport string
		code      proto.ErrorCode
		reason    string
	}{
		{"udp", proto.CodeTimeout, "i/o timeout"},
		{"tcp", proto.CodeConnectRefused, "connection refused"},
	} {
		_, err := Query(context.Background(), e, proto.DNSParams{Name: "example.com", Type: "A", Transport: c.transport})
		if err == nil {
			t.Fatalf("%s: query to a silent resolver succeeded", c.transport)
		}
		if !strings.Contains(err.Error(), ap.String()) {
			t.Fatalf("%s: precondition: the raw error %q no longer names the resolver", c.transport, err)
		}
		msg := core.SafeMessage(err)
		t.Logf("%s: %s", c.transport, msg)
		if strings.Contains(msg, ap.String()) || strings.Contains(msg, ap.Addr().String()) ||
			strings.Contains(msg, fmt.Sprint(ap.Port())) || strings.Contains(msg, "->") {
			t.Errorf("%s: message %q names the resolver or a local address", c.transport, msg)
		}
		if !strings.Contains(msg, "system resolver") || !strings.Contains(msg, c.reason) {
			t.Errorf("%s: message %q lacks the stand-in or the reason %q", c.transport, msg, c.reason)
		}
		if st, code := core.Classify(context.Background(), err, proto.CodeDNSFailed); st != proto.StatusFailed || code != c.code {
			t.Errorf("%s: classified %s/%s, want failed/%s", c.transport, st, code, c.code)
		}
	}
	// A resolver the task names is no secret of the hoster: left as it is.
	_, err = Query(context.Background(), Env{Guard: netguardtest.Loopback(t, loAddr), QueryTimeout: 150 * time.Millisecond},
		proto.DNSParams{Name: "example.com", Type: "A", Transport: "udp", Resolver: ap.String()})
	if err == nil || !strings.Contains(core.SafeMessage(err), ap.String()) {
		t.Errorf("task resolver: %v, want its address kept in the message", err)
	}
}

// tmpResolvDir is a private directory under /tmp (the OpenWrt and Merlin
// resolver files live there, so only /tmp paths are subject to the trust
// check) and makes the test independent of who runs it: files count as
// trusted when they belong to the test's own user.
func tmpResolvDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "cmt-resolv-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	old, oldPaths := trustedUID, ResolvConfPaths
	trustedUID = uint32(os.Getuid())
	t.Cleanup(func() { trustedUID, ResolvConfPaths = old, oldPaths })
	return dir
}

func resolvFile(t *testing.T, dir, name, body string, mode os.FileMode) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, mode); err != nil { // not subject to the umask
		t.Fatal(err)
	}
	return p
}

// TestSystemResolverTmpFilesNeedTrust: the router resolver files under /tmp
// come first in ResolvConfPaths, and /tmp is world-writable on a server, where
// any local user could otherwise pick the one resolver the guard exempts. A
// /tmp file counts only if it is a regular file owned by root that nobody else
// can write.
func TestSystemResolverTmpFilesNeedTrust(t *testing.T) {
	if trustedUID != 0 {
		t.Fatalf("trusted owner = uid %d, want root", trustedUID)
	}
	dir := tmpResolvDir(t)
	const evil, good = "nameserver 6.6.6.6\n", "nameserver 202.96.128.86\n"
	want := netip.MustParseAddrPort("202.96.128.86:53")
	ok := resolvFile(t, dir, "ok", good, 0o644)
	ResolvConfPaths = []string{ok}
	if ap, err := SystemResolver(); err != nil || ap != want {
		t.Fatalf("0644 file of the trusted owner: %v, %v", ap, err)
	}
	if err := os.Chmod(ok, 0o600); err != nil {
		t.Fatal(err)
	}
	if ap, err := SystemResolver(); err != nil || ap != want {
		t.Fatalf("0600 file: %v, %v", ap, err)
	}
	for name, mode := range map[string]os.FileMode{"world": 0o666, "other-write": 0o602, "group": 0o664, "group-only": 0o620} {
		bad := resolvFile(t, dir, name, evil, mode)
		ResolvConfPaths = []string{bad, ok}
		if ap, err := SystemResolver(); err != nil || ap != want {
			t.Errorf("%s (%04o) file must be skipped: got %v, %v", name, mode, ap, err)
		}
		ResolvConfPaths = []string{bad}
		if ap, err := SystemResolver(); err == nil {
			t.Errorf("%s (%04o) file alone must give no resolver, got %v", name, mode, ap)
		}
	}
	// A symlink, even to a good file, is skipped.
	link := filepath.Join(dir, "link")
	if err := os.Symlink(ok, link); err != nil {
		t.Fatal(err)
	}
	other := resolvFile(t, dir, "second", "nameserver 114.114.114.114\n", 0o644)
	ResolvConfPaths = []string{link, other}
	if ap, err := SystemResolver(); err != nil || ap != netip.MustParseAddrPort("114.114.114.114:53") {
		t.Errorf("symlink must be skipped: got %v, %v", ap, err)
	}
	// A directory and a missing file are skipped too.
	ResolvConfPaths = []string{dir, filepath.Join(dir, "missing"), ok}
	if ap, err := SystemResolver(); err != nil || ap != want {
		t.Errorf("directory/missing: got %v, %v", ap, err)
	}
	// A file of another owner (here: pretending only uid+1 is trusted).
	trustedUID++
	ResolvConfPaths = []string{ok}
	if ap, err := SystemResolver(); err == nil {
		t.Errorf("file of another owner must be skipped, got %v", ap)
	}
}

func TestNeedsTrust(t *testing.T) {
	for p, want := range map[string]bool{
		"/tmp/resolv.conf.d/resolv.conf.auto": true,
		"/tmp/resolv.dnsmasq":                 true,
		"/etc/resolv.conf":                    false,
		"/var/tmp/resolv.conf":                false,
		"/tmpfoo/resolv.conf":                 false,
		"/tmp":                                false,
	} {
		if got := needsTrust(p); got != want {
			t.Errorf("needsTrust(%q) = %v, want %v", p, got, want)
		}
	}
	for _, p := range ResolvConfPaths {
		if p == "/etc/resolv.conf" && needsTrust(p) {
			t.Error("/etc/resolv.conf is root's by itself and must not need the check")
		}
	}
}
