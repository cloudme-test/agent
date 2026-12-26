//go:build darwin

package traceprobe

import (
	"context"
	"net/netip"
	"testing"
	"time"

	"go.cloud.me/test-agent/probe/icmpx"
)

// TestTCPRefusalWaitsForItsPacket: on macOS the connect fails a moment before
// the ICMP packet that ended it is queued. A packet that comes 10 ms after the
// error, with a queue that is empty until then, still names the router: the
// refusal is not taken for the target's own.
func TestTCPRefusalWaitsForItsPacket(t *testing.T) {
	p := rstProber(t)
	router := icmpx.Packet{Kind: icmpx.KindUnreachable, From: netip.MustParseAddr("192.0.2.1")}
	pkts := make(chan icmpx.Packet, 1)
	time.AfterFunc(10*time.Millisecond, func() { pkts <- router })
	dctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	pk, got, timedOut := p.settle(context.Background(), dctx, pkts, time.Now())
	if !got || timedOut || pk.From != router.From {
		t.Fatalf("settle = %+v, %v, %v; want the router's packet", pk, got, timedOut)
	}
	// Near the probe's deadline Sync has icmpGrace, enough for the moment it waits.
	dctx, cancel = context.WithTimeout(context.Background(), time.Millisecond)
	defer cancel()
	if _, got, timedOut := p.settle(context.Background(), dctx, make(chan icmpx.Packet), time.Now()); got || timedOut {
		t.Fatalf("settle at the probe's deadline: got %v, timed out %v; want neither", got, timedOut)
	}
}
