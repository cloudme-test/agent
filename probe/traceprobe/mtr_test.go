package traceprobe

import (
	"context"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.cloud.me/test-agent/netguard"
	"go.cloud.me/test-agent/netguard/netguardtest"
	"go.cloud.me/test-agent/probe/core"
	"go.cloud.me/test-agent/proto"
)

func TestHopStatSnapshot(t *testing.T) {
	var s hopStat
	for _, r := range []reply{{rtt: 10, from: lo}, lost(), {rtt: 20, from: lo}, {rtt: 30, from: lo}} {
		s.add(r)
	}
	h := s.snapshot(4)
	if h.TTL != 4 || h.IP != "127.0.0.1" || h.Sent != 4 || h.Lost != 1 || h.LossPct != 25 ||
		h.LastMs != 30 || h.AvgMs != 20 || h.BestMs != 10 || h.WorstMs != 30 || h.StDevMs != 8.165 {
		t.Fatalf("snapshot = %+v", h)
	}
	// Jitter: consecutive answered RTTs 10→20→30, mean |diff| = 10.
	if h.JitterMs != 10 {
		t.Fatalf("jitter = %v, want 10", h.JitterMs)
	}
	var one hopStat
	one.add(reply{rtt: 7, from: lo})
	if h := one.snapshot(1); h.JitterMs != 0 {
		t.Fatalf("one answer: jitter = %v, want 0", h.JitterMs)
	}
	var none hopStat
	none.add(lost())
	if h := none.snapshot(1); h.IP != "" || h.LossPct != 100 || h.AvgMs != core.Lost || h.BestMs != core.Lost ||
		h.StDevMs != core.Lost || h.LastMs != core.Lost || h.JitterMs != core.Lost {
		t.Fatalf("all lost = %+v", h)
	}
}

// TestMTRLoopback: MTR runs to the end on the loopback, every round answered.
// It does not time anything: a probe waits its own timeout, 1 s as in the
// other tests (before v1.5 loEnv's 50 ms round made it 50 ms, which a host
// that stalls for most of a second under load breaks now and then).
func TestMTRLoopback(t *testing.T) {
	var rounds []proto.MTRRound
	env := loEnv(t)
	env.ProbeTimeout, env.RoundInterval = time.Second, time.Second // a probe waits min of the two
	res, err := MTR(context.Background(), env, proto.MTRParams{Host: "127.0.0.1", Protocol: "icmp", MaxHops: 30, Rounds: 3},
		func(r proto.MTRRound) { rounds = append(rounds, r) })
	if err != nil {
		t.Fatal(err)
	}
	if res.Rounds != 3 || len(rounds) != 3 || len(res.Hops) != 1 {
		t.Fatalf("mtr = %+v, rounds %d", res, len(rounds))
	}
	h := res.Hops[0]
	if h.IP != "127.0.0.1" || h.Sent != 3 || h.Lost != 0 || h.BestMs < 0 || h.WorstMs < h.BestMs {
		t.Fatalf("hop = %+v", h)
	}
	for i, r := range rounds {
		if r.Round != i+1 || r.Hops[0].Sent != i+1 {
			t.Fatalf("round %d = %+v", i, r)
		}
		valid(t, "progress-mtr.json", r)
	}
	valid(t, "result-mtr.json", res)
}

func TestMTRBlocked(t *testing.T) {
	real := Env{Guard: netguardtest.Guard(t, netguard.LocalNets{}), Resolver: net.DefaultResolver}
	for _, h := range []string{"127.0.0.1", "10.0.0.1", "169.254.169.254", "::ffff:10.0.0.1", "0x7f.1"} {
		if _, err := MTR(context.Background(), real, proto.MTRParams{Host: h, Protocol: "udp", Port: 33434, MaxHops: 30, Rounds: 1}, func(proto.MTRRound) {}); !netguard.IsBlocked(err) {
			t.Errorf("mtr %s: %v, want blocked", h, err)
		}
	}
}

// TestMTRDialerRecheckBlocks: UDP and TCP probes dial through the guard on
// every probe; when that re-check refuses, MTR ends at once with the
// *BlockedError (failed/blocked_by_policy) instead of running its remaining
// rounds on a row of lost probes: it waits for no next round (waitUntil;
// before v1.5 the test asked for under 1 s). Nothing was measured, so Hops is
// [] and no round was emitted.
func TestMTRDialerRecheckBlocks(t *testing.T) {
	open, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer open.Close()
	var waits atomic.Int32
	restore := waitUntil
	t.Cleanup(func() { waitUntil = restore }) // a package variable: this test must not run in parallel
	waitUntil = func(ctx context.Context, until time.Time) bool {
		waits.Add(1)
		return sleepUntil(ctx, until)
	}
	for _, c := range []struct {
		proto string
		port  int
	}{
		{"udp", closedPort(t, "udp")},
		{"tcp", open.Addr().(*net.TCPAddr).Port},
	} {
		waits.Store(0)
		env := loEnv(t)
		env.RoundInterval = 2 * time.Second // a run that goes on after the block would wait for its next round
		env.ProbeTimeout = time.Second
		env.Guard = newAfterN(env.Guard, 1) // the one check of Resolve
		var emitted []proto.MTRRound
		res, err := MTR(context.Background(), env, proto.MTRParams{Host: "127.0.0.1", Protocol: c.proto, Port: c.port, MaxHops: 30, Rounds: 3},
			func(r proto.MTRRound) { emitted = append(emitted, r) })
		if !netguard.IsBlocked(err) {
			t.Fatalf("%s: err = %v, want a blocked error", c.proto, err)
		}
		if status, code := core.Classify(context.Background(), err, proto.CodeInternal); status != proto.StatusFailed || code != proto.CodeBlockedByPolicy {
			t.Errorf("%s: classified as %s/%s, want failed/blocked_by_policy", c.proto, status, code)
		}
		if res == nil || res.Hops == nil || len(res.Hops) != 0 || res.Rounds != 0 || len(emitted) != 0 {
			t.Errorf("%s: result %+v, emitted %d, want Hops [] and nothing emitted", c.proto, res, len(emitted))
		}
		if n := waits.Load(); n != 0 {
			t.Errorf("%s: MTR waited for %d more rounds; the block must end the run at once", c.proto, n)
		}
		valid(t, "result-mtr.json", res)
	}
}

// perRound wraps fn so that it also learns which probe of its TTL this is.
// A TTL that is probed in every round gets the round number as nth.
func perRound(fn func(ttl, nth int) reply) func(context.Context, int) reply {
	var mu sync.Mutex
	n := map[int]int{}
	return func(_ context.Context, ttl int) reply {
		mu.Lock()
		n[ttl]++
		nth := n[ttl]
		mu.Unlock()
		return fn(ttl, nth)
	}
}

var fakeMTRParams = proto.MTRParams{Host: "192.0.2.99", Protocol: "icmp", MaxHops: 30, Rounds: 4}

func runFakeMTR(ctx context.Context, p proto.MTRParams, fn func(ctx context.Context, ttl int) reply) (*proto.MTRResult, []proto.MTRRound, error) {
	var rounds []proto.MTRRound
	res, err := mtrVia(ctx, Env{ProbeTimeout: time.Second, RoundInterval: 10 * time.Millisecond}, fakeProber{fn}, netip.MustParseAddr("192.0.2.99"), p,
		func(r proto.MTRRound) { rounds = append(rounds, r) })
	return res, rounds, err
}

// TestMTRPathEndsAtTheDestination: the first round probes every TTL at once;
// from then on only the hops up to the one where the destination answered (or
// a router reported it unreachable) are probed.
func TestMTRPathEndsAtTheDestination(t *testing.T) {
	for _, end := range []string{"reached", "stop"} {
		var mu sync.Mutex
		highest := map[int]int{} // nth probe → highest TTL it was sent to
		res, rounds, err := runFakeMTR(context.Background(), fakeMTRParams, perRound(func(ttl, nth int) reply {
			mu.Lock()
			highest[nth] = max(highest[nth], ttl)
			mu.Unlock()
			r := fakeHop(ttl)
			if ttl >= 5 {
				r.reached, r.stop = end == "reached", end == "stop"
			}
			return r
		}))
		if err != nil || res.Rounds != 4 || len(rounds) != 4 || len(res.Hops) != 5 {
			t.Fatalf("%s: result %+v, %d rounds emitted, err %v; want 5 hops after 4 rounds", end, res, len(rounds), err)
		}
		if highest[1] != 30 || highest[2] != 5 || highest[3] != 5 || highest[4] != 5 {
			t.Errorf("%s: highest TTL probed per round = %v, want 30 then 5, 5, 5", end, highest)
		}
		for i, h := range res.Hops {
			if h.TTL != i+1 || h.IP != fakeHop(i+1).from.String() || h.Sent != 4 || h.Lost != 0 {
				t.Errorf("%s: hop %d = %+v", end, i+1, h)
			}
		}
		for i, r := range rounds {
			if r.Round != i+1 || len(r.Hops) != 5 || r.Hops[4].Sent != i+1 {
				t.Errorf("%s: emitted round %d = %+v", end, i, r)
			}
			valid(t, "progress-mtr.json", r)
		}
		valid(t, "result-mtr.json", res)
	}
}

// TestMTRTransientUnreachableDoesNotCutThePath: a router that reports the
// destination unreachable in one round only (a rate limit, a route that
// flapped) ends that round at its hop, but later rounds probe the whole path
// again and find the destination behind it. Only a destination that answered
// shortens the path for good.
func TestMTRTransientUnreachableDoesNotCutThePath(t *testing.T) {
	res, _, err := runFakeMTR(context.Background(), fakeMTRParams, perRound(func(ttl, nth int) reply {
		r := fakeHop(ttl)
		r.stop = ttl == 3 && nth == 1
		r.reached = ttl == 6
		return r
	}))
	if err != nil || len(res.Hops) != 6 {
		t.Fatalf("result %+v, err %v; want 6 hops, the destination at TTL 6", res, err)
	}
	if h := res.Hops[5]; h.IP != fakeHop(6).from.String() || h.Sent < 2 {
		t.Errorf("destination hop = %+v", h)
	}
	valid(t, "result-mtr.json", res)
}

// TestMTRKeepsThePathOnceReached: once the destination answered, a router's
// unreachable in a later round — the last one included — ends that round but
// does not cut the reported path short of the destination.
func TestMTRKeepsThePathOnceReached(t *testing.T) {
	var emitted []proto.MTRRound
	res, err := mtrVia(context.Background(), Env{ProbeTimeout: time.Second, RoundInterval: 10 * time.Millisecond},
		fakeProber{perRound(func(ttl, nth int) reply {
			r := fakeHop(ttl)
			r.stop = ttl == 3 && nth == fakeMTRParams.Rounds
			r.reached = ttl == 6
			return r
		})}, netip.MustParseAddr("192.0.2.99"), fakeMTRParams, func(r proto.MTRRound) { emitted = append(emitted, r) })
	if err != nil || len(res.Hops) != 6 || len(emitted) != fakeMTRParams.Rounds || len(emitted[len(emitted)-1].Hops) != 6 {
		t.Fatalf("result %+v, err %v; want the 6 hops up to the destination after the last round", res, err)
	}
	if h := res.Hops[5]; h.IP != fakeHop(6).from.String() || h.Sent != fakeMTRParams.Rounds-1 {
		t.Errorf("destination hop = %+v", h)
	}
	valid(t, "result-mtr.json", res)
}

// TestMTRDropsTrailingSilentHops: when the destination never answers, the
// hops after the last one that answered are not listed; a silent hop in the
// middle stays, with every time -1. If nothing at all answers, there is no
// "last answered" hop to cut after, and every TTL up to MaxHops is listed.
func TestMTRDropsTrailingSilentHops(t *testing.T) {
	res, _, err := runFakeMTR(context.Background(), fakeMTRParams, func(_ context.Context, ttl int) reply {
		if ttl == 1 || ttl == 3 {
			return fakeHop(ttl)
		}
		return lost()
	})
	if err != nil || len(res.Hops) != 3 {
		t.Fatalf("result %+v, err %v; want hops 1..3", res, err)
	}
	if h := res.Hops[1]; h.TTL != 2 || h.IP != "" || h.Sent != 4 || h.Lost != 4 || h.LossPct != 100 || h.LastMs != core.Lost ||
		h.AvgMs != core.Lost || h.BestMs != core.Lost || h.WorstMs != core.Lost || h.StDevMs != core.Lost || h.JitterMs != core.Lost {
		t.Errorf("silent hop = %+v", h)
	}
	valid(t, "result-mtr.json", res)

	p := fakeMTRParams
	p.MaxHops = 5
	res, _, err = runFakeMTR(context.Background(), p, func(context.Context, int) reply { return lost() })
	if err != nil || len(res.Hops) != 5 || res.Rounds != 4 {
		t.Fatalf("nothing answers: result %+v, err %v; want 5 silent hops", res, err)
	}
	valid(t, "result-mtr.json", res)
}

// TestMTRBlockedKeepsRoundsSoFar: a probe whose connection the guard refuses
// ends the run at once. The rounds before it are kept (and were emitted); the
// round with the refused probe was not completed, so it is not added to the
// statistics, and no further round starts.
func TestMTRBlockedKeepsRoundsSoFar(t *testing.T) {
	blocked := &netguard.BlockedError{IP: netip.MustParseAddr("192.0.2.99"), Reason: netguard.ReasonBlocklist}
	var third atomic.Bool
	res, rounds, err := runFakeMTR(context.Background(), fakeMTRParams, perRound(func(ttl, nth int) reply {
		switch {
		case nth >= 3:
			third.Store(true)
		case nth == 2 && ttl == 2:
			return reply{rtt: core.Lost, err: blocked}
		}
		r := fakeHop(ttl)
		r.reached = ttl >= 3
		return r
	}))
	if !netguard.IsBlocked(err) {
		t.Fatalf("err = %v, want blocked", err)
	}
	if status, code := core.Classify(context.Background(), err, proto.CodeInternal); status != proto.StatusFailed || code != proto.CodeBlockedByPolicy {
		t.Errorf("classified as %s/%s, want failed/blocked_by_policy", status, code)
	}
	if res == nil || res.Rounds != 1 || len(rounds) != 1 || len(res.Hops) != 3 {
		t.Fatalf("result %+v, %d rounds emitted; want the first round only", res, len(rounds))
	}
	for _, h := range res.Hops {
		if h.Sent != 1 {
			t.Errorf("hop %+v: the refused round must not count", h)
		}
	}
	if third.Load() {
		t.Error("a round was started after the block")
	}
	valid(t, "result-mtr.json", res)

	// Blocked in the very first round: nothing was measured.
	res, rounds, err = runFakeMTR(context.Background(), fakeMTRParams, func(_ context.Context, ttl int) reply {
		if ttl == 2 {
			return reply{rtt: core.Lost, err: blocked}
		}
		return fakeHop(ttl)
	})
	if !netguard.IsBlocked(err) || res == nil || res.Hops == nil || len(res.Hops) != 0 || res.Rounds != 0 || len(rounds) != 0 {
		t.Fatalf("blocked first round: result %+v, %d rounds emitted, err %v; want Hops [] and no round", res, len(rounds), err)
	}
	valid(t, "result-mtr.json", res)
}

// TestMTRCancelledKeepsRoundsSoFar: cancellation ends the run between rounds;
// the rounds done are returned with the context's error, Hops never nil.
func TestMTRCancelledKeepsRoundsSoFar(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var rounds []proto.MTRRound
	res, err := mtrVia(ctx, Env{ProbeTimeout: time.Second, RoundInterval: 10 * time.Millisecond}, fakeProber{fakeHop2}, netip.MustParseAddr("192.0.2.99"), fakeMTRParams,
		func(r proto.MTRRound) {
			rounds = append(rounds, r)
			if r.Round == 2 {
				cancel()
			}
		})
	if err != context.Canceled || res == nil || res.Rounds != 2 || len(rounds) != 2 || len(res.Hops) != 2 {
		t.Fatalf("result %+v, %d rounds emitted, err %v; want 2 rounds and context.Canceled", res, len(rounds), err)
	}
	valid(t, "result-mtr.json", res)

	// Cancelled before the first round: nothing measured, Hops is [].
	res, rounds2, err := runFakeMTR(ctx, fakeMTRParams, fakeHop2)
	if err != context.Canceled || res == nil || res.Hops == nil || len(res.Hops) != 0 || res.Rounds != 0 || len(rounds2) != 0 {
		t.Fatalf("cancelled first: result %+v, %d rounds emitted, err %v", res, len(rounds2), err)
	}
	valid(t, "result-mtr.json", res)
}

// fakeHop2 answers TTL 1 as a router and TTL 2 as the destination.
func fakeHop2(_ context.Context, ttl int) reply {
	r := fakeHop(ttl)
	r.reached = ttl >= 2
	return r
}

// TestMTRRoundsKeepTheirSchedule: round n starts RoundInterval after round
// n-1 started, not after it ended: MTR waits for start + (n-1) × interval,
// whatever a round takes (60 ms here, with a 100 ms interval), and no round
// starts before its time. It looks at the times MTR waits for, not at how
// soon a busy host runs the rounds (before v1.5 it asked round 4 to start
// within 420 ms of round 1, and a loaded CI host took 1.3 s).
func TestMTRRoundsKeepTheirSchedule(t *testing.T) {
	var starts, targets []time.Time
	var mu sync.Mutex
	restore := waitUntil
	t.Cleanup(func() { waitUntil = restore }) // a package variable: this test must not run in parallel
	waitUntil = func(ctx context.Context, until time.Time) bool {
		mu.Lock()
		targets = append(targets, until)
		mu.Unlock()
		return sleepUntil(ctx, until)
	}
	const interval = 100 * time.Millisecond
	p := fakeMTRParams
	p.Rounds = 4
	_, err := mtrVia(context.Background(), Env{ProbeTimeout: time.Second, RoundInterval: interval}, fakeProber{func(_ context.Context, ttl int) reply {
		if ttl == 1 {
			mu.Lock()
			starts = append(starts, time.Now())
			mu.Unlock()
			time.Sleep(60 * time.Millisecond) // a round takes time; the schedule must not drift by it
		}
		return fakeHop2(context.Background(), ttl)
	}}, netip.MustParseAddr("192.0.2.99"), p, func(proto.MTRRound) {})
	if err != nil || len(starts) != 4 || len(targets) != 3 {
		t.Fatalf("starts %v, waits %v, err %v", starts, targets, err)
	}
	// From one start, one interval apart: a schedule counted from each round's
	// end would add the 60 ms of every round. The first is no later than one
	// interval after round 1 started (MTR's start comes before it).
	for i, w := range targets {
		if want := targets[0].Add(time.Duration(i) * interval); !w.Equal(want) {
			t.Errorf("round %d waited for %v after round 2's time, want %v", i+2, w.Sub(targets[0]), want.Sub(targets[0]))
		}
		if starts[i+1].Before(w) {
			t.Errorf("round %d started %v before its time", i+2, w.Sub(starts[i+1]))
		}
	}
	if late := targets[0].Sub(starts[0]); late > interval {
		t.Errorf("round 2 waited for %v after round 1 started, want at most one interval (%v)", late, interval)
	}
}

// TestSleepUntilNeverEarly: sleepUntil returns true no sooner than its time,
// at once for a time past, and false when its context ends first or has
// ended.
func TestSleepUntilNeverEarly(t *testing.T) {
	for _, d := range []time.Duration{-time.Second, 0, 30 * time.Millisecond} {
		until := time.Now().Add(d)
		if !sleepUntil(context.Background(), until) {
			t.Fatalf("sleepUntil(%v from now) = false without a context's end", d)
		}
		if now := time.Now(); now.Before(until) {
			t.Fatalf("sleepUntil(%v from now) returned %v early", d, until.Sub(now))
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(20*time.Millisecond, cancel)
	if sleepUntil(ctx, time.Now().Add(time.Hour)) {
		t.Fatal("sleepUntil returned true when its context ended first")
	}
	if sleepUntil(ctx, time.Now().Add(-time.Second)) {
		t.Fatal("sleepUntil returned true for a past time with its context ended")
	}
}

// timeoutProber records the timeout MTR gives a probe.
type timeoutProber struct{ got chan time.Duration }

func (p timeoutProber) probe(_ context.Context, ttl int, timeout time.Duration) reply {
	select {
	case p.got <- timeout:
	default:
	}
	return fakeHop2(context.Background(), ttl)
}

func (timeoutProber) close() {}

// TestMTRProbeTimeout: a probe waits at most min(ProbeTimeout, RoundInterval),
// so one round never takes longer than the interval.
func TestMTRProbeTimeout(t *testing.T) {
	for _, c := range []struct{ probe, interval, want time.Duration }{
		{time.Second, 40 * time.Millisecond, 40 * time.Millisecond},
		{30 * time.Millisecond, time.Second, 30 * time.Millisecond},
		{0, 0, time.Second}, // both default to 1 s
	} {
		pr := timeoutProber{got: make(chan time.Duration, 1)}
		p := fakeMTRParams
		p.Rounds = 1
		if _, err := mtrVia(context.Background(), Env{ProbeTimeout: c.probe, RoundInterval: c.interval}, pr, netip.MustParseAddr("192.0.2.99"), p, func(proto.MTRRound) {}); err != nil {
			t.Fatal(err)
		}
		if got := <-pr.got; got != c.want {
			t.Errorf("probe %v, interval %v: timeout %v, want %v", c.probe, c.interval, got, c.want)
		}
	}
}

// TestMTRRethrowsProberPanic: a panic inside a probe surfaces on MTR's own
// goroutine (so the executor can turn it into failed/internal) and does not
// crash the process from a helper goroutine.
func TestMTRRethrowsProberPanic(t *testing.T) {
	defer func() {
		if r := recover(); r != "prober boom" {
			t.Fatalf("recovered %v, want the prober's panic", r)
		}
	}()
	runFakeMTR(context.Background(), fakeMTRParams, func(_ context.Context, ttl int) reply {
		if ttl == 2 {
			panic("prober boom")
		}
		return fakeHop(ttl)
	})
	t.Fatal("mtr returned normally")
}
