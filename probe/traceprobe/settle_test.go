package traceprobe

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"os"
	"syscall"
	"testing"
	"time"

	"go.cloud.me/test-agent/probe/icmpx"
)

// TestTCPSettleSyncDeadline: settle gives Sync until the later of the
// probe's own deadline and icmpGrace after the failed connect, never past
// the context of the whole trace: a probe takes no longer than the grace let
// it before v1.5.
func TestTCPSettleSyncDeadline(t *testing.T) {
	failed := time.Now()
	far := failed.Add(time.Second)
	cases := []struct {
		name     string
		ctx      time.Time // the trace's deadline, zero for none
		dctx     time.Time // the probe's
		deadline time.Time // Sync's
	}{
		{"the probe's deadline is later", time.Time{}, far, far},
		{"the grace is later", time.Time{}, failed.Add(10 * time.Millisecond), failed.Add(icmpGrace)},
		{"the trace ends first", failed.Add(500 * time.Millisecond), far, failed.Add(500 * time.Millisecond)},
	}
	for _, c := range cases {
		ctx := context.Background()
		if !c.ctx.IsZero() {
			var cancel context.CancelFunc
			ctx, cancel = context.WithDeadline(ctx, c.ctx)
			defer cancel()
		}
		dctx, cancel := context.WithDeadline(ctx, c.dctx)
		defer cancel()
		deadlines := make(chan time.Time, 1)
		p := &tcpProber{sync: func(sctx context.Context) error {
			d, ok := sctx.Deadline()
			if !ok {
				d = time.Time{}
			}
			deadlines <- d
			return nil
		}}
		p.settle(ctx, dctx, make(chan icmpx.Packet), failed)
		select {
		case got := <-deadlines:
			if !got.Equal(c.deadline) {
				t.Errorf("%s: Sync's deadline %v after the failure, want %v", c.name, got.Sub(failed), c.deadline.Sub(failed))
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: Sync was not called", c.name)
		}
	}
}

// TestTCPSettleOutcomes: what settle makes of each answer of Sync. A packet
// handed on by the time Sync returns is taken (also when Sync ran out of
// time); none means none came, at once, and settle says when that was
// because Sync ran out of time (SyncCapped); a socket that cannot tell
// (icmpx.ErrSyncUnsupported) still takes a packet that comes during the
// grace, and gives up after it.
func TestTCPSettleOutcomes(t *testing.T) {
	router := icmpx.Packet{Kind: icmpx.KindUnreachable, From: netip.MustParseAddr("192.0.2.1")}
	unsupported := fmt.Errorf("test: %w", icmpx.ErrSyncUnsupported)
	for _, c := range []struct {
		name     string
		err      error
		packet   bool // Sync hands the packet on before it returns
		got      bool
		timedOut bool
	}{
		{"synced, a packet", nil, true, true, false},
		{"synced, none", nil, false, false, false},
		{"out of time, a packet", context.DeadlineExceeded, true, true, false},
		{"out of time, none", context.DeadlineExceeded, false, false, true},
		{"cancelled, none", context.Canceled, false, false, false},
		{"cannot tell, a packet", unsupported, true, true, false},
		{"cannot tell, none", unsupported, false, false, false},
	} {
		// A packet and Sync's answer are both there when settle looks: it takes
		// the packet whichever it sees first (runs enough times for both).
		for range 20 {
			pkts := make(chan icmpx.Packet, 1)
			p := &tcpProber{sync: func(context.Context) error {
				if c.packet {
					pkts <- router
				}
				return c.err
			}}
			start := time.Now()
			pk, got, timedOut := p.settle(context.Background(), context.Background(), pkts, start)
			if got != c.got || (got && pk != router) || timedOut != c.timedOut {
				t.Fatalf("%s: settle = %+v, %v, timed out %v; want a packet: %v, timed out %v", c.name, pk, got, timedOut, c.got, c.timedOut)
			}
			if took := time.Since(start); c.err == unsupported && !c.got && took < icmpGrace {
				t.Fatalf("%s: gave up after %v, before the %v grace", c.name, took, icmpGrace)
			}
			if c.err == unsupported && !c.got {
				break // one wait of the grace is enough
			}
		}
	}
}

// TestTCPSettleSkipsTimeouts: a dial that ran out of time or was cancelled
// is told from a connect error however Go reports it, also as the "i/o
// timeout" of the socket's own deadline (os.ErrDeadlineExceeded), which
// connect returns when the poller's timer fires before the context's: no
// ICMP packet ended such a connect, and the probe does not Sync.
func TestTCPSettleSkipsTimeouts(t *testing.T) {
	op := func(err error) error { return &net.OpError{Op: "dial", Net: "tcp", Err: err} }
	for _, c := range []struct {
		err  error
		want bool
	}{
		{op(os.ErrDeadlineExceeded), true},
		{op(context.DeadlineExceeded), true},
		{op(context.Canceled), true},
		{op(os.NewSyscallError("connect", syscall.ECONNREFUSED)), false},
		{op(os.NewSyscallError("connect", syscall.EHOSTUNREACH)), false},
	} {
		if got := endedByItsContext(c.err); got != c.want {
			t.Errorf("endedByItsContext(%v) = %v, want %v", c.err, got, c.want)
		}
	}
	// What a dial past its context's deadline returns here.
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	var d net.Dialer
	if _, err := d.DialContext(ctx, "tcp", "127.0.0.1:9"); !endedByItsContext(err) {
		t.Errorf("a dial past its deadline = %v, not counted as its context's end", err)
	}
}
