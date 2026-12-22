//go:build linux && netlab

package traceprobe

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"testing"
	"time"

	"go.cloud.me/test-agent/internal/netlab"
	"go.cloud.me/test-agent/netguard/netguardtest"
	"go.cloud.me/test-agent/proto"
)

// TestTraceThroughRouters runs in the netlab container: two routers in
// network namespaces must show up as hops 1 and 2, the target as hop 3. The
// routers' addresses are private, like a home LAN's: they show only when the
// guard allows them (here, a test allowance); with the guard as it is, the
// two hops answer and keep their RTTs but not their addresses. One loss is
// excused (judgeTrace): a hop none of whose answers came, shown as * as the
// product shows it, or one probe; every hop's address and order and the
// target's TTL must be right (before v1.5 any loss failed it, and once on a CI
// host the target's namespace ran out of ICMP error budget; netlab lifts that
// budget now, icmpBudget).
func TestTraceThroughRouters(t *testing.T) {
	c := netlab.NewChain(t, 2, 0)
	type fam struct {
		routers []netip.Addr
		target  netip.Addr
	}
	fams := []fam{{c.Routers, c.Target}}
	if c.Target6.IsValid() {
		fams = append(fams, fam{c.Routers6, c.Target6})
	}
	for _, f := range fams {
		want := append(append([]netip.Addr{}, f.routers...), f.target)
		for _, shown := range []bool{true, false} {
			guard := netguardtest.Loopback(t, f.target)
			if shown {
				guard = netguardtest.Loopback(t, want...)
			}
			env := Env{Guard: guard, Resolver: net.DefaultResolver, ProbeTimeout: time.Second}
			for _, p := range []string{"icmp", "udp", "tcp"} {
				port := map[string]int{"icmp": 0, "udp": 33434, "tcp": 80}[p]
				var emitted []proto.TraceHop
				res, err := Trace(context.Background(), env, proto.TraceParams{Host: f.target.String(), Protocol: p, Port: port, MaxHops: 30, Queries: 2},
					func(h proto.TraceHop) { emitted = append(emitted, h) })
				if err != nil {
					t.Fatalf("%s %s: %v", f.target, p, err)
				}
				if err := judgeTrace(res.Hops, res.Reached, shownAs(want, len(f.routers), shown), 2, targetHopMayBeLost); err != nil {
					t.Errorf("%s %s (routers shown: %v): %v: %+v", f.target, p, shown, err, res)
					continue
				}
				if len(emitted) != len(res.Hops) {
					t.Errorf("%s %s: %d hops emitted, %d in the result", f.target, p, len(emitted), len(res.Hops))
					continue
				}
				for i, h := range res.Hops {
					if emitted[i].TTL != h.TTL || emitted[i].IP != h.IP {
						t.Errorf("%s %s hop %d emitted %+v, in the result %+v", f.target, p, i+1, emitted[i], h)
					}
				}
			}
		}
	}
}

// TestTraceThroughRoutersRepeated repeats the traces of TestTraceThroughRouters
// and requires that, on this loss-free chain, at most one loss happens in the
// whole run, a probe or a hop none of whose probes was answered
// (judgeRepeated). (Zero would be the aim; one is excused as in the single
// run, so that the test does not flake. The kernel's ICMP error budget, which
// once cost the target's answers, is per namespace on kernel 6.12 and netlab
// lifts it, icmpBudget. Two losses are no flake.) It pins two failures that one
// run shows only now and then (before the fixes, one trace in two lost a TCP
// probe, and UDP lost whole hops):
//   - TCP: Linux fails a connecting socket on any ICMP error, Time Exceeded
//     included, and the dial error can reach the probe before the raw-socket
//     reader has delivered the same ICMP packet;
//   - UDP: the target answers every probe with an ICMP error, which the
//     kernel rate-limits globally (a burst of 50, refilled at 1000 per second
//     when used up); a trace that runs ahead of its first answer from the
//     target (see runHops) drains that budget and loses answers.
//
// The load is kept below that budget on purpose: two queries and a pause
// between rounds. Raising it makes the kernel, not the prober, drop answers.
func TestTraceThroughRoutersRepeated(t *testing.T) {
	c := netlab.NewChain(t, 2, 0)
	type fam struct {
		routers []netip.Addr
		target  netip.Addr
	}
	fams := []fam{{c.Routers, c.Target}}
	if c.Target6.IsValid() {
		fams = append(fams, fam{c.Routers6, c.Target6})
	}
	const maxLost = 1
	var traces []chainTrace
	for round := 0; round < 6; round++ {
		for _, f := range fams {
			want := append(append([]netip.Addr{}, f.routers...), f.target)
			env := Env{Guard: netguardtest.Loopback(t, want...), Resolver: net.DefaultResolver, ProbeTimeout: time.Second}
			for _, p := range []string{"icmp", "udp", "tcp"} {
				port := map[string]int{"icmp": 0, "udp": 33434, "tcp": 80}[p]
				res, err := Trace(context.Background(), env, proto.TraceParams{Host: f.target.String(), Protocol: p, Port: port, MaxHops: 30, Queries: 2}, func(proto.TraceHop) {})
				if err != nil {
					t.Fatalf("round %d %s %s: %v", round, f.target, p, err)
				}
				name := fmt.Sprintf("round %d %s %s", round, f.target, p)
				traces = append(traces, chainTrace{name, res.Hops, res.Reached, shownAs(want, len(f.routers), true)})
				if losses, err := checkChainTrace(res.Hops, res.Reached, shownAs(want, len(f.routers), true), 2, targetHopMayBeLost); err == nil && losses > 0 {
					t.Logf("%s: %d lost: %+v", name, losses, res.Hops)
				}
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	// A lost hop counts once, the target's own (where excused) too: a target
	// whose answer at its TTL is always lost fails here however the single run
	// excuses it.
	if err := judgeRepeated(traces, 2, maxLost, targetHopMayBeLost); err != nil {
		t.Error(err)
	}
}

// shownAs is want as a trace shows it: the routers' addresses only when
// shown (the guard allows them), the target's always.
func shownAs(want []netip.Addr, routers int, shown bool) []string {
	out := make([]string, len(want))
	for i, a := range want {
		if shown || i >= routers {
			out[i] = a.String()
		}
	}
	return out
}
