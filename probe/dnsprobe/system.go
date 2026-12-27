package dnsprobe

import (
	"context"
	"net/netip"
	"slices"
	"time"

	"github.com/miekg/dns"

	"go.cloud.me/test-agent/netguard"
	"go.cloud.me/test-agent/probe/core"
	"go.cloud.me/test-agent/probe/rxstamp"
	"go.cloud.me/test-agent/proto"
)

// systemRounds is when a question to the node's own resolvers is asked again; tests
// shorten it. together is how far apart two answers of one server can be that it gave
// at the same moment.
var systemRounds = []time.Duration{0, time.Second, 1500 * time.Millisecond, 2 * time.Second, 3 * time.Second, 4 * time.Second}

const together = 30 * time.Millisecond

// try is one asking of querySystem.
type try struct {
	server    netip.AddrPort
	sent      time.Time
	r         *dns.Msg
	rtt       time.Duration
	transport string
	clock     *rxstamp.Clock
	err       error
}

// querySystem is Query for a test that names no resolver: it asks the node's own, those
// in ask, and goes on as the node's lookups do (package nameservers): the first server
// again after a second without an answer and the second one with it, then all. Any
// answer counts, an error too: it is what the test wants to know. The result says which
// server it was, when it was not the first of all, and how long the node had waited.
func querySystem(ctx context.Context, env Env, all, ask []netip.AddrPort, m *dns.Msg, transport string) (*proto.DNSResult, error) {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	whole := 2 * env.queryTimeout() // as for two attempts at a resolver that is named
	start := time.Now()
	answers := make(chan try, len(systemRounds)*len(ask))
	open, asked := 0, 0 // tries under way; servers that have been asked
	send := func(server netip.AddrPort) {
		open++
		q := m.Copy()
		q.Id = dns.Id()
		go func() {
			t := try{server: server, sent: time.Now(), clock: new(rxstamp.Clock)}
			t.r, t.rtt, t.transport, t.err = exchange(ctx, netguard.SystemResolverDialer(env.Guard, server), server, q, transport,
				whole-time.Since(start), 1, t.clock)
			answers <- t
		}()
	}
	failed := map[netip.AddrPort]bool{}
	round := func(n int) {
		if transport == "tcp" { // a connection repeats its question by itself
			if n < len(ask) {
				asked = n + 1
				send(ask[n])
			}
			return
		}
		upTo := len(ask)
		if n < 2 {
			upTo = min(n+1, len(ask))
		}
		asked = max(asked, upTo)
		for _, s := range ask[:asked] {
			if !failed[s] {
				send(s)
			}
		}
	}
	timer := time.NewTimer(0)
	defer timer.Stop()
	next := 0
	var good []try
	var last try
	for len(good) == 0 {
		select {
		case <-timer.C:
			if next < len(systemRounds) {
				round(next)
				next++
			}
			if next < len(systemRounds) {
				timer.Reset(time.Until(start.Add(systemRounds[next])))
			}
		case t := <-answers:
			open--
			if t.err == nil {
				good = append(good, t)
				break
			}
			last = t
			if ctx.Err() == nil && !isTimeout(t.err) { // nobody there: the next one at once
				failed[t.server] = true
				if open == 0 && asked < len(ask) {
					asked++
					send(ask[asked-1])
				}
			}
			if open == 0 && (ctx.Err() != nil || len(failed) == len(ask) || time.Since(start) >= whole-together) {
				return nil, core.InPhase(core.PhaseDNS, withoutServer(last.err, last.server))
			}
		}
	}
	// A slow server answers all it was asked at once: its time is that of the first asking.
	t := good[0]
	for wait := time.After(together); next > 1 && open > 0 && wait != nil; {
		select {
		case o := <-answers:
			open--
			if o.err == nil && o.server == t.server && o.sent.Before(t.sent) {
				t = o
			}
		case <-wait:
			wait = nil
		}
	}
	res := &proto.DNSResult{Transport: t.transport, Rcode: Rcode(t.r), TimeMs: core.Ms(t.rtt), Answers: Records(t.r.Answer), RxClock: t.clock.Name()}
	if n := slices.Index(all, t.server) + 1; n > 1 {
		res.SystemServer = n
	}
	if waited := t.sent.Sub(start); waited >= 5*time.Millisecond {
		res.DNSWaitMs = core.Ms(waited)
	}
	if err := asSystem(res, env.Guard, t.r); err != nil {
		return nil, err
	}
	return res, nil
}
