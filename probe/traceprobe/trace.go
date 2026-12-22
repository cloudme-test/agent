package traceprobe

import (
	"context"
	"net/netip"
	"sync"
	"time"

	"go.cloud.me/test-agent/netguard"
	"go.cloud.me/test-agent/probe/core"
	"go.cloud.me/test-agent/probe/rxstamp"
	"go.cloud.me/test-agent/proto"
)

// hopResult is the outcome of all queries at one TTL.
type hopResult struct {
	hop     proto.TraceHop
	reached bool
	stop    bool
	err     error // first probe error that must end the trace (reply.err)
	// kernel and user count the answered probes whose RTT ends at the kernel's
	// receive stamp and at the agent's own time (the result's rx_clock).
	kernel, user int
}

// probeHop sends queries probes with the same TTL at once and waits for all.
// The hop IP is the first responder in query order whose address is shown;
// RTTs is never nil. A panic in one probe is raised again after all of them
// finished.
func probeHop(ctx context.Context, pr prober, ttl, queries int, timeout time.Duration) hopResult {
	replies := make([]reply, queries)
	var wg sync.WaitGroup
	var pan core.Panics
	for q := 0; q < queries; q++ {
		wg.Add(1)
		go func(q int) {
			defer wg.Done()
			pan.Do(func() { replies[q] = pr.probe(ctx, ttl, timeout) })
		}(q)
	}
	wg.Wait()
	pan.Rethrow()
	h := hopResult{hop: proto.TraceHop{TTL: ttl, RTTs: make([]float64, queries)}}
	for q, r := range replies {
		h.hop.RTTs[q] = r.rtt
		if r.from.IsValid() && h.hop.IP == "" {
			h.hop.IP = r.from.String()
		}
		if r.rtt >= 0 {
			if r.kernel {
				h.kernel++
			} else {
				h.user++
			}
		}
		h.reached = h.reached || r.reached
		h.stop = h.stop || r.stop
		if h.err == nil {
			h.err = r.err
		}
	}
	return h
}

// runHops probes TTL 1..maxHops and hands the results to onHop in TTL order.
// The window slides with the consumer: TTL n starts only once TTL n-window
// has been handed to onHop, so at most window TTLs are probed at once and,
// when the destination answers at TTL d, no TTL above d+window-1 was started.
// (Freeing a slot when a probe finishes instead lets a fast path run all
// maxHops TTLs before onHop sees the first answer from the destination; the
// flood of probes makes the destination's ICMP rate limiter drop the very
// answers the trace is waiting for.) It stops when onHop returns false or ctx
// ends. A panic while probing a TTL is raised again on the caller's
// goroutine when that TTL's turn comes.
func runHops(ctx context.Context, maxHops, window int, probe func(ctx context.Context, ttl int) hopResult,
	onHop func(hopResult) bool) {
	ctx2, cancel := context.WithCancel(ctx)
	defer cancel()
	results := make([]chan hopResult, maxHops+1)
	for i := range results {
		results[i] = make(chan hopResult, 1)
	}
	sem := make(chan struct{}, window) // one token per TTL started and not yet handed to onHop
	var pan core.Panics
	go pan.Do(func() {
		for ttl := 1; ttl <= maxHops; ttl++ {
			select {
			case sem <- struct{}{}:
			case <-ctx2.Done():
				return
			}
			go func(ttl int) {
				var r hopResult
				pan.Do(func() { r = probe(ctx2, ttl) })
				results[ttl] <- r // after a panic: a zero result, then Rethrow below
			}(ttl)
		}
	})
	for ttl := 1; ttl <= maxHops; ttl++ {
		select {
		case r := <-results[ttl]:
			<-sem // the window slides on
			pan.Rethrow()
			if ctx.Err() != nil || !onHop(r) {
				return
			}
		case <-ctx.Done():
			return
		}
	}
}

// openProber is newProber; tests replace it with a fake to drive Trace and MTR
// without a raw socket.
var openProber = newProber

// Trace runs KindTrace. Each finished hop is emitted (in TTL order) as soon
// as all hops before it are known. The result's Hops and every RTTs slice are
// never nil (the schema forbids null). On timeout or cancellation the hops so
// far are returned with ctx's error. When the guard refuses a probe's own
// connection (UDP and TCP dial through it on every probe) the hops so far are
// returned with that *netguard.BlockedError, which the executor reports as
// failed/blocked_by_policy. Replies from addresses on the node's side of the
// network show without their address (hideLocalHops), in the result and in
// what is emitted. RxClock says where the receive times of the reported hops'
// RTTs come from.
func Trace(ctx context.Context, env Env, p proto.TraceParams, emit func(proto.TraceHop)) (*proto.TraceResult, error) {
	dst, err := netguard.Resolve(ctx, env.Guard, env.Resolver, p.Host, env.Family)
	if err != nil {
		return nil, err
	}
	pr, err := openProber(p.Protocol, dst, p.Port, env.Guard)
	if err != nil {
		return nil, err
	}
	defer pr.close()
	return traceVia(ctx, env, hideLocalHops(pr, env.Guard, dst), dst, p, emit)
}

// traceVia is Trace after the target was resolved, checked and the prober
// opened; tests drive it with a fake prober.
func traceVia(ctx context.Context, env Env, pr prober, dst netip.Addr, p proto.TraceParams, emit func(proto.TraceHop)) (*proto.TraceResult, error) {
	res := &proto.TraceResult{ResolvedIP: dst.String(), Protocol: p.Protocol, Hops: []proto.TraceHop{}}
	timeout := env.probeTimeout()
	var probeErr error
	var kernel, user int
	runHops(ctx, p.MaxHops, env.window(),
		func(ctx context.Context, ttl int) hopResult { return probeHop(ctx, pr, ttl, p.Queries, timeout) },
		func(h hopResult) bool {
			if h.err != nil {
				probeErr = h.err // this hop is not reported: its probes were never sent
				return false
			}
			res.Hops = append(res.Hops, h.hop)
			kernel, user = kernel+h.kernel, user+h.user
			emit(h.hop)
			if h.reached {
				res.Reached = true
				return false
			}
			return !h.stop
		})
	res.RxClock = rxstamp.ClockName(kernel, user)
	if probeErr != nil {
		return res, probeErr
	}
	return res, ctx.Err()
}
