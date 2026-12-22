package agent_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"go.cloud.me/test-agent/internal/fakegw"
	"go.cloud.me/test-agent/proto"
)

// A fresh answer of the center without gateways: the connect loop treats it
// like a failed fetch for the gateway list. A reconnect while the center lists
// no gateways goes back to the gateway the agent knows, not to the fallback.
func TestEmptyListReconnectStaysOnGateway(t *testing.T) {
	h, _ := newRegistryHarness(t, fakegw.Options{Gateways: []string{"hk", "eu"},
		Config: proto.NodeConfig{HeartbeatSec: 1, GatewaysRev: "r1"}},
		map[string]time.Duration{"hk": 10 * time.Millisecond, "eu": 50 * time.Millisecond})
	h.start()
	s1 := h.session()
	if s1.Gateway != "hk" {
		t.Fatalf("first session on %s, want hk", s1.Gateway)
	}
	h.c.SetActiveGateways([]string{})
	queries := len(h.c.BootstrapQueries())
	s1.Close()
	s2 := h.sessionWithin(5 * time.Second)
	if s2.Gateway != "hk" || s2.Direct {
		t.Fatalf("session after the list went empty on %s direct=%v, want hk over its domain", s2.Gateway, s2.Direct)
	}
	if n := len(h.c.BootstrapQueries()); n <= queries {
		t.Fatal("the agent did not ask the center before reconnecting (the test proves nothing)")
	}
	if got := strings.Count(h.logs.String(), "bootstrap lists no gateways"); got != 1 {
		t.Fatalf("%d warnings about the empty list for one round, want exactly 1", got)
	}
	// And again: the list kept is still the one from before.
	s2.Close()
	if s3 := h.sessionWithin(5 * time.Second); s3.Gateway != "hk" {
		t.Fatalf("second reconnect on %s, want hk", s3.Gateway)
	}
	_ = h.stop()
}

// The gateways kept for a round whose answer lists none are prev's, then the
// disk cache's (TestCacheUsedAfterEmptyBootstrap), and only then none at all:
// the fallback of the fresh answer alone. Here nothing is known yet, so there
// is no list the fallback's challenge could be checked against, and the agent
// signs nothing: no session, and it does not handshake again and again with the
// gateway it never saw listed.
func TestEmptyListWithoutAnyKnownGatewaySignsNothing(t *testing.T) {
	h := newHarness(t, fakegw.Options{Gateways: []string{"hk"}})
	h.c.SetActiveGateways([]string{})
	h.start()
	eventually(t, "a refused fallback challenge", func() bool { return h.logged("not signing") })
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, err := h.c.NextSession(ctx); err == nil {
		t.Fatal("a session without any gateway list to check the challenge against")
	}
	if n := h.c.Gateway("hk").Handshakes(); n != 0 {
		t.Fatalf("hk saw %d handshakes although it was never listed", n)
	}
	_ = h.stop()
}
