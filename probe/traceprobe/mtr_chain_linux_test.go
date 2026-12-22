//go:build linux && netlab

package traceprobe

import (
	"context"
	"net"
	"net/netip"
	"testing"
	"time"

	"go.cloud.me/test-agent/internal/netlab"
	"go.cloud.me/test-agent/netguard/netguardtest"
	"go.cloud.me/test-agent/proto"
)

// TestMTRThroughRouters: in the netlab container MTR sees router 1, router 2
// and the target, with every probe answered. The routers' addresses are
// private, so with the guard as it is they are hidden in the result and in
// every round; the target shows.
func TestMTRThroughRouters(t *testing.T) {
	c := netlab.NewChain(t, 2, 0)
	targets := []netip.Addr{c.Target}
	if c.Target6.IsValid() {
		targets = append(targets, c.Target6)
	}
	for _, target := range targets {
		var rounds []proto.MTRRound
		res, err := MTR(context.Background(), Env{Guard: netguardtest.Loopback(t, target), Resolver: net.DefaultResolver, RoundInterval: 100 * time.Millisecond},
			proto.MTRParams{Host: target.String(), Protocol: "icmp", MaxHops: 30, Rounds: 3}, func(r proto.MTRRound) { rounds = append(rounds, r) })
		if err != nil || len(res.Hops) != 3 || res.Hops[2].IP != target.String() || res.Hops[0].Sent != 3 || res.Hops[0].Lost != 0 {
			t.Fatalf("%s mtr: %+v, %v", target, res, err)
		}
		all := [][]proto.MTRHop{res.Hops}
		for _, r := range rounds {
			all = append(all, r.Hops)
		}
		for _, hops := range all {
			if len(hops) < 2 || hops[0].IP != "" || hops[1].IP != "" {
				t.Errorf("%s mtr: router hops %+v, want their addresses hidden", target, hops)
			}
		}
	}
}
