package dnsprobe

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/miekg/dns"

	"go.cloud.me/test-agent/netguard"
	"go.cloud.me/test-agent/probe/core"
	"go.cloud.me/test-agent/probe/rxstamp"
	"go.cloud.me/test-agent/proto"
)

// maxNSLookups is how many name servers of a delegation without glue are
// looked up (the first address found is enough).
const maxNSLookups = 2

// RootHints are the IANA root server addresses (a–m), IPv4 then IPv6.
var (
	RootHints4 = mustAddrs("198.41.0.4", "170.247.170.2", "192.33.4.12", "199.7.91.13", "192.203.230.10",
		"192.5.5.241", "192.112.36.4", "198.97.190.53", "192.36.148.17", "192.58.128.30",
		"193.0.14.129", "199.7.83.42", "202.12.27.33")
	RootHints6 = mustAddrs("2001:503:ba3e::2:30", "2801:1b8:10::b", "2001:500:2::c", "2001:500:2d::d",
		"2001:500:a8::e", "2001:500:2f::f", "2001:500:12::d0d", "2001:500:1::53", "2001:7fe::53",
		"2001:503:c27::2:30", "2001:7fd::1", "2001:500:9f::42", "2001:dc3::35")
)

func mustAddrs(ss ...string) []netip.Addr {
	out := make([]netip.Addr, len(ss))
	for i, s := range ss {
		out[i] = netip.MustParseAddr(s)
	}
	return out
}

// roots returns the servers a trace starts from: the hints of the node's
// address family in random order (so one root server does not get every
// trace), or Env.RootServers as given.
func (e Env) roots() []netip.AddrPort {
	hints := e.RootServers
	if hints == nil {
		hints = RootHints4
		if e.Family == 6 {
			hints = RootHints6
		}
		hints = slices.Clone(hints)
		rand.Shuffle(len(hints), func(i, j int) { hints[i], hints[j] = hints[j], hints[i] })
	}
	out := make([]netip.AddrPort, len(hints))
	for i, a := range hints {
		out[i] = netip.AddrPortFrom(a, e.port())
	}
	return out
}

// traceTimeout bounds one query attempt of a trace: 2 s per server, or
// Env.QueryTimeout when a test sets it.
func (e Env) traceTimeout() time.Duration {
	if e.QueryTimeout > 0 {
		return e.QueryTimeout
	}
	return traceQueryTimeout
}

// reply is an answer of one server of the trace and the transport that
// produced it (UDP falls back to TCP when the answer is truncated).
type reply struct {
	msg       *dns.Msg
	server    netip.AddrPort
	transport string
	kernel    bool // the RTT ends at the kernel's receive stamp
}

// trace resolves qname iteratively from the root (like dig +trace) and
// records one DNSTraceStep per server that answered. A server or glue address
// the guard refuses ends the trace as failed/blocked_by_policy with the steps
// so far.
func trace(ctx context.Context, env Env, p proto.DNSParams, qname string, qtype uint16) (*proto.DNSResult, error) {
	start := time.Now()
	res := &proto.DNSResult{Transport: p.Transport, Trace: []proto.DNSTraceStep{}}
	budget := MaxTraceQueries
	var clock rxstamp.Clock
	last, err := iterate(ctx, env, &budget, qname, qtype, p.Transport, 0, func(s proto.DNSTraceStep, kernel bool) {
		res.Trace = append(res.Trace, s)
		clock.Add(kernel)
	})
	res.RxClock = clock.Name()
	res.TimeMs = core.Ms(time.Since(start))
	if err != nil {
		if netguard.IsBlocked(err) {
			err = core.Fail(proto.StatusFailed, proto.CodeBlockedByPolicy, err)
		} else {
			err = core.InPhase(core.PhaseDNS, err)
		}
		if len(res.Trace) == 0 {
			return nil, err
		}
		return res, err
	}
	res.Resolver = last.server.String()
	res.Transport = last.transport
	res.Rcode = Rcode(last.msg)
	res.Answers = Records(last.msg.Answer)
	return res, nil
}

// errBudget ends a trace whose queries used up MaxTraceQueries.
var errBudget = fmt.Errorf("dns trace: more than %d queries", MaxTraceQueries)

// iterate follows referrals from the root servers with RD=0 until a server
// answers, returns an error rcode, or has no further referral. step (may be
// nil) is called for every answered query. depth limits glue-less NS lookups;
// budget is what is left of the trace's queries, shared with those lookups.
// Errors wrap their cause with %w, so core.SafeMessage can clean them and a
// *netguard.BlockedError stays visible to IsBlocked.
func iterate(ctx context.Context, env Env, budget *int, qname string, qtype uint16, transport string, depth int,
	step func(s proto.DNSTraceStep, kernel bool)) (reply, error) {
	servers := env.roots()
	zone := "."
	for i := 0; i < maxTraceSteps; i++ {
		rep, rtt, err := queryAny(ctx, env, budget, servers, qname, qtype, transport)
		if err != nil {
			return reply{}, err
		}
		r := rep.msg
		if step != nil {
			step(proto.DNSTraceStep{Server: rep.server.String(), Zone: zone, TimeMs: core.Ms(rtt), Rcode: Rcode(r), Answers: Records(r.Answer)}, rep.kernel)
		}
		if r.Rcode != dns.RcodeSuccess || len(r.Answer) > 0 {
			return rep, nil
		}
		child, names := referral(r, zone, qname)
		if child == "" {
			return rep, nil // NODATA, or a referral that goes nowhere deeper
		}
		next := glue(r, names, env)
		if len(next) == 0 {
			if depth >= maxGlueDepth {
				return reply{}, fmt.Errorf("dns trace: no address for the name servers of %s", child)
			}
			next, err = resolveNS(ctx, env, budget, names, transport, depth+1)
			if err != nil {
				return reply{}, fmt.Errorf("dns trace: name servers of %s: %w", child, err)
			}
			if len(next) == 0 {
				// The name servers' names have no address: that is not about
				// qname, so never "qname not found" (core.ForOtherName).
				return reply{}, core.ForOtherName(fmt.Errorf("dns trace: cannot resolve the name servers of %s", child))
			}
		}
		servers, zone = next, child
	}
	return reply{}, errors.New("dns trace: too many referrals")
}

// queryAny asks the first maxServersPerStep servers in turn and returns the
// first answer. Silent or failing servers are skipped, but an address the
// guard refuses ends the whole trace and is never skipped in favour of
// another one. That holds for every address of servers, not only the ones
// asked: they are all checked before the first query is sent, because a
// delegation's record order is not stable, and a trace that only judged the
// server it happened to ask would end ok or blocked for the same name
// depending on that order. The dialer's re-check of the address it connects
// to, the end of ctx and a spent budget end the trace in the same way.
func queryAny(ctx context.Context, env Env, budget *int, servers []netip.AddrPort, qname string, qtype uint16,
	transport string) (reply, time.Duration, error) {
	for _, s := range servers {
		if err := env.Guard.Check(s.Addr()); err != nil {
			return reply{}, 0, err
		}
	}
	dialer := netguard.Dialer(env.Guard)
	var firstErr error
	for i, s := range servers {
		if i == maxServersPerStep {
			break
		}
		if *budget <= 0 {
			return reply{}, 0, errBudget
		}
		*budget--
		var clock rxstamp.Clock
		r, rtt, used, err := exchange(ctx, dialer, s, newQuery(qname, qtype, false), transport, env.traceTimeout(), 1, &clock)
		if err == nil {
			return reply{msg: r, server: s, transport: used, kernel: clock.Name() == proto.RxClockKernel}, rtt, nil
		}
		if netguard.IsBlocked(err) || core.Expired(ctx) {
			return reply{}, 0, err
		}
		if firstErr == nil {
			firstErr = err
		}
	}
	if firstErr == nil {
		firstErr = errors.New("dns trace: no server to ask")
	}
	return reply{}, 0, firstErr
}

// referral returns the delegated zone and its name server names when r
// delegates to a zone strictly below zone that contains qname.
func referral(r *dns.Msg, zone, qname string) (string, []string) {
	var child string
	var names []string
	for _, rr := range r.Ns[:min(len(r.Ns), MaxRecords)] {
		ns, ok := rr.(*dns.NS)
		if !ok {
			continue
		}
		owner := strings.ToLower(ns.Hdr.Name)
		if dns.CountLabel(owner) <= dns.CountLabel(zone) || !dns.IsSubDomain(zone, owner) || !dns.IsSubDomain(owner, qname) {
			continue
		}
		if child == "" {
			child = owner
		}
		if owner == child {
			names = append(names, strings.ToLower(ns.Ns))
		}
	}
	return child, names
}

// rrAddr returns the address of an A record (IPv4 trace) or AAAA record (IPv6
// trace). An IPv4-mapped IPv6 address is returned as it is, so the guard
// refuses it: a delegation to ::ffff:a.b.c.d is bogus.
func rrAddr(rr dns.RR, family netguard.Family) netip.Addr {
	var ip netip.Addr
	switch v := rr.(type) {
	case *dns.A:
		if family != 6 {
			ip, _ = netip.AddrFromSlice(v.A.To4())
		}
	case *dns.AAAA:
		if family == 6 {
			ip, _ = netip.AddrFromSlice(v.AAAA)
		}
	}
	return ip
}

// glue returns the addresses of names found in the additional section.
func glue(r *dns.Msg, names []string, env Env) []netip.AddrPort {
	want := make(map[string]bool, len(names))
	for _, n := range names {
		want[n] = true
	}
	var out []netip.AddrPort
	for _, rr := range r.Extra[:min(len(r.Extra), MaxRecords)] {
		if !want[strings.ToLower(rr.Header().Name)] {
			continue
		}
		if ip := rrAddr(rr, env.Family); ip.IsValid() {
			out = append(out, netip.AddrPortFrom(ip, env.port()))
		}
	}
	return out
}

// resolveNS looks up the addresses of up to maxNSLookups name servers
// iteratively and returns those of the first one that has any. A refused
// server, the end of ctx or a spent budget during a lookup is returned as the
// error: only lookups that merely fail are skipped. The error of the last of
// those is returned marked core.ForOtherName: it is about a name server's
// name, not the tested one.
func resolveNS(ctx context.Context, env Env, budget *int, names []string, transport string, depth int) ([]netip.AddrPort, error) {
	qtype := dns.TypeA
	if env.Family == 6 {
		qtype = dns.TypeAAAA
	}
	var lastErr error
	for i, name := range names {
		if i == maxNSLookups {
			break
		}
		rep, err := iterate(ctx, env, budget, name, qtype, transport, depth, nil)
		if err != nil {
			if netguard.IsBlocked(err) || core.Expired(ctx) || errors.Is(err, errBudget) {
				return nil, err
			}
			lastErr = err
			continue
		}
		var out []netip.AddrPort
		for _, rr := range rep.msg.Answer[:min(len(rep.msg.Answer), MaxRecords)] {
			if ip := rrAddr(rr, env.Family); ip.IsValid() {
				out = append(out, netip.AddrPortFrom(ip, env.port()))
			}
		}
		if len(out) > 0 {
			return out, nil
		}
	}
	return nil, core.ForOtherName(lastErr)
}
