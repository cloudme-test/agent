// Package dnsprobe implements the DNS probe (all record types, system or
// given resolver, UDP/TCP, iterative trace from the root servers) and the
// pollution probe.
//
// The node's network stays out of results: the system resolver is reported as
// "system", and a lookup on it whose answer points into the node's own network
// ends ok with the records withheld (proto.DNSResult.AnswersBlocked, reason
// local_answer); one whose address is a fake-IP resolver's or a local NAT64's
// is reported as it came, flagged (proto.DNSResult.Synthetic), for the center
// to judge. Residual risks that are accepted: an internal name under a public
// suffix still returns its records that carry neither an address nor a target
// name (TXT above all), and whether such a name exists internally shows in its
// rcode or in the withheld flag; a resolver named by the task is not checked,
// so a router on the LAN that intercepts port 53 answers it with its internal
// view. Each answer section reports at most 256 records (MaxRecords).
package dnsprobe

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"strings"
	"time"

	"github.com/miekg/dns"

	"go.cloud.me/test-agent/netguard"
	"go.cloud.me/test-agent/probe/core"
	"go.cloud.me/test-agent/probe/rxstamp"
	"go.cloud.me/test-agent/proto"
)

const (
	// DefaultQueryTimeout bounds one query attempt (connect, send and wait
	// for the answer together); UDP tries twice, so a silent resolver fails
	// after 8 s, inside the 10 s DNS task timeout.
	DefaultQueryTimeout = 4 * time.Second
	// DefaultPollutionWait is how long the pollution probe listens for a forged answer.
	DefaultPollutionWait = 3 * time.Second
	traceQueryTimeout    = 2 * time.Second
	maxTraceSteps        = 16
	maxServersPerStep    = 3
	maxGlueDepth         = 2
	ednsSize             = 1232
)

// MaxTraceQueries is the query budget of one DNS trace, shared with the
// lookups of name servers without glue: every server the trace asks counts
// once, the servers that did not answer included. A query whose UDP answer was
// truncated is repeated over TCP within the same unit, so one trace sends at
// most about 80 queries, and an answer over TCP can be up to 64 KB. A normal
// trace takes a handful; a hostile delegation chain (every step glue-less,
// every name server lookup walking from the root again) would otherwise send
// hundreds within the task timeout, to wherever its glue points.
const MaxTraceQueries = 40

// MaxRecords is how many records of one section of one DNS message are looked
// at and reported (DNSResult.Answers and each trace step's answers hold at most
// this many; the rest is dropped). A 64 KB answer over TCP, its names
// compressed to two bytes, holds thousands; real answers and referrals hold a
// few dozen.
const MaxRecords = 256

// SystemResolverName stands for the node's system resolver in DNSResult.Resolver:
// its address is the hoster's (often the home router) and never reported.
const SystemResolverName = "system"

// Env is what the DNS probes need from the executor.
type Env struct {
	Guard  netguard.Checker
	Family netguard.Family // trace: 6 uses IPv6 root servers and AAAA glue, otherwise IPv4
	// SystemDNS returns the node's own resolver; nil means SystemResolver. The
	// system resolver is configured by the hoster, never by the task, so
	// exactly its address and port are exempt from the guard
	// (netguard.SystemResolverDialer; it is often 127.0.0.53 or the home
	// router). Every other DNS connection — a resolver named by the task, the
	// servers met during a trace, the pollution probe address — goes through
	// the fully checked dialer.
	SystemDNS func() (netip.AddrPort, error)
	// SystemServers returns all of the node's own resolvers and those of them that
	// are to be asked, the ones that answer, in the order they are set up in. nil, or
	// none to ask: SystemDNS alone.
	SystemServers func() (all, ask []netip.AddrPort)
	// RootServers replaces the root hints (tests). Port is the DNS port of
	// every server met during a trace and of the pollution probe; 0 = 53.
	RootServers []netip.Addr
	Port        uint16
	// QueryTimeout (one attempt, connect included) and PollutionWait
	// (pollution probe, task 10c) override the defaults (tests).
	QueryTimeout  time.Duration
	PollutionWait time.Duration
}

func (e Env) port() uint16 {
	if e.Port != 0 {
		return e.Port
	}
	return 53
}

func (e Env) queryTimeout() time.Duration {
	if e.QueryTimeout > 0 {
		return e.QueryTimeout
	}
	return DefaultQueryTimeout
}

// Query runs KindDNS. Params were validated by the executor (ParamsFor);
// a bad value that still gets here fails (never rejected).
func Query(ctx context.Context, env Env, p proto.DNSParams) (*proto.DNSResult, error) {
	qtype, ok := dns.StringToType[p.Type]
	if !ok {
		return nil, core.Failf(proto.StatusFailed, proto.CodeInvalidParams, "record type %q", p.Type)
	}
	if p.Transport != "udp" && p.Transport != "tcp" {
		return nil, core.Failf(proto.StatusFailed, proto.CodeInvalidParams, "transport %q", p.Transport)
	}
	qname := dns.Fqdn(p.Name)
	if p.Type == "PTR" {
		if a, err := netip.ParseAddr(p.Name); err == nil {
			if qname, err = dns.ReverseAddr(a.String()); err != nil {
				return nil, core.Fail(proto.StatusFailed, proto.CodeInvalidParams, err)
			}
		}
	}
	if p.Trace {
		return trace(ctx, env, p, qname, qtype)
	}
	if p.Resolver == "" && env.SystemServers != nil {
		if all, ask := env.SystemServers(); len(ask) > 0 {
			return querySystem(ctx, env, all, ask, newQuery(qname, qtype, true), p.Transport)
		}
	}
	server, dialer, err := pickServer(env, p.Resolver)
	if err != nil {
		return nil, err
	}
	var clock rxstamp.Clock
	r, rtt, transport, err := exchange(ctx, dialer, server, newQuery(qname, qtype, true), p.Transport, env.queryTimeout(), 2, &clock)
	if err != nil {
		if p.Resolver == "" {
			// The system resolver is the hoster's, usually its LAN router, and the
			// transport error names it ("read udp 192.168.1.1:53: i/o timeout").
			// A failed query has no DNSResult whose Resolver the result writer
			// could scrub, so the message is cleaned here; %w-style wrapping keeps
			// the chain for Classify.
			err = withoutServer(err, server)
		}
		return nil, core.InPhase(core.PhaseDNS, err)
	}
	res := &proto.DNSResult{
		Resolver:  server.String(),
		Transport: transport,
		Rcode:     Rcode(r),
		TimeMs:    core.Ms(rtt),
		Answers:   Records(r.Answer),
		RxClock:   clock.Name(),
	}
	if p.Resolver == "" {
		if err := asSystem(res, env.Guard, r); err != nil {
			return nil, err
		}
	}
	return res, nil
}

// withoutServer is err without the address of one of the node's own resolvers.
func withoutServer(err error, server netip.AddrPort) error {
	return &core.Redact{Err: err, Addrs: []string{server.String(), server.Addr().String()}, With: "system resolver"}
}

// asSystem makes res, of the answer r, the result of the node's own resolver.
//
// The hoster's resolver may answer from its own network (split-horizon DNS, the
// router's leases and hosts file, a sinkhole): such an answer is withheld, the lookup
// itself stays ok (a hijack test concludes from it). A synthetic address is reported as
// it came, flagged.
func asSystem(res *proto.DNSResult, g netguard.Checker, r *dns.Msg) error {
	res.Resolver = SystemResolverName
	local, synthetic, err := localAnswer(g, r)
	if err != nil {
		return err
	}
	res.Synthetic = synthetic
	if local {
		res.Answers, res.AnswersBlocked, res.BlockedReason = []proto.DNSRecord{}, true, proto.BlockedLocalAnswer
	}
	return nil
}

// localAnswer reports whether answer r points into the node's own network: an
// A or AAAA record (answer and additional section) or an SVCB/HTTPS address
// hint with an address the guard refuses, or a CNAME, SRV, MX, NS, PTR or
// SVCB/HTTPS target, or an SOA's primary server or mailbox, that is a local name
// (netguard.LocalName). It looks at the
// records Records reports and as many of the additional ones. An address when
// the guard cannot read the node's networks makes the lookup fail on the node
// (internal) instead, without the address: it cannot tell.
//
// synthetic reports a synthetic address of a fake-IP resolver or a local NAT64
// (netguard.FakeIP) among them, which the guard is not asked about (it refuses
// the range like any reserved address). Agents before 1.3.0 failed the lookup
// on the node (internal) for it, as it says nothing about the name and is no
// hijack; from 1.3.0 the records are reported with proto.DNSResult.Synthetic
// (capability dns_synthetic): the center keeps the answer only where it is
// exactly its own answer for a full recursion task's one-time name (which may
// come from that range) and fails every other one as before.
func localAnswer(g netguard.Checker, r *dns.Msg) (local, synthetic bool, err error) {
	for _, rrs := range [][]dns.RR{r.Answer, r.Extra} {
		for _, rr := range rrs[:min(len(rrs), MaxRecords)] {
			var ips []net.IP
			var target, mailbox string
			switch v := rr.(type) {
			case *dns.A:
				ips = append(ips, v.A)
			case *dns.AAAA:
				ips = append(ips, v.AAAA)
			case *dns.SVCB:
				ips, target = svcbHints(v.Value), v.Target
			case *dns.HTTPS:
				ips, target = svcbHints(v.Value), v.Target
			case *dns.CNAME:
				target = v.Target
			case *dns.SRV:
				target = v.Target
			case *dns.MX:
				target = v.Mx
			case *dns.NS:
				target = v.Ns
			case *dns.PTR:
				target = v.Ptr
			case *dns.SOA:
				target, mailbox = v.Ns, v.Mbox
			}
			if netguard.LocalName(target) || netguard.LocalName(mailbox) {
				return true, synthetic, nil
			}
			for _, ip := range ips {
				a, ok := netip.AddrFromSlice(ip)
				if !ok {
					continue
				}
				if netguard.FakeIP(a) {
					synthetic = true
					continue
				}
				var b *netguard.BlockedError
				switch err := g.Check(a.Unmap()); {
				case err == nil:
				case errors.As(err, &b) && b.Reason == netguard.ReasonLocalUnknown:
					return false, false, core.Failf(proto.StatusFailed, proto.CodeInternal, "local networks unavailable")
				default:
					return true, synthetic, nil
				}
			}
		}
	}
	return false, synthetic, nil
}

func svcbHints(kvs []dns.SVCBKeyValue) []net.IP {
	var out []net.IP
	for _, kv := range kvs {
		switch h := kv.(type) {
		case *dns.SVCBIPv4Hint:
			out = append(out, h.Hint...)
		case *dns.SVCBIPv6Hint:
			out = append(out, h.Hint...)
		}
	}
	return out
}

func pickServer(env Env, resolver string) (netip.AddrPort, *net.Dialer, error) {
	if resolver == "" {
		sys := env.SystemDNS
		if sys == nil {
			sys = SystemResolver
		}
		ap, err := sys()
		if err != nil {
			return netip.AddrPort{}, nil, core.Fail(proto.StatusFailed, proto.CodeDNSFailed, err)
		}
		// Only this address and port skip the guard.
		return ap, netguard.SystemResolverDialer(env.Guard, ap), nil
	}
	ap, err := netip.ParseAddrPort(resolver)
	if err != nil {
		a, err2 := netip.ParseAddr(resolver)
		if err2 != nil {
			return netip.AddrPort{}, nil, core.Failf(proto.StatusFailed, proto.CodeInvalidParams, "resolver %q", resolver)
		}
		ap = netip.AddrPortFrom(a, 53)
	}
	if err := env.Guard.Check(ap.Addr()); err != nil {
		return netip.AddrPort{}, nil, err
	}
	return ap, netguard.Dialer(env.Guard), nil
}

func newQuery(qname string, qtype uint16, rd bool) *dns.Msg {
	m := new(dns.Msg)
	m.SetQuestion(qname, qtype)
	m.RecursionDesired = rd
	m.SetEdns0(ednsSize, false)
	return m
}

// exchange sends m to server. UDP is tried up to tries times on timeout and
// repeated over TCP when the answer is truncated. It returns the transport
// that produced the answer, and counts in clock (when not nil) whether the
// RTT of the answer ends at the kernel's receive stamp (UDP, exchangeUDP).
//
// Every attempt, connect included, gets at most timeout: the dns.Client
// copies d and applies its Timeout to the reads and writes only, so a
// resolver that silently drops SYNs would otherwise hold a TCP connect until
// ctx ends or the OS gives up (about two minutes). An attempt that runs out is
// an ordinary network timeout (retried for UDP, then failed/timeout). ctx is
// the caller's: when it ends, nothing is retried, and the caller classifies
// the error from ctx (the task ran out or was cancelled). A cancel closes the
// connection under the exchange (closeOnCancel) and the error returned is
// ctx's, so a probe waiting for an answer ends at once.
func exchange(ctx context.Context, d *net.Dialer, server netip.AddrPort, m *dns.Msg, transport string,
	timeout time.Duration, tries int, clock *rxstamp.Clock) (*dns.Msg, time.Duration, string, error) {
	if transport == "tcp" {
		tries = 1
	}
	var lastErr error
	for i := 0; i < tries; i++ {
		c := &dns.Client{Net: transport, Dialer: d, Timeout: timeout, UDPSize: ednsSize}
		actx, cancel := context.WithTimeout(ctx, timeout)
		var r *dns.Msg
		var rtt time.Duration
		var kernel bool
		var err error
		if transport == "udp" {
			r, rtt, kernel, err = exchangeUDP(actx, c, d, server, m)
		} else {
			r, rtt, err = exchangeContext(actx, c, m, server.String())
		}
		cancel()
		if err != nil && ctx.Err() == context.Canceled {
			// The task was cancelled and its connection closed under the
			// exchange (closeOnCancel): the error says no more than that.
			return nil, 0, transport, ctx.Err()
		}
		if err == nil {
			if r.Truncated && transport == "udp" {
				return exchange(ctx, d, server, m, "tcp", timeout, 1, clock)
			}
			if clock != nil {
				clock.Add(kernel)
			}
			return r, rtt, transport, nil
		}
		lastErr = err
		if ctx.Err() != nil || !isTimeout(err) {
			break
		}
	}
	return nil, 0, transport, lastErr
}

func isTimeout(err error) bool {
	var ne net.Error
	return errors.Is(err, os.ErrDeadlineExceeded) || (errors.As(err, &ne) && ne.Timeout())
}

// closeOnCancel closes c when ctx is cancelled, so that a read or write in
// progress on it returns at once: miekg/dns obeys only a context's deadline,
// so a probe waiting for an answer would return when its read deadline passed,
// seconds after the cancel. Only a cancel closes c. A deadline is the socket's
// own deadline, and an attempt's timeout must stay the i/o timeout that
// exchange retries on, which a close would turn into "use of closed network
// connection". The caller defers the returned stop (before its own Close, so
// that runs first), which ends the watch once the exchange is over; a close
// that is already under way then meets the caller's own, and closing twice is
// harmless.
func closeOnCancel(ctx context.Context, c interface{ Close() error }) (stop func() bool) {
	return context.AfterFunc(ctx, func() {
		if ctx.Err() == context.Canceled {
			c.Close()
		}
	})
}

// exchangeContext is dns.Client.ExchangeContext with the connection closed
// when ctx is cancelled (closeOnCancel).
func exchangeContext(ctx context.Context, c *dns.Client, m *dns.Msg, address string) (*dns.Msg, time.Duration, error) {
	conn, err := c.DialContext(ctx, address)
	if err != nil {
		return nil, 0, err
	}
	defer conn.Close()
	stop := closeOnCancel(ctx, conn)
	defer stop()
	return c.ExchangeWithConnContext(ctx, m, conn)
}

// Rcode is r's response code as text ("NOERROR", "NXDOMAIN", ...; "RCODE<n>"
// for a code without a name), extended rcode included.
func Rcode(r *dns.Msg) string {
	if s, ok := dns.RcodeToString[r.Rcode]; ok {
		return s
	}
	return fmt.Sprintf("RCODE%d", r.Rcode)
}

// Records converts answer records to presentation format, never nil, at most
// MaxRecords of them. The encrypted DNS probes report their answers with it.
func Records(rrs []dns.RR) []proto.DNSRecord {
	out := []proto.DNSRecord{}
	for _, rr := range rrs[:min(len(rrs), MaxRecords)] {
		h := rr.Header()
		if h.Rrtype == dns.TypeOPT {
			continue
		}
		out = append(out, proto.DNSRecord{
			Name: h.Name,
			Type: dns.TypeToString[h.Rrtype],
			TTL:  h.Ttl,
			Data: strings.TrimPrefix(rr.String(), h.String()),
		})
	}
	return out
}
