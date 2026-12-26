package dnsprobe

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/miekg/dns"

	"go.cloud.me/test-agent/netguard"
	"go.cloud.me/test-agent/netguard/netguardtest"
	"go.cloud.me/test-agent/probe/core"
	"go.cloud.me/test-agent/proto"
)

// listenSamePort finds one port that is free on all three loopback addresses.
func listenSamePort(t *testing.T, ips ...string) uint16 {
	t.Helper()
	netguardtest.NeedLoopback(t, ips...)
	for i := 0; i < 20; i++ {
		pc, err := net.ListenPacket("udp", ips[0]+":0")
		if err != nil {
			t.Fatal(err)
		}
		port := netip.MustParseAddrPort(pc.LocalAddr().String()).Port()
		pc.Close()
		ok := true
		for _, ip := range ips {
			for _, nw := range []string{"udp", "tcp"} {
				addr := fmt.Sprintf("%s:%d", ip, port)
				var c interface{ Close() error }
				if nw == "udp" {
					c, err = net.ListenPacket(nw, addr)
				} else {
					c, err = net.Listen(nw, addr)
				}
				if err != nil {
					ok = false
					break
				}
				c.Close()
			}
		}
		if ok {
			return port
		}
	}
	t.Fatal("no common free port")
	return 0
}

type hierarchy struct {
	root, tld, auth *fakeDNS
	port            uint16
}

// startHierarchy builds root (127.0.0.2) → com. (127.0.0.3) → example.com.
// (127.0.0.4). tldGlue is the glue the com. server returns for
// ns1.example.com ("" for no glue: the root then answers ns1.other.test).
func startHierarchy(t *testing.T, tldGlue string) hierarchy {
	return startHierarchyWith(t, tldGlue, func(m *dns.Msg) {
		m.Authoritative = true
		m.Answer = append(m.Answer, rr(t, "ns1.other.test. 300 IN A 127.0.0.4"))
	})
}

// startHierarchyWith is startHierarchy with the root's answer to the
// ns1.other.test lookup supplied by nsLookup, and tldGlue a comma separated
// list of addresses (several glue records for ns1.example.com).
func startHierarchyWith(t *testing.T, tldGlue string, nsLookup func(m *dns.Msg)) hierarchy {
	port := listenSamePort(t, "127.0.0.2", "127.0.0.3", "127.0.0.4")
	at := func(ip string) string { return fmt.Sprintf("%s:%d", ip, port) }
	var h hierarchy
	h.port = port
	h.root = startDNS(t, at("127.0.0.2"), func(w dns.ResponseWriter, r *dns.Msg) {
		m := new(dns.Msg)
		m.SetReply(r)
		q := r.Question[0]
		if q.Name == "ns1.other.test." {
			nsLookup(m)
		} else {
			m.Ns = append(m.Ns, rr(t, "com. 172800 IN NS a.gtld.test."))
			m.Extra = append(m.Extra, rr(t, "a.gtld.test. 172800 IN A 127.0.0.3"))
		}
		w.WriteMsg(m)
	})
	h.tld = startDNS(t, at("127.0.0.3"), func(w dns.ResponseWriter, r *dns.Msg) {
		m := new(dns.Msg)
		m.SetReply(r)
		if tldGlue == "" {
			m.Ns = append(m.Ns, rr(t, "example.com. 172800 IN NS ns1.other.test."))
		} else {
			m.Ns = append(m.Ns, rr(t, "example.com. 172800 IN NS ns1.example.com."))
			for _, g := range strings.Split(tldGlue, ",") {
				m.Extra = append(m.Extra, rr(t, "ns1.example.com. 172800 IN A "+g))
			}
		}
		w.WriteMsg(m)
	})
	h.auth = startDNS(t, at("127.0.0.4"), func(w dns.ResponseWriter, r *dns.Msg) {
		m := new(dns.Msg)
		m.SetReply(r)
		m.Authoritative = true
		m.Answer = append(m.Answer, rr(t, "www.example.com. 300 IN A 93.184.215.14"))
		w.WriteMsg(m)
	})
	return h
}

func traceEnv(t *testing.T, h hierarchy) Env {
	ips := []netip.Addr{netip.MustParseAddr("127.0.0.2"), netip.MustParseAddr("127.0.0.3"), netip.MustParseAddr("127.0.0.4")}
	return Env{Guard: netguardtest.Loopback(t, ips...), RootServers: ips[:1], Port: h.port}
}

var wwwTrace = proto.DNSParams{Name: "www.example.com", Type: "A", Transport: "udp", Trace: true}

func TestTraceFromRoot(t *testing.T) {
	h := startHierarchy(t, "127.0.0.4")
	res, err := Query(context.Background(), traceEnv(t, h), proto.DNSParams{Name: "www.example.com", Type: "A", Transport: "udp", Trace: true})
	if err != nil {
		t.Fatal(err)
	}
	wantZones := []string{".", "com.", "example.com."}
	wantServers := []string{"127.0.0.2", "127.0.0.3", "127.0.0.4"}
	if len(res.Trace) != 3 {
		t.Fatalf("trace = %+v", res.Trace)
	}
	for i, s := range res.Trace {
		if s.Zone != wantZones[i] || !strings.HasPrefix(s.Server, wantServers[i]+":") || s.Rcode != "NOERROR" {
			t.Errorf("step %d = %+v", i, s)
		}
	}
	if len(res.Answers) != 1 || res.Answers[0].Data != "93.184.215.14" || !strings.HasPrefix(res.Resolver, "127.0.0.4:") {
		t.Fatalf("final = %+v", res)
	}
	valid(t, "result-dns.json", res)
}

func TestTraceWithoutGlue(t *testing.T) {
	h := startHierarchy(t, "")
	res, err := Query(context.Background(), traceEnv(t, h), proto.DNSParams{Name: "www.example.com", Type: "A", Transport: "udp", Trace: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Trace) != 3 || len(res.Answers) != 1 {
		t.Fatalf("glue-less trace = %+v", res)
	}
}

// TestTraceGlueToPrivateIsBlocked: a delegation whose glue points into a
// private network must not make the node query that network.
func TestTraceGlueToPrivateIsBlocked(t *testing.T) {
	h := startHierarchy(t, "10.0.0.9")
	res, err := Query(context.Background(), traceEnv(t, h), proto.DNSParams{Name: "www.example.com", Type: "A", Transport: "udp", Trace: true})
	var f *core.Failure
	if !errors.As(err, &f) || f.Code != proto.CodeBlockedByPolicy || f.Status != proto.StatusFailed {
		t.Fatalf("err = %v, want failed/blocked_by_policy", err)
	}
	if res == nil || len(res.Trace) != 2 {
		t.Fatalf("partial trace = %+v", res)
	}
	if h.auth.queries.Load() != 0 {
		t.Fatal("the authoritative server must not be queried")
	}
}

// wantBlockedTrace fails the test unless the trace ended failed/blocked_by_policy
// with exactly steps answered steps kept in a schema-valid partial result.
func wantBlockedTrace(t *testing.T, res *proto.DNSResult, err error, steps int) {
	t.Helper()
	var f *core.Failure
	if !errors.As(err, &f) || f.Code != proto.CodeBlockedByPolicy || f.Status != proto.StatusFailed {
		t.Fatalf("err = %v, want failed/blocked_by_policy", err)
	}
	wantBlockedPolicy(t, err)
	if res == nil || len(res.Trace) != steps {
		t.Fatalf("partial trace = %+v, want %d steps", res, steps)
	}
	valid(t, "result-dns.json", res)
}

// TestTraceAnyBlockedAddressEndsTrace: one blocked glue address among allowed
// ones ends the whole trace wherever it sits in the list: first, last, or
// beyond the three servers a level would ask. Authoritative servers rotate
// their record order, so a trace that only judged the server it happened to
// ask would flip between ok and blocked for the same name. No server of the
// level is asked.
func TestTraceAnyBlockedAddressEndsTrace(t *testing.T) {
	for name, glue := range map[string]string{
		"blocked first":      "10.0.0.9,127.0.0.4",
		"blocked last":       "127.0.0.4,10.0.0.9",
		"blocked after four": "127.0.0.4,127.0.0.4,127.0.0.4,127.0.0.4,10.0.0.9",
	} {
		t.Run(name, func(t *testing.T) {
			h := startHierarchy(t, glue)
			res, err := Query(context.Background(), traceEnv(t, h), wwwTrace)
			wantBlockedTrace(t, res, err, 2)
			if n := h.auth.queries.Load(); n != 0 {
				t.Fatalf("a server of the level was queried %d times", n)
			}
		})
	}
}

// TestTraceBlockedRootEndsTrace: the same for the starting servers.
func TestTraceBlockedRootEndsTrace(t *testing.T) {
	h := startHierarchy(t, "127.0.0.4")
	e := traceEnv(t, h)
	e.RootServers = addrs("127.0.0.2", "10.0.0.9")
	res, err := Query(context.Background(), e, wwwTrace)
	if res != nil {
		t.Fatalf("res = %+v, want none: nothing was asked", res)
	}
	wantBlockedPolicy(t, err)
	if n := h.root.queries.Load(); n != 0 {
		t.Fatalf("the allowed root was queried %d times", n)
	}
}

// flipGuard passes the first check of addr (the trace's check of the whole
// server list before it asks any) and refuses every later one (the dialer's
// Control re-check when it connects), like a guard whose local-network refresh
// failed in between. The first check of an address happens once per level, so
// the flip still lands on the dial however many addresses the level lists.
type flipGuard struct {
	inner netguard.Checker
	addr  netip.Addr
	seen  atomic.Int32
}

func (g *flipGuard) Check(ip netip.Addr) error {
	if ip == g.addr && g.seen.Add(1) > 1 {
		return &netguard.BlockedError{IP: ip, Reason: netguard.ReasonLocalUnknown}
	}
	return g.inner.Check(ip)
}

// TestTraceBlockedAtDialEndsTrace: a block raised by the dialer is neither a
// timeout nor a reason to try the next server of the level.
func TestTraceBlockedAtDialEndsTrace(t *testing.T) {
	// .4 first, then the com. server itself as a second "name server".
	h := startHierarchy(t, "127.0.0.4,127.0.0.3")
	e := traceEnv(t, h)
	g := &flipGuard{inner: e.Guard, addr: netip.MustParseAddr("127.0.0.4")}
	e.Guard = g
	start := time.Now()
	res, err := Query(context.Background(), e, wwwTrace)
	wantBlockedTrace(t, res, err, 2)
	if g.seen.Load() < 2 {
		t.Fatalf("the dialer re-check never ran (%d checks of 127.0.0.4)", g.seen.Load())
	}
	if n := h.tld.queries.Load(); n != 1 {
		t.Fatalf("com. server saw %d queries, want 1: the next server was tried after a block", n)
	}
	if n := h.auth.queries.Load(); n != 0 {
		t.Fatalf("auth saw %d queries, want 0", n)
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("took %v; a block must end the trace at once", d)
	}
}

// TestTraceGluelessNameServerAddressIsChecked: the address found for a
// glue-less name server gets the same check as glue.
func TestTraceGluelessNameServerAddressIsChecked(t *testing.T) {
	h := startHierarchyWith(t, "", func(m *dns.Msg) {
		m.Authoritative = true
		m.Answer = append(m.Answer, rr(t, "ns1.other.test. 300 IN A 10.0.0.9"))
	})
	res, err := Query(context.Background(), traceEnv(t, h), wwwTrace)
	wantBlockedTrace(t, res, err, 2)
	if h.auth.queries.Load() != 0 {
		t.Fatal("the authoritative server must not be queried")
	}
}

// TestTraceGluelessAnyBlockedAnswerEndsTrace: a name server lookup that
// answers one allowed and one blocked address ends the trace too, in either
// order.
func TestTraceGluelessAnyBlockedAnswerEndsTrace(t *testing.T) {
	for name, answers := range map[string][2]string{
		"blocked first": {"10.0.0.9", "127.0.0.4"},
		"blocked last":  {"127.0.0.4", "10.0.0.9"},
	} {
		t.Run(name, func(t *testing.T) {
			h := startHierarchyWith(t, "", func(m *dns.Msg) {
				m.Authoritative = true
				for _, a := range answers {
					m.Answer = append(m.Answer, rr(t, "ns1.other.test. 300 IN A "+a))
				}
			})
			res, err := Query(context.Background(), traceEnv(t, h), wwwTrace)
			wantBlockedTrace(t, res, err, 2)
			if n := h.auth.queries.Load(); n != 0 {
				t.Fatalf("the authoritative server was queried %d times", n)
			}
		})
	}
}

// TestTraceBlockedNameServerLookupIsNotSwallowed: when the lookup of a
// glue-less name server itself meets a blocked server, the trace ends blocked
// rather than "cannot resolve the name servers".
func TestTraceBlockedNameServerLookupIsNotSwallowed(t *testing.T) {
	h := startHierarchyWith(t, "", func(m *dns.Msg) {
		m.Ns = append(m.Ns, rr(t, "other.test. 172800 IN NS ns.other.test."))
		m.Extra = append(m.Extra, rr(t, "ns.other.test. 172800 IN A 10.0.0.9"))
	})
	res, err := Query(context.Background(), traceEnv(t, h), wwwTrace)
	wantBlockedTrace(t, res, err, 2)
}

// TestTraceBlockedNameServerLookupEndsBeforeNextName: the first name server's
// lookup meets a blocked server; the delegation's second name server (which
// would only time out) is not tried, and the error stays blocked_by_policy
// instead of becoming that timeout.
func TestTraceBlockedNameServerLookupEndsBeforeNextName(t *testing.T) {
	port := listenSamePort(t, "127.0.0.2", "127.0.0.3")
	var ns2Asked atomic.Int32
	startDNS(t, fmt.Sprintf("127.0.0.2:%d", port), func(w dns.ResponseWriter, r *dns.Msg) {
		switch r.Question[0].Name {
		case "ns1.other.test.":
			delegate(t, "other.test.", "ns.other.test.", "10.0.0.9")(w, r)
		case "ns2.other.test.":
			ns2Asked.Add(1) // silent
		default:
			delegate(t, "com.", "a.gtld.test.", "127.0.0.3")(w, r)
		}
	})
	startDNS(t, fmt.Sprintf("127.0.0.3:%d", port), func(w dns.ResponseWriter, r *dns.Msg) {
		m := new(dns.Msg)
		m.SetReply(r)
		m.Ns = append(m.Ns, rr(t, "example.com. 172800 IN NS ns1.other.test."), rr(t, "example.com. 172800 IN NS ns2.other.test."))
		w.WriteMsg(m)
	})
	e := Env{Guard: netguardtest.Loopback(t, addrs("127.0.0.2", "127.0.0.3")...), RootServers: addrs("127.0.0.2"), Port: port, QueryTimeout: 300 * time.Millisecond}
	res, err := Query(context.Background(), e, wwwTrace)
	wantBlockedTrace(t, res, err, 2)
	if n := ns2Asked.Load(); n != 0 {
		t.Fatalf("the second name server was looked up %d times after a block", n)
	}
}

// TestTraceNameServerLookupFailureKeepsItsCause: a failed lookup of a
// glue-less name server is wrapped, not flattened, so the executor still
// classifies it as a timeout and SafeMessage still drops the node's own
// socket address from the message.
func TestTraceNameServerLookupFailureKeepsItsCause(t *testing.T) {
	port := listenSamePort(t, "127.0.0.2", "127.0.0.3")
	startDNS(t, fmt.Sprintf("127.0.0.2:%d", port), func(w dns.ResponseWriter, r *dns.Msg) {
		if r.Question[0].Name == "ns1.other.test." {
			return // silent
		}
		delegate(t, "com.", "a.gtld.test.", "127.0.0.3")(w, r)
	})
	startDNS(t, fmt.Sprintf("127.0.0.3:%d", port), delegate(t, "example.com.", "ns1.other.test."))
	e := Env{Guard: netguardtest.Loopback(t, addrs("127.0.0.2", "127.0.0.3")...), RootServers: addrs("127.0.0.2"), Port: port, QueryTimeout: 200 * time.Millisecond}
	res, err := Query(context.Background(), e, wwwTrace)
	if err == nil || res == nil || len(res.Trace) != 2 {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
	if st, code := core.Classify(context.Background(), err, proto.CodeDNSFailed); st != proto.StatusFailed || code != proto.CodeTimeout {
		t.Fatalf("classified as %s/%s, want failed/timeout (%v)", st, code, err)
	}
	if !strings.Contains(err.Error(), "->") {
		t.Fatalf("raw error %q has no socket address pair; the check below proves nothing", err)
	}
	if msg := core.SafeMessage(err); strings.Contains(msg, "->") || !strings.Contains(msg, "example.com.") {
		t.Fatalf("SafeMessage = %q, want the trace wording without the local socket address", msg)
	}
}

// delegate answers every query with a referral to zone via nsName, whose
// glue is addrs.
func delegate(t *testing.T, zone, nsName string, addrs ...string) dns.HandlerFunc {
	return func(w dns.ResponseWriter, r *dns.Msg) {
		m := new(dns.Msg)
		m.SetReply(r)
		m.Ns = append(m.Ns, rr(t, fmt.Sprintf("%s 172800 IN NS %s", zone, nsName)))
		for _, a := range addrs {
			m.Extra = append(m.Extra, rr(t, fmt.Sprintf("%s 172800 IN A %s", nsName, a)))
		}
		w.WriteMsg(m)
	}
}

func addrs(ips ...string) []netip.Addr {
	out := make([]netip.Addr, len(ips))
	for i, s := range ips {
		out[i] = netip.MustParseAddr(s)
	}
	return out
}

// TestTraceIgnoresReferralsThatDoNotGoDeeper: a referral to the zone we are
// in, to a zone that does not contain the name, or upwards ends the trace at
// that server; it is not followed (no loop, no detour).
func TestTraceIgnoresReferralsThatDoNotGoDeeper(t *testing.T) {
	for name, zone := range map[string]string{
		"same zone":     "com.",
		"sibling zone":  "org.",
		"other child":   "example.org.",
		"root upwards":  ".",
		"not the name":  "mail.example.com.",
		"sub of target": "a.www.example.com.",
	} {
		t.Run(name, func(t *testing.T) {
			port := listenSamePort(t, "127.0.0.2", "127.0.0.3")
			startDNS(t, fmt.Sprintf("127.0.0.2:%d", port), delegate(t, "com.", "a.gtld.test.", "127.0.0.3"))
			tld := startDNS(t, fmt.Sprintf("127.0.0.3:%d", port), delegate(t, zone, "ns.test.", "127.0.0.3"))
			e := Env{Guard: netguardtest.Loopback(t, addrs("127.0.0.2", "127.0.0.3")...), RootServers: addrs("127.0.0.2"), Port: port}
			res, err := Query(context.Background(), e, wwwTrace)
			if err != nil {
				t.Fatal(err)
			}
			if len(res.Trace) != 2 || len(res.Answers) != 0 || res.Rcode != "NOERROR" || !strings.HasPrefix(res.Resolver, "127.0.0.3:") {
				t.Fatalf("trace = %+v", res)
			}
			if n := tld.queries.Load(); n != 1 {
				t.Fatalf("com. server saw %d queries, want 1", n)
			}
			valid(t, "result-dns.json", res)
		})
	}
}

// TestTraceStopsAfterSixteenSteps: a server that always delegates one label
// deeper must not keep the trace walking.
func TestTraceStopsAfterSixteenSteps(t *testing.T) {
	var asked atomic.Int32
	srv := startDNS(t, "127.0.0.2:0", func(w dns.ResponseWriter, r *dns.Msg) {
		k := int(asked.Add(1))
		labels := dns.SplitDomainName(r.Question[0].Name)
		zone := dns.Fqdn(strings.Join(labels[len(labels)-k:], "."))
		delegate(t, zone, "ns.test.", "127.0.0.2")(w, r)
	})
	e := Env{Guard: netguardtest.Loopback(t, addrs("127.0.0.2")...), RootServers: addrs("127.0.0.2"), Port: srv.addr.Port()}
	res, err := Query(context.Background(), e, proto.DNSParams{Name: strings.Repeat("a.", 20) + "test", Type: "A", Transport: "udp", Trace: true})
	if err == nil || netguard.IsBlocked(err) {
		t.Fatalf("err = %v, want a failure about too many referrals", err)
	}
	if st, code := core.Classify(context.Background(), err, proto.CodeDNSFailed); st != proto.StatusFailed || code != proto.CodeDNSFailed {
		t.Fatalf("classified as %s/%s, want failed/dns_failed", st, code)
	}
	if res == nil || len(res.Trace) != 16 || asked.Load() != 16 {
		t.Fatalf("steps = %v, queries = %d, want 16 and 16", res, asked.Load())
	}
}

// TestTraceQueryBudget: a server can delegate every step to name servers
// without glue, and make each of their lookups walk from the root again. The
// queries of the whole trace, those lookups included, share one budget,
// MaxTraceQueries: the trace ends dns_failed when it is spent instead of
// sending hundreds of queries wherever the delegations point. Here each step
// costs four queries (the referral and three for its name server), so the
// sixteen steps would take 64.
func TestTraceQueryBudget(t *testing.T) {
	var mu sync.Mutex
	seen := map[string]int{}
	srv := startDNS(t, "127.0.0.2:0", func(w dns.ResponseWriter, r *dns.Msg) {
		q := r.Question[0].Name
		mu.Lock()
		seen[q]++
		k := seen[q]
		mu.Unlock()
		m := new(dns.Msg)
		m.SetReply(r)
		if strings.HasSuffix(q, ".x.test.") { // a name server: test. → x.test. → the answer
			switch k {
			case 1:
				m.Ns = append(m.Ns, rr(t, "test. 172800 IN NS a.test."))
				m.Extra = append(m.Extra, rr(t, "a.test. 172800 IN A 127.0.0.2"))
			case 2:
				m.Ns = append(m.Ns, rr(t, "x.test. 172800 IN NS b.test."))
				m.Extra = append(m.Extra, rr(t, "b.test. 172800 IN A 127.0.0.2"))
			default:
				m.Authoritative = true
				m.Answer = append(m.Answer, rr(t, q+" 300 IN A 127.0.0.2"))
			}
		} else { // the target: one label deeper per step, the name server without glue
			labels := dns.SplitDomainName(q)
			zone := dns.Fqdn(strings.Join(labels[len(labels)-k:], "."))
			m.Ns = append(m.Ns, rr(t, fmt.Sprintf("%s 172800 IN NS ns%d.x.test.", zone, k)))
		}
		w.WriteMsg(m)
	})
	e := Env{Guard: netguardtest.Loopback(t, addrs("127.0.0.2")...), RootServers: addrs("127.0.0.2"), Port: srv.addr.Port()}
	res, err := Query(context.Background(), e, proto.DNSParams{Name: strings.Repeat("a.", 20) + "test", Type: "A", Transport: "udp", Trace: true})
	if err == nil || netguard.IsBlocked(err) {
		t.Fatalf("err = %v, want a failure about the query budget", err)
	}
	if st, code := core.Classify(context.Background(), err, proto.CodeDNSFailed); st != proto.StatusFailed || code != proto.CodeDNSFailed {
		t.Fatalf("classified as %s/%s, want failed/dns_failed", st, code)
	}
	if n := srv.queries.Load(); n > MaxTraceQueries {
		t.Fatalf("%d queries sent, the budget is %d", n, MaxTraceQueries)
	}
	if res == nil || len(res.Trace) < 2 {
		t.Fatalf("result %+v, want the steps so far", res)
	}
}

// TestTraceTriesUpToThreeServers: a silent server is skipped for the next
// one of the level, but only three are tried.
func TestTraceTriesUpToThreeServers(t *testing.T) {
	port := listenSamePort(t, "127.0.0.2", "127.0.0.4", "127.0.0.5", "127.0.0.6", "127.0.0.7")
	silent := func(ip string) *fakeDNS {
		return startDNS(t, fmt.Sprintf("%s:%d", ip, port), func(dns.ResponseWriter, *dns.Msg) {})
	}
	s5, s6, s7 := silent("127.0.0.5"), silent("127.0.0.6"), silent("127.0.0.7")
	auth := startDNS(t, fmt.Sprintf("127.0.0.4:%d", port), answerWith(t, map[string]string{"A": "93.184.215.14"}))
	guard := netguardtest.Loopback(t, addrs("127.0.0.2", "127.0.0.4", "127.0.0.5", "127.0.0.6", "127.0.0.7")...)
	// The root delegates example.com. to a silent server and then the good one;
	// for four.example.com. the good one comes fourth, behind three silent ones.
	startDNS(t, fmt.Sprintf("127.0.0.2:%d", port), func(w dns.ResponseWriter, r *dns.Msg) {
		glue := []string{"127.0.0.5", "127.0.0.4"}
		if strings.HasPrefix(r.Question[0].Name, "four.") {
			glue = []string{"127.0.0.5", "127.0.0.6", "127.0.0.7", "127.0.0.4"}
		}
		delegate(t, "example.com.", "ns1.example.com.", glue...)(w, r)
	})
	e := Env{Guard: guard, RootServers: addrs("127.0.0.2"), Port: port, QueryTimeout: 300 * time.Millisecond}

	start := time.Now()
	res, err := Query(context.Background(), e, proto.DNSParams{Name: "www.example.com", Type: "A", Transport: "udp", Trace: true})
	if err != nil || len(res.Trace) != 2 || len(res.Answers) != 1 || !strings.HasPrefix(res.Resolver, "127.0.0.4:") {
		t.Fatalf("second server: %+v, %v", res, err)
	}
	if s5.queries.Load() != 1 || auth.queries.Load() != 1 {
		t.Fatalf("silent saw %d, auth saw %d, want 1 and 1", s5.queries.Load(), auth.queries.Load())
	}
	if d := time.Since(start); d < 250*time.Millisecond || d > 2*time.Second {
		t.Fatalf("took %v, want about one 300 ms timeout", d)
	}

	res, err = Query(context.Background(), e, proto.DNSParams{Name: "four.example.com", Type: "A", Transport: "udp", Trace: true})
	if st, code := core.Classify(context.Background(), err, proto.CodeDNSFailed); st != proto.StatusFailed || code != proto.CodeTimeout {
		t.Fatalf("four servers, first three silent: %v → %s/%s, want failed/timeout", err, st, code)
	}
	if res == nil || len(res.Trace) != 1 {
		t.Fatalf("partial trace = %+v", res)
	}
	if s5.queries.Load() != 2 || s6.queries.Load() != 1 || s7.queries.Load() != 1 {
		t.Fatalf("silent servers saw %d/%d/%d queries, want 2/1/1", s5.queries.Load(), s6.queries.Load(), s7.queries.Load())
	}
	if auth.queries.Load() != 1 {
		t.Fatalf("the fourth server was asked (auth saw %d)", auth.queries.Load())
	}
}

func TestTraceNXDomainEndsTrace(t *testing.T) {
	port := listenSamePort(t, "127.0.0.2", "127.0.0.3")
	startDNS(t, fmt.Sprintf("127.0.0.2:%d", port), delegate(t, "com.", "a.gtld.test.", "127.0.0.3"))
	startDNS(t, fmt.Sprintf("127.0.0.3:%d", port), func(w dns.ResponseWriter, r *dns.Msg) {
		m := new(dns.Msg)
		m.SetRcode(r, dns.RcodeNameError)
		w.WriteMsg(m)
	})
	e := Env{Guard: netguardtest.Loopback(t, addrs("127.0.0.2", "127.0.0.3")...), RootServers: addrs("127.0.0.2"), Port: port}
	res, err := Query(context.Background(), e, wwwTrace)
	if err != nil || res.Rcode != "NXDOMAIN" || len(res.Trace) != 2 || res.Trace[1].Rcode != "NXDOMAIN" || len(res.Answers) != 0 {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
	valid(t, "result-dns.json", res)
}

func TestTraceTCP(t *testing.T) {
	h := startHierarchy(t, "127.0.0.4")
	p := wwwTrace
	p.Transport = "tcp"
	res, err := Query(context.Background(), traceEnv(t, h), p)
	if err != nil || len(res.Trace) != 3 || res.Transport != "tcp" || len(res.Answers) != 1 {
		t.Fatalf("tcp trace: %+v, %v", res, err)
	}
}

// TestTraceTruncatedAnswerReportsTCP: the result names the transport that
// produced the final answer, like a plain query does.
func TestTraceTruncatedAnswerReportsTCP(t *testing.T) {
	port := listenSamePort(t, "127.0.0.2", "127.0.0.4")
	startDNS(t, fmt.Sprintf("127.0.0.2:%d", port), delegate(t, "example.com.", "ns1.example.com.", "127.0.0.4"))
	startDNS(t, fmt.Sprintf("127.0.0.4:%d", port), func(w dns.ResponseWriter, r *dns.Msg) {
		m := new(dns.Msg)
		m.SetReply(r)
		m.Authoritative = true
		m.Answer = append(m.Answer, rr(t, "www.example.com. 300 IN A 93.184.215.14"))
		if _, udp := w.RemoteAddr().(*net.UDPAddr); udp {
			m.Answer = nil
			m.Truncated = true
		}
		w.WriteMsg(m)
	})
	e := Env{Guard: netguardtest.Loopback(t, addrs("127.0.0.2", "127.0.0.4")...), RootServers: addrs("127.0.0.2"), Port: port}
	res, err := Query(context.Background(), e, wwwTrace)
	if err != nil || res.Transport != "tcp" || len(res.Answers) != 1 || len(res.Trace) != 2 {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
}

func TestTraceCancelled(t *testing.T) {
	silent := startDNS(t, "127.0.0.2:0", func(dns.ResponseWriter, *dns.Msg) {})
	// Two root entries (the same silent server twice): the second must not be
	// tried once the deadline has passed.
	e := Env{Guard: netguardtest.Loopback(t, addrs("127.0.0.2")...), RootServers: addrs("127.0.0.2", "127.0.0.2"), Port: silent.addr.Port()}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := Query(ctx, e, wwwTrace)
	if st, _ := core.Classify(ctx, err, proto.CodeDNSFailed); st != proto.StatusTimeout {
		t.Fatalf("err = %v → %s, want timeout", err, st)
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("took %v, want the task deadline (200 ms) to end the trace", d)
	}
	if n := silent.queries.Load(); n != 1 {
		t.Fatalf("server saw %d queries, want 1: no further server is tried after the deadline", n)
	}
}

func TestGlueFamily(t *testing.T) {
	r := new(dns.Msg)
	r.Extra = []dns.RR{
		rr(t, "NS1.Example.com. 300 IN A 192.0.2.1"),
		rr(t, "ns1.example.com. 300 IN AAAA 2001:db8::1"),
		rr(t, "other.example.com. 300 IN A 192.0.2.99"),
	}
	names := []string{"ns1.example.com."}
	for _, c := range []struct {
		fam  netguard.Family
		want string
	}{{0, "192.0.2.1:53"}, {4, "192.0.2.1:53"}, {6, "[2001:db8::1]:53"}} {
		got := glue(r, names, Env{Family: c.fam})
		if len(got) != 1 || got[0].String() != c.want {
			t.Errorf("family %d: glue = %v, want [%s]", c.fam, got, c.want)
		}
	}
	if got := glue(r, names, Env{Port: 5353}); len(got) != 1 || got[0].Port() != 5353 {
		t.Errorf("port: glue = %v", got)
	}
}

func TestRootHints(t *testing.T) {
	if len(RootHints4) != 13 || len(RootHints6) != 13 {
		t.Fatalf("hints: %d IPv4, %d IPv6, want 13 each", len(RootHints4), len(RootHints6))
	}
	for _, a := range RootHints4 {
		if !a.Is4() {
			t.Errorf("%v in RootHints4", a)
		}
	}
	for _, a := range RootHints6 {
		if !a.Is6() {
			t.Errorf("%v in RootHints6", a)
		}
	}
	first := Env{}.roots()
	if len(first) != 13 || first[0].Port() != 53 || !first[0].Addr().Is4() {
		t.Fatalf("default roots = %v", first)
	}
	if v6 := (Env{Family: 6}).roots(); len(v6) != 13 || !v6[0].Addr().Is6() {
		t.Fatalf("IPv6 roots = %v", v6)
	}
	if RootHints4[0] != netip.MustParseAddr("198.41.0.4") {
		t.Fatal("roots() must not reorder the exported hints")
	}
}
