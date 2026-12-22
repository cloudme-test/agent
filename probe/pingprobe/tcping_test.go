package pingprobe

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"runtime"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"go.cloud.me/test-agent/netguard"
	"go.cloud.me/test-agent/netguard/netguardtest"
	"go.cloud.me/test-agent/probe/core"
	"go.cloud.me/test-agent/proto"
)

// acceptAll listens on 127.0.0.1 and closes every connection it accepts.
func acceptAll(t *testing.T) int {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	return l.Addr().(*net.TCPAddr).Port
}

func freePort(t *testing.T) int {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	return port
}

func TestTCPingOpenPort(t *testing.T) {
	port := acceptAll(t)
	res, err := TCPing(context.Background(), loEnv(t), proto.TCPingParams{Host: "127.0.0.1", Port: port, Count: 3, TimeoutMs: 1000})
	if err != nil {
		t.Fatal(err)
	}
	if res.Stats.Received != 3 || res.ResolvedIP != "127.0.0.1" || len(res.Stats.RTTs) != 3 {
		t.Fatalf("result = %+v", res)
	}
	valid(t, "result-tcping.json", res)
}

// The tests of a run ended mid-way (a cancel, a deadline, a block) run in a
// synctest bubble. Its clock moves only when every goroutine in the bubble is
// durably blocked (on a timer or one of its channels); a goroutine waiting on
// the network is not, so the clock stands still while a real loopback connect
// is in flight. Probes then go out, and runs end, at exact times on that
// clock whatever the load of the host. On the real clock these tests relied
// on margins (an accept or a cancel arriving within the interval, a connect
// within 20 ms) that a busy CI host overran. What is left on the real clock is
// each connect's own timeout (1 s or more for a loopback handshake), which the
// poller sets from the bubble's time.
//
// The test server (acceptAll) is always started outside the bubble: its
// Accept goroutine waits on the network, so inside a bubble it would never be
// durably blocked, the bubble's clock would never move again, and the test
// would hang until go test's -timeout instead of failing (the same holds for
// the listener of agent/probe's TestBlockedMidRunKeepsPartialData).

// countingGuard counts the checks of inner. When delay is set, each check
// takes that long on the bubble's clock (synctest only), so the agent's own
// time for a connect is at least delay and contains the kernel's round trip
// of the connect, which takes real time only: TCPing then records it.
type countingGuard struct {
	inner netguard.Checker
	delay time.Duration
	calls atomic.Int32
}

func (g *countingGuard) Check(ip netip.Addr) error {
	g.calls.Add(1)
	if g.delay > 0 {
		time.Sleep(g.delay)
	}
	return g.inner.Check(ip)
}

// TestTCPingCancelCountsOnlyProbesSent: a TCPing task cancelled after its 2nd
// connect and before its 3rd reports two probes sent, not Count, and the
// kernel round trips (tcp_rtt_us, one per probe sent) stay as many as the
// RTTs: the center only reports the kernel's times for a list that lines up
// with Stats.RTTs.
func TestTCPingCancelCountsOnlyProbesSent(t *testing.T) {
	port := acceptAll(t)
	synctest.Test(t, func(t *testing.T) {
		g := &countingGuard{inner: netguardtest.Loopback(t, lo), delay: time.Second}
		env := loEnv(t)
		env.Guard, env.Interval = g, 10*time.Second
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		// On the bubble's clock Resolve's check ends at 1 s, so probe n goes
		// out at 1 s + (n-1)·10 s and its connect at 1 s after that. The
		// cancel at 15 s comes after probe 2 connected (12 s) and before
		// probe 3 is due (21 s).
		go func() {
			time.Sleep(15 * time.Second)
			cancel()
		}()
		res, err := TCPing(ctx, env, proto.TCPingParams{Host: "127.0.0.1", Port: port, Count: 5, TimeoutMs: proto.MaxTCPingTimeoutMs})
		if !errors.Is(err, context.Canceled) || res == nil {
			t.Fatalf("cancelled run: %+v, %v", res, err)
		}
		if s := res.Stats; s.Sent != 2 || len(s.RTTs) != 2 || s.Received != 2 || g.calls.Load() != 3 {
			t.Fatalf("stats %+v after %d guard checks, want 2 probes sent and answered, and 3 checks (Resolve, 2 connects)", s, g.calls.Load())
		}
		// On Linux the kernel's round trips are there (TCP_INFO,
		// TestTCPingKernelRTT), so the check below cannot pass for want of them.
		if (res.TCPRTTMicros != nil || runtime.GOOS == "linux") && len(res.TCPRTTMicros) != len(res.Stats.RTTs) {
			t.Fatalf("tcp_rtt_us %v next to %d RTTs: the lists must line up", res.TCPRTTMicros, len(res.Stats.RTTs))
		}
		valid(t, "result-tcping.json", res)
	})
}

// TestTCPingStream: 60 connects one interval apart, every one answered. In
// the bubble the interval is 1 s on its clock (no real time), so each real
// connect has 1 s (timeout_ms, the stream's maximum, and the interval cap the
// timeout per connect); on the real clock the test used 20 ms, which a busy
// host overran (a lost sample).
func TestTCPingStream(t *testing.T) {
	port := acceptAll(t)
	synctest.Test(t, func(t *testing.T) {
		g := &countingGuard{inner: netguardtest.Loopback(t, lo)}
		env := loEnv(t)
		env.Guard, env.Interval = g, time.Second
		var emitted []proto.Sample
		res, err := TCPingStream(context.Background(), env, proto.TCPingStreamParams{Host: "127.0.0.1", Port: port, DurationSec: 60, TimeoutMs: 1000},
			func(s proto.Sample) { emitted = append(emitted, s) })
		if err != nil || res == nil || len(emitted) != 60 || len(res.Samples) != 60 || res.Stats.Sent != 60 || res.Stats.Received != 60 || res.Stats.RTTs != nil {
			t.Fatalf("stream: %d emitted, %+v, %v", len(emitted), res, err)
		}
		for i, s := range res.Samples {
			if s != emitted[i] || s.Seq != i+1 || s.OffsetMs != core.Ms(time.Duration(i)*time.Second) || s.RTTMs == core.Lost {
				t.Fatalf("sample %d = %+v (emitted %+v), want seq %d at %d s, answered", i+1, s, emitted[i], i+1, i)
			}
		}
		if n := g.calls.Load(); n != 61 {
			t.Fatalf("the guard was asked %d times, want 61 (Resolve and 60 connects)", n)
		}
		valid(t, "result-stream.json", res)
	})
}

func TestTCPingRefused(t *testing.T) {
	port := freePort(t)
	res, err := TCPing(context.Background(), loEnv(t), proto.TCPingParams{Host: "127.0.0.1", Port: port, Count: 2, TimeoutMs: 1000})
	var f *core.Failure
	if !errors.As(err, &f) || f.Code != proto.CodeConnectRefused || f.Status != proto.StatusFailed {
		t.Fatalf("err = %v, want failed/connect_refused", err)
	}
	if res == nil || res.Stats.Received != 0 || res.Stats.LossPct != 100 {
		t.Fatalf("partial result = %+v", res)
	}
}

type failResolver struct{}

func (failResolver) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	return nil, &net.DNSError{Err: "no such host", IsNotFound: true}
}

func TestTCPingStreamFailureStillHasResult(t *testing.T) {
	env := realEnv(t)
	env.Resolver = failResolver{}
	res, err := TCPingStream(context.Background(), env, proto.TCPingStreamParams{Host: "gone.example.com", Port: 80, DurationSec: 60, TimeoutMs: 1000}, func(proto.Sample) {})
	if err == nil || res == nil || res.Samples == nil {
		t.Fatalf("tcping stream: %+v, %v", res, err)
	}
	valid(t, "result-stream.json", res)
}

func TestTCPingBlockedTargetsSendNothing(t *testing.T) {
	for _, host := range []string{"127.0.0.1", "10.0.0.1", "169.254.169.254", "::ffff:127.0.0.1", "0.0.0.0", "::", "2130706433"} {
		if _, err := TCPing(context.Background(), realEnv(t), proto.TCPingParams{Host: host, Port: 80, Count: 1, TimeoutMs: 1000}); !netguard.IsBlocked(err) {
			t.Errorf("tcping %s: %v, want blocked", host, err)
		}
	}
}

// TestClampToDeadline runs in a synctest bubble, where time.Now stands still
// between setting a deadline and reading it back, so every result is exact.
// On the real clock the 6 s case allowed 300 ms between the two, which a busy
// host overran.
func TestClampToDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		if got := clampToDeadline(context.Background(), 10*time.Second); got != 10*time.Second {
			t.Fatalf("no deadline: %v, want 10s unchanged", got)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		if got := clampToDeadline(ctx, 10*time.Second); got != 5800*time.Millisecond {
			t.Fatalf("10s timeout, 6s left: %v, want 5.8s (200 ms before the deadline)", got)
		}
		if got := clampToDeadline(ctx, time.Second); got != time.Second {
			t.Fatalf("1s timeout, 6s left: %v, want 1s unchanged", got)
		}
		short, cancel2 := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel2()
		if got := clampToDeadline(short, 10*time.Second); got != time.Millisecond {
			t.Fatalf("deadline within 200 ms: %v, want the 1 ms floor", got)
		}
		// The clamp follows the clock: 5 s later, 1 s is left.
		time.Sleep(5 * time.Second)
		if got := clampToDeadline(ctx, 10*time.Second); got != 800*time.Millisecond {
			t.Fatalf("10s timeout, 1s left: %v, want 800ms", got)
		}
	})
}

// tripGuard allows 127.0.0.1 until trip is called and refuses every address
// afterwards, like a guard whose background refresh of the local networks
// failed: Resolve's check passes, the dialer's re-check on a later connect
// does not. calls counts every check, let through or refused.
type tripGuard struct {
	inner   netguard.Checker
	tripped atomic.Bool
	calls   atomic.Int32
}

func newTripGuard(t *testing.T) *tripGuard { return &tripGuard{inner: netguardtest.Loopback(t, lo)} }

func (g *tripGuard) trip() { g.tripped.Store(true) }

func (g *tripGuard) Check(ip netip.Addr) error {
	g.calls.Add(1)
	if g.tripped.Load() {
		return &netguard.BlockedError{IP: ip, Reason: netguard.ReasonLocalUnknown}
	}
	return g.inner.Check(ip)
}

// wantBlockedPolicy fails the test unless err is what the executor turns into
// failed/blocked_by_policy, and not into a cancellation of the task.
func wantBlockedPolicy(t *testing.T, err error) {
	t.Helper()
	if !netguard.IsBlocked(err) {
		t.Fatalf("err = %v, want a netguard block", err)
	}
	if errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v: our own stop must not look like a cancelled task", err)
	}
	if st, code := core.Classify(context.Background(), err, proto.CodeConnectFailed); st != proto.StatusFailed || code != proto.CodeBlockedByPolicy {
		t.Fatalf("classified as %s/%s, want failed/blocked_by_policy", st, code)
	}
}

// TestTCPingBlockedMidRunIsNotLoss: the guard flips between probe 1 and
// probe 2 of 3. Probe 2's connect is refused, which ends the run: the result
// keeps probe 1's answer, the blocked probe 2 is the lost one, and probe 3 is
// never sent. In the bubble the flip comes at 50 ms, between probe 1 (0 ms)
// and probe 2 (100 ms); on the real clock the test server's accept flipped it,
// and an accept late by an interval let more probes connect.
func TestTCPingBlockedMidRunIsNotLoss(t *testing.T) {
	port := acceptAll(t)
	synctest.Test(t, func(t *testing.T) {
		g := newTripGuard(t)
		env := loEnv(t)
		env.Guard, env.Interval = g, 100*time.Millisecond
		go func() {
			time.Sleep(50 * time.Millisecond)
			g.trip()
		}()
		res, err := TCPing(context.Background(), env, proto.TCPingParams{Host: "127.0.0.1", Port: port, Count: 3, TimeoutMs: proto.MaxTCPingTimeoutMs})
		wantBlockedPolicy(t, err)
		if res == nil {
			t.Fatal("no result")
		}
		if s := res.Stats; s.Sent != 2 || len(s.RTTs) != 2 || s.Received != 1 || s.RTTs[0] == core.Lost || s.RTTs[1] != core.Lost || g.calls.Load() != 3 {
			t.Fatalf("stats %+v after %d guard checks, want rtts [x %v] and 3 checks (Resolve, 2 connects)", s, g.calls.Load(), core.Lost)
		}
		valid(t, "result-tcping.json", res)
	})
}

// TestTCPingConnectTimeoutIsLost: a connect not done within timeout_ms is a
// lost probe, and a run in which every connect timed out fails with
// timeout/connect_timeout. timeout_ms is 100 and each guard check takes 200 ms
// of the bubble's clock inside the dialer's Control, so the connect's context
// expires before connect(2). The net package still calls connect(2), so a
// real SYN goes to the test server, and then returns a timeout: the expired
// context decides the result, whether or not the handshake completes, and
// whatever the real time. (On the real clock no test could make a connect
// time out reliably without a host that drops SYNs.)
func TestTCPingConnectTimeoutIsLost(t *testing.T) {
	port := acceptAll(t)
	synctest.Test(t, func(t *testing.T) {
		g := &countingGuard{inner: netguardtest.Loopback(t, lo), delay: 200 * time.Millisecond}
		env := loEnv(t)
		env.Guard, env.Interval = g, time.Second
		ctx := context.Background()
		res, err := TCPing(ctx, env, proto.TCPingParams{Host: "127.0.0.1", Port: port, Count: 3, TimeoutMs: 100})
		if res == nil {
			t.Fatalf("no result: %v", err)
		}
		if s := res.Stats; s.Sent != 3 || len(s.RTTs) != 3 || s.Received != 0 || s.RTTs[0] != core.Lost || s.RTTs[1] != core.Lost || s.RTTs[2] != core.Lost {
			t.Fatalf("stats %+v, want 3 probes sent, all lost", s)
		}
		if st, code, reason := core.Explain(ctx, err, proto.CodeInternal); st != proto.StatusFailed || code != proto.CodeTimeout || reason != proto.ReasonConnectTimeout {
			t.Fatalf("%v → %s/%s/%q, want failed/timeout/connect_timeout (every connect timed out)", err, st, code, reason)
		}
		if n := g.calls.Load(); n != 4 {
			t.Fatalf("the guard was asked %d times, want 4 (Resolve, 3 connects)", n)
		}
		valid(t, "result-tcping.json", res)
	})
}

// TestTCPingStreamBlockedMidRunStopsEarly: the guard flips when sample 2 is
// emitted; the third connect is refused and ends the stream, which keeps the
// two samples taken. The stream's timeout per connect is the smaller of
// timeout_ms and the interval: on the real clock that was 20 ms, which a busy
// host overran (a lost sample); in the bubble the interval is 1 s on its
// clock, so each real connect has 1 s (timeout_ms, at its maximum).
func TestTCPingStreamBlockedMidRunStopsEarly(t *testing.T) {
	port := acceptAll(t)
	synctest.Test(t, func(t *testing.T) {
		g := newTripGuard(t)
		env := loEnv(t)
		env.Guard, env.Interval = g, time.Second
		var emitted []proto.Sample
		res, err := TCPingStream(context.Background(), env, proto.TCPingStreamParams{Host: "127.0.0.1", Port: port, DurationSec: 60, TimeoutMs: 1000},
			func(s proto.Sample) {
				emitted = append(emitted, s)
				if s.Seq == 2 {
					g.trip()
				}
			})
		wantBlockedPolicy(t, err)
		if res == nil || len(emitted) != 2 || len(res.Samples) != 2 || res.Samples[0] != emitted[0] || res.Samples[1] != emitted[1] ||
			res.Samples[0].Seq != 1 || res.Samples[1].Seq != 2 || res.Stats.Received != 2 {
			t.Fatalf("emitted %v, result %+v: want the 2 samples taken before the block, both answered, then a stop", emitted, res)
		}
		// Resolve, connects 1 and 2, and the refused third: none after it.
		if n := g.calls.Load(); n != 4 {
			t.Fatalf("the guard was asked %d times, want 4: a connect after the block", n)
		}
		valid(t, "result-stream.json", res)
	})
}

// TestTCPingStreamCancelIsStillCancel stays on the real clock with loEnv's
// 20 ms interval: the cancel comes from the emit of sample 3, so the run ends
// after exactly 3 samples whether or not their connects were answered in time,
// and the test asserts nothing about the answers.
func TestTCPingStreamCancelIsStillCancel(t *testing.T) {
	port := acceptAll(t)
	ctx, cancel := context.WithCancel(context.Background())
	res, err := TCPingStream(ctx, loEnv(t), proto.TCPingStreamParams{Host: "127.0.0.1", Port: port, DurationSec: 60, TimeoutMs: 1000},
		func(s proto.Sample) {
			if s.Seq == 3 {
				cancel()
			}
		})
	if !errors.Is(err, context.Canceled) || netguard.IsBlocked(err) || res == nil || len(res.Samples) != 3 {
		t.Fatalf("cancel: %+v, %v", res, err)
	}
}
