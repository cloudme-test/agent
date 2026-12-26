//go:build linux || darwin

package traceprobe

import (
	"context"
	"fmt"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"go.cloud.me/test-agent/netguard/netguardtest"
	"go.cloud.me/test-agent/probe/core"
	"go.cloud.me/test-agent/probe/icmpx"
)

// TestTCPRefusedByRSTIsReached: a genuine RST from the target (no ICMP packet)
// still reaches it, and the RTT is the dial's, not the wait for an ICMP packet:
// with the settle made to take a known extra 100 ms after Sync, the RTT fits in
// the probe's time less those 100 ms, however slow the host (an earlier version
// asked for at most 50 ms, a wall-clock bound a busy host can break).
func TestTCPRefusedByRSTIsReached(t *testing.T) {
	pr, err := newProber("tcp", lo, closedPort(t, "tcp"), netguardtest.Loopback(t, lo))
	if err != nil {
		t.Fatal(err)
	}
	defer pr.close()
	p := pr.(*tcpProber)
	const wait = 100 * time.Millisecond
	p.sync = func(ctx context.Context) error {
		err := p.d.Sync(ctx)
		time.Sleep(wait) // the settle ends at least this long after the dial did
		return err
	}
	start := time.Now()
	r := p.probe(context.Background(), 1, time.Second)
	took := time.Since(start)
	if r.from != lo || !r.reached || r.stop || r.rtt < 0 || r.rtt > core.Ms(took-wait) {
		t.Fatalf("probe = %+v after %v, want the target reached with an RTT within %v (the probe's time less the %v of settling)", r, took, took-wait, wait)
	}
}

// TestTCPProbeRTTStartsAtTheSYN: the RTT of a TCP probe runs from the moment
// the SYN can leave, the end of the dialer's Control hook, not from before
// the socket was prepared: a probe whose local port is still claimed by an
// earlier one waits there (until that probe has settled), and that wait is no
// network time. So the RTT fits between the end of that wait and the probe's
// return, however late the scheduler runs the dial on a busy host (an earlier
// version of the test asked for under 40 ms, and a loopback handshake took
// 613 ms on a loaded CI host); one counted from before the wait holds its
// 80 ms too.
func TestTCPProbeRTTStartsAtTheSYN(t *testing.T) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	pr, err := newProber("tcp", lo, l.Addr().(*net.TCPAddr).Port, netguardtest.Loopback(t, lo))
	if err != nil {
		t.Fatal(err)
	}
	defer pr.close()
	p := pr.(*tcpProber)
	const setup = 80 * time.Millisecond
	var setupDone time.Time // read after the probe: the hook runs before the dial it ends reports
	p.afterRegister = func(int) {
		time.Sleep(setup) // stands for the wait in claim
		setupDone = time.Now()
	}
	r := p.probe(context.Background(), 64, time.Second)
	span := time.Since(setupDone)
	if !r.reached || r.rtt < 0 || r.rtt > core.Ms(span) {
		t.Fatalf("probe = %+v, want an RTT within the %v from the end of the %v of setup to the probe's return", r, span, setup)
	}
}

// TestTCPSettleFallsBackToTheGrace: where the Demux cannot tell whether it
// has handed on what the kernel queued (icmpx.ErrSyncUnsupported: a ping
// socket), a TCP probe whose connect was refused waits icmpGrace
// for an ICMP packet, as before v1.5, and only then takes the refusal for the
// target's RST. With Sync it asks once and needs no grace.
func TestTCPSettleFallsBackToTheGrace(t *testing.T) {
	pr, err := newProber("tcp", lo, closedPort(t, "tcp"), netguardtest.Loopback(t, lo))
	if err != nil {
		t.Fatal(err)
	}
	defer pr.close()
	p := pr.(*tcpProber)
	var calls atomic.Int32
	p.sync = func(context.Context) error {
		calls.Add(1)
		return fmt.Errorf("test: %w", icmpx.ErrSyncUnsupported)
	}
	start := time.Now()
	r := p.probe(context.Background(), 1, time.Second)
	// The grace starts after the dial ended, so the RTT, the dial's, fits in the
	// probe's time less the grace whatever the scheduler does.
	if took := time.Since(start); r.from != lo || !r.reached || r.stop || took < icmpGrace || r.rtt < 0 ||
		r.rtt > core.Ms(took-icmpGrace) || calls.Load() != 1 {
		t.Fatalf("probe = %+v after %v (%d Syncs), want the target reached after the %v grace, its RTT without it", r, took, calls.Load(), icmpGrace)
	}
	calls.Store(0)
	p.sync = func(ctx context.Context) error {
		calls.Add(1)
		return p.d.Sync(ctx)
	}
	start = time.Now()
	r = p.probe(context.Background(), 1, time.Second)
	if took := time.Since(start); r.from != lo || !r.reached || r.stop || r.rtt < 0 || r.rtt > core.Ms(took) || calls.Load() != 1 {
		t.Fatalf("probe with Sync = %+v after %v (%d Syncs), want the target reached after one Sync", r, took, calls.Load())
	}
}

// TestTCPProbeDoesNotWaitForAHeldPort: a TCP probe whose kernel-chosen local
// port an earlier probe still holds (that probe is settling, which may last
// until its own deadline) dials again for another port at once, and reaches
// the target in its own time. Before, it waited for the earlier probe in the
// Control hook: here, held past its timeout, it was lost.
func TestTCPProbeDoesNotWaitForAHeldPort(t *testing.T) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	pr, err := newProber("tcp", lo, l.Addr().(*net.TCPAddr).Port, netguardtest.Loopback(t, lo))
	if err != nil {
		t.Fatal(err)
	}
	defer pr.close()
	p := pr.(*tcpProber)
	const timeout = 3 * time.Second // the probe's own time; the earlier probe holds the port twice as long
	var held atomic.Int32
	p.beforeClaim = func(lport int) {
		if held.CompareAndSwap(0, int32(lport)) {
			p.claim(lport) // an earlier probe still settling holds the first port the kernel gives
			time.AfterFunc(2*timeout, func() { p.release(lport) })
		}
	}
	r := p.probe(context.Background(), 64, timeout)
	if !r.reached || r.from != lo || r.rtt < 0 || held.Load() == 0 {
		t.Fatalf("probe = %+v (held port %d), want the target reached on another port", r, held.Load())
	}
}

// rstProber is a TCP prober for a closed loopback port: every SYN gets the
// target's RST.
func rstProber(t *testing.T) *tcpProber {
	pr, err := newProber("tcp", lo, closedPort(t, "tcp"), netguardtest.Loopback(t, lo))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pr.close)
	return pr.(*tcpProber)
}
