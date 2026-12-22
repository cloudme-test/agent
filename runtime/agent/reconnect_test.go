package agent_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"go.cloud.me/test-agent/internal/fakegw"
	"go.cloud.me/test-agent/runtime/gwselect"
)

// countingProber answers every probe with the same latency and counts them.
type countingProber struct{ n atomic.Int64 }

func (p *countingProber) probe(context.Context, gwselect.Candidate) (time.Duration, error) {
	p.n.Add(1)
	return 10 * time.Millisecond, nil
}

// A gateway that goes away makes all of its nodes reconnect at once. The
// connect loop's retry rounds reuse the round's ranking instead of measuring
// every candidate again: while every gateway is down, round after round tries
// them without a single new probe, and when one comes back the node connects.
func TestReconnectRoundsReuseTheRanking(t *testing.T) {
	h := newHarness(t, fakegw.Options{Gateways: []string{"hk", "eu"}})
	p := &countingProber{}
	h.cfg.Prober = p.probe
	h.start()
	h.session()
	first := p.n.Load()
	if first == 0 {
		t.Fatal("the first round measured nothing")
	}
	hk, eu := h.c.Gateway("hk"), h.c.Gateway("eu")
	for _, g := range []*fakegw.Gateway{hk, eu} {
		if err := g.SetDown(true); err != nil {
			t.Fatal(err)
		}
	}
	_ = h.c.Gateway("fallback").SetDown(true)
	fbBefore := h.c.Gateway("fallback").Handshakes()
	// Backoff 10-100 ms: many rounds in a second, each ending at the fallback's 503.
	eventually(t, "several rounds against the down gateways", func() bool {
		return h.c.Gateway("fallback").Handshakes() >= fbBefore+5
	})
	if n := p.n.Load(); n != first {
		t.Fatalf("%d probes after the retry rounds, want still %d: the rounds measured again", n, first)
	}
	if err := eu.SetDown(false); err != nil {
		t.Fatal(err)
	}
	if s := h.session(); s.Gateway != "eu" {
		t.Fatalf("reconnected to %s, want eu", s.Gateway)
	}
	_ = h.stop()
}

// After a session ends, the first reconnect waits a random part of
// ReconnectSpread (at least the backoff), so that the nodes of a gateway that
// went away do not all come back in the same second.
func TestReconnectAfterSessionEndIsSpread(t *testing.T) {
	h := newHarness(t, fakegw.Options{Gateways: []string{"hk"}})
	h.cfg.ReconnectSpread = 800 * time.Millisecond
	h.cfg.Rand = func() float64 { return 0.9 } // 720 ms
	h.start()
	s := h.session()
	start := time.Now()
	s.Close()
	s2 := h.sessionWithin(10 * time.Second)
	if took := time.Since(start); took < 700*time.Millisecond {
		t.Fatalf("reconnected after %v, want at least 0.9 × ReconnectSpread (720 ms)", took)
	}
	if s2.Gateway != "hk" {
		t.Fatalf("reconnected to %s", s2.Gateway)
	}
	_ = h.stop()
}
