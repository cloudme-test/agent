package traceprobe

import (
	"context"
	"encoding/json"
	"math/rand/v2"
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
	"go.cloud.me/test-agent/proto/schemacheck"
)

var lo = netip.MustParseAddr("127.0.0.1")

// valid fails the test unless v, marshalled to JSON, matches the protocol
// schema file (proto/schemacheck).
func valid(t *testing.T, schema string, v any) {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if err := schemacheck.ValidateFile(schema, b); err != nil {
		t.Fatalf("%s: %v", schema, err)
	}
}

func loEnv(t *testing.T) Env {
	return Env{Guard: netguardtest.Loopback(t, lo), Resolver: net.DefaultResolver,
		ProbeTimeout: 500 * time.Millisecond, RoundInterval: 50 * time.Millisecond}
}

func TestRunHopsOrderAndStop(t *testing.T) {
	var got []int
	runHops(context.Background(), 30, 8,
		func(ctx context.Context, ttl int) hopResult {
			time.Sleep(time.Duration(rand.IntN(20)) * time.Millisecond) // finish out of order
			return hopResult{hop: proto.TraceHop{TTL: ttl, RTTs: []float64{1}}, reached: ttl == 12}
		},
		func(h hopResult) bool {
			got = append(got, h.hop.TTL)
			return !h.reached
		})
	if len(got) != 12 {
		t.Fatalf("hops = %v, want 1..12", got)
	}
	for i, ttl := range got {
		if ttl != i+1 {
			t.Fatalf("hops out of order: %v", got)
		}
	}
}

// TestRunHopsRethrowsProbePanic: a panic while probing one TTL must not
// crash the agent; runHops raises it on the caller's goroutine.
func TestRunHopsRethrowsProbePanic(t *testing.T) {
	defer func() {
		if r := recover(); r != "probe boom" {
			t.Fatalf("recovered %v, want the probe's panic", r)
		}
	}()
	runHops(context.Background(), 5, 2,
		func(ctx context.Context, ttl int) hopResult {
			if ttl == 2 {
				panic("probe boom")
			}
			return hopResult{hop: proto.TraceHop{TTL: ttl, RTTs: []float64{1}}}
		},
		func(hopResult) bool { return true })
	t.Fatal("runHops returned normally")
}

func closedPort(t *testing.T, network string) int {
	switch network {
	case "udp":
		c, err := net.ListenPacket("udp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		return c.LocalAddr().(*net.UDPAddr).Port
	default:
		l, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		return l.Addr().(*net.TCPAddr).Port
	}
}

// TestTraceLoopback: every protocol reaches 127.0.0.1 at hop 1 (needs NET_RAW).
func TestTraceLoopback(t *testing.T) {
	open, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer open.Close()
	go func() {
		for {
			c, err := open.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	for _, c := range []struct {
		proto string
		port  int
	}{
		{"icmp", 0},
		{"udp", closedPort(t, "udp")},
		{"tcp", open.Addr().(*net.TCPAddr).Port},
		{"tcp", closedPort(t, "tcp")},
	} {
		var emitted []proto.TraceHop
		res, err := Trace(context.Background(), loEnv(t), proto.TraceParams{Host: "127.0.0.1", Protocol: c.proto, Port: c.port, MaxHops: 30, Queries: 3},
			func(h proto.TraceHop) { emitted = append(emitted, h) })
		if err != nil {
			t.Fatalf("%s/%d: %v", c.proto, c.port, err)
		}
		if !res.Reached || len(res.Hops) != 1 || res.Hops[0].IP != "127.0.0.1" || len(res.Hops[0].RTTs) != 3 || len(emitted) != 1 {
			t.Fatalf("%s/%d: %+v (emitted %d)", c.proto, c.port, res, len(emitted))
		}
		// Loopback answers in well under a millisecond; the bound only rejects
		// negatives and timeout sentinels, not a busy CI host's scheduling spike.
		for _, r := range res.Hops[0].RTTs {
			if r < 0 || r > 1000 {
				t.Fatalf("%s/%d: rtts %v", c.proto, c.port, res.Hops[0].RTTs)
			}
		}
		valid(t, "result-trace.json", res)
		valid(t, "progress-trace.json", emitted[0])
	}
}

func TestTraceBlockedAndCancelled(t *testing.T) {
	real := Env{Guard: netguardtest.Guard(t, netguard.LocalNets{}), Resolver: net.DefaultResolver}
	for _, h := range []string{"127.0.0.1", "10.0.0.1", "169.254.169.254", "::ffff:10.0.0.1", "0x7f.1"} {
		if _, err := Trace(context.Background(), real, proto.TraceParams{Host: h, Protocol: "icmp", MaxHops: 30, Queries: 1}, func(proto.TraceHop) {}); !netguard.IsBlocked(err) {
			t.Errorf("trace %s: %v, want blocked", h, err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	res, err := Trace(ctx, loEnv(t), proto.TraceParams{Host: "127.0.0.1", Protocol: "icmp", MaxHops: 30, Queries: 1}, func(proto.TraceHop) {})
	if err != context.Canceled || res == nil || res.Hops == nil {
		t.Fatalf("cancelled trace: %+v, %v (Hops must still be [])", res, err)
	}
}

// afterN is a guard that lets the first n checks through (Resolve's) and
// refuses every later one, like a guard whose blocklist or local networks
// changed between Resolve and the dialer's own check.
type afterN struct {
	inner netguard.Checker
	left  atomic.Int32
}

func newAfterN(inner netguard.Checker, n int32) *afterN {
	g := &afterN{inner: inner}
	g.left.Store(n)
	return g
}

func (g *afterN) Check(ip netip.Addr) error {
	if g.left.Add(-1) >= 0 {
		return g.inner.Check(ip)
	}
	return &netguard.BlockedError{IP: ip, Reason: netguard.ReasonBlocklist}
}

// TestTraceDialerRecheckBlocks: UDP and TCP probes dial through the guard on
// every probe; when that re-check refuses, the trace ends with the
// *BlockedError (failed/blocked_by_policy), not with a row of lost probes. No
// hop was measured, so Hops is [] and nothing was emitted. It ends at once: no
// TTL beyond the first window (and the one its first hop frees) is probed, so
// the guard is asked at most 1 + (8+1) × 3 times (before v1.5 the test asked
// for less than the probe timeout).
func TestTraceDialerRecheckBlocks(t *testing.T) {
	open, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer open.Close()
	for _, c := range []struct {
		proto string
		port  int
	}{
		{"udp", closedPort(t, "udp")},
		{"tcp", open.Addr().(*net.TCPAddr).Port},
	} {
		env := loEnv(t)
		guard := newAfterN(env.Guard, 1) // the one check of Resolve
		env.Guard = guard
		var emitted []proto.TraceHop
		res, err := Trace(context.Background(), env, proto.TraceParams{Host: "127.0.0.1", Protocol: c.proto, Port: c.port, MaxHops: 30, Queries: 3},
			func(h proto.TraceHop) { emitted = append(emitted, h) })
		if !netguard.IsBlocked(err) {
			t.Fatalf("%s: err = %v, want a blocked error", c.proto, err)
		}
		if status, code := core.Classify(context.Background(), err, proto.CodeInternal); status != proto.StatusFailed || code != proto.CodeBlockedByPolicy {
			t.Errorf("%s: classified as %s/%s, want failed/blocked_by_policy", c.proto, status, code)
		}
		if res == nil || res.Hops == nil || len(res.Hops) != 0 || res.Reached || len(emitted) != 0 {
			t.Errorf("%s: result %+v, emitted %d, want Hops [] and nothing emitted", c.proto, res, len(emitted))
		}
		if checks := 1 - guard.left.Load(); checks > 1+(8+1)*3 {
			t.Errorf("%s: the guard was asked %d times; the block must end the trace at once", c.proto, checks)
		}
		valid(t, "result-trace.json", res)
	}
}

// fakeProber answers from a function, so Trace's flow can be tested without
// a network.
type fakeProber struct {
	fn func(ctx context.Context, ttl int) reply
}

func (f fakeProber) probe(ctx context.Context, ttl int, _ time.Duration) reply { return f.fn(ctx, ttl) }
func (fakeProber) close()                                                      {}

var fakeParams = proto.TraceParams{Host: "192.0.2.99", Protocol: "icmp", MaxHops: 30, Queries: 2}

func fakeHop(ttl int) reply {
	return reply{from: netip.AddrFrom4([4]byte{192, 0, 2, byte(ttl)}), rtt: float64(ttl)}
}

func runFake(t *testing.T, ctx context.Context, p proto.TraceParams, fn func(ctx context.Context, ttl int) reply) (*proto.TraceResult, []proto.TraceHop, error) {
	t.Helper()
	var emitted []proto.TraceHop
	res, err := traceVia(ctx, Env{ProbeTimeout: time.Second}, fakeProber{fn}, netip.MustParseAddr("192.0.2.99"), p,
		func(h proto.TraceHop) { emitted = append(emitted, h) })
	return res, emitted, err
}

// TestTraceStopsWhenARouterReportsUnreachable: an ICMP "unreachable" from a
// router ends the trace at that hop, without Reached.
func TestTraceStopsWhenARouterReportsUnreachable(t *testing.T) {
	res, emitted, err := runFake(t, context.Background(), fakeParams, func(ctx context.Context, ttl int) reply {
		r := fakeHop(ttl)
		r.stop = ttl == 3
		return r
	})
	if err != nil || res.Reached || len(res.Hops) != 3 || len(emitted) != 3 {
		t.Fatalf("result %+v, emitted %d, err %v; want 3 hops, not reached", res, len(emitted), err)
	}
	for i, h := range res.Hops {
		if h.TTL != i+1 || h.IP != fakeHop(i+1).from.String() || len(h.RTTs) != 2 {
			t.Errorf("hop %d = %+v", i+1, h)
		}
	}
	valid(t, "result-trace.json", res)
}

// TestTraceMidTraceBlockKeepsHopsSoFar: the hops before the blocked probe are
// kept (and were emitted); the trace ends with the blocked error.
func TestTraceMidTraceBlockKeepsHopsSoFar(t *testing.T) {
	blocked := &netguard.BlockedError{IP: netip.MustParseAddr("192.0.2.99"), Reason: netguard.ReasonBlocklist}
	res, emitted, err := runFake(t, context.Background(), fakeParams, func(ctx context.Context, ttl int) reply {
		if ttl >= 3 {
			return reply{rtt: core.Lost, err: blocked}
		}
		return fakeHop(ttl)
	})
	if !netguard.IsBlocked(err) {
		t.Fatalf("err = %v, want blocked", err)
	}
	if len(res.Hops) != 2 || len(emitted) != 2 || res.Reached {
		t.Fatalf("result %+v, emitted %d; want the 2 hops before the block", res, len(emitted))
	}
	if status, code := core.Classify(context.Background(), err, proto.CodeInternal); status != proto.StatusFailed || code != proto.CodeBlockedByPolicy {
		t.Errorf("classified as %s/%s", status, code)
	}
	valid(t, "result-trace.json", res)
}

// deadlineAt is a context that ends with context.DeadlineExceeded when the
// test says so (expire), not at a time a busy host may reach first.
type deadlineAt struct {
	context.Context
	done chan struct{}
	once sync.Once
}

func newDeadlineAt() *deadlineAt {
	return &deadlineAt{Context: context.Background(), done: make(chan struct{})}
}

func (c *deadlineAt) expire()               { c.once.Do(func() { close(c.done) }) }
func (c *deadlineAt) Done() <-chan struct{} { return c.done }
func (c *deadlineAt) Err() error {
	select {
	case <-c.done:
		return context.DeadlineExceeded
	default:
		return nil
	}
}

// TestTraceTimeoutKeepsHopsSoFar: when the deadline passes, the hops known by
// then are returned with the context's error, every RTTs non-nil. The
// deadline passes once hops 1 and 2 were emitted and hop 3 is waiting
// (before v1.5: a 150 ms deadline, which a busy host could reach before
// hop 1).
func TestTraceTimeoutKeepsHopsSoFar(t *testing.T) {
	deadline := newDeadlineAt()
	defer deadline.expire()
	var mu sync.Mutex
	var emitted []proto.TraceHop
	twoOut := make(chan struct{})
	res, err := traceVia(deadline, Env{ProbeTimeout: time.Second}, fakeProber{func(ctx context.Context, ttl int) reply {
		if ttl <= 2 {
			return fakeHop(ttl)
		}
		if ttl == 3 {
			select {
			case <-twoOut: // hops 1 and 2 are out: now the deadline passes
			case <-time.After(10 * time.Second): // they never came; the checks below say so
			}
			deadline.expire()
		}
		<-ctx.Done() // a silent hop: the probe waits until it is cancelled
		return lost()
	}}, netip.MustParseAddr("192.0.2.99"), fakeParams, func(h proto.TraceHop) {
		mu.Lock()
		defer mu.Unlock()
		emitted = append(emitted, h)
		if len(emitted) == 2 {
			close(twoOut)
		}
	})
	if err != context.DeadlineExceeded || res == nil || len(res.Hops) != 2 || len(emitted) != 2 || res.Reached {
		t.Fatalf("result %+v, emitted %d, err %v; want the first 2 hops and the deadline error", res, len(emitted), err)
	}
	for _, h := range res.Hops {
		if h.RTTs == nil || len(h.RTTs) != 2 {
			t.Errorf("hop %+v: RTTs must be a slice of length 2", h)
		}
	}
	valid(t, "result-trace.json", res)
}

// TestTraceSilentHopsAreEmittedAsLost: a TTL nobody answers is a hop with no
// IP and all RTTs -1, not a gap.
func TestTraceSilentHopsAreEmittedAsLost(t *testing.T) {
	res, _, err := runFake(t, context.Background(), fakeParams, func(ctx context.Context, ttl int) reply {
		switch {
		case ttl == 2:
			return lost()
		case ttl >= 4:
			r := fakeHop(ttl)
			r.reached = true
			return r
		}
		return fakeHop(ttl)
	})
	if err != nil || !res.Reached || len(res.Hops) != 4 {
		t.Fatalf("result %+v, err %v; want 4 hops, reached", res, err)
	}
	if h := res.Hops[1]; h.TTL != 2 || h.IP != "" || len(h.RTTs) != 2 || h.RTTs[0] != core.Lost || h.RTTs[1] != core.Lost {
		t.Errorf("silent hop = %+v", h)
	}
	valid(t, "result-trace.json", res)
}

// TestTraceRethrowsProberPanic: a panic inside a probe surfaces on Trace's
// own goroutine (so the executor can turn it into failed/internal) and does
// not crash the process from a helper goroutine.
func TestTraceRethrowsProberPanic(t *testing.T) {
	defer func() {
		if r := recover(); r != "prober boom" {
			t.Fatalf("recovered %v, want the prober's panic", r)
		}
	}()
	runFake(t, context.Background(), fakeParams, func(ctx context.Context, ttl int) reply {
		if ttl == 2 {
			panic("prober boom")
		}
		return fakeHop(ttl)
	})
	t.Fatal("trace returned normally")
}

// TestRunHopsWindow: no more than window TTLs are probed at once, and the
// window does fill.
func TestRunHopsWindow(t *testing.T) {
	var cur, peak atomic.Int32
	runHops(context.Background(), 12, 3,
		func(ctx context.Context, ttl int) hopResult {
			n := cur.Add(1)
			for {
				p := peak.Load()
				if n <= p || peak.CompareAndSwap(p, n) {
					break
				}
			}
			time.Sleep(20 * time.Millisecond)
			cur.Add(-1)
			return hopResult{hop: proto.TraceHop{TTL: ttl, RTTs: []float64{1}}}
		},
		func(hopResult) bool { return true })
	if peak.Load() != 3 {
		t.Fatalf("peak in flight = %d, want exactly the window (3)", peak.Load())
	}
}

// TestRunHopsDoesNotRunAheadOfTheConsumer: the window slides with the
// consumer. On a fast path every probe answers at once; if a finished probe
// freed its slot at once, all maxHops TTLs would be sent before the answer
// from the destination (TTL 3) was seen. With the window sliding on
// consumption, TTL 3 reached stops the trace with at most TTL 3+window-1
// started (one more can slip in between the slot being freed and the stop).
func TestRunHopsDoesNotRunAheadOfTheConsumer(t *testing.T) {
	const window = 4
	var started atomic.Int32
	runHops(context.Background(), 30, window,
		func(ctx context.Context, ttl int) hopResult {
			for { // started = the highest TTL probed so far
				old := started.Load()
				if int32(ttl) <= old || started.CompareAndSwap(old, int32(ttl)) {
					break
				}
			}
			return hopResult{hop: proto.TraceHop{TTL: ttl, RTTs: []float64{1}}, reached: ttl == 3}
		},
		func(h hopResult) bool { return !h.reached })
	if got := started.Load(); got > 3+window {
		t.Fatalf("TTLs up to %d were started, want at most %d", got, 3+window)
	}
}

// TestTCPPortClaimsAreExclusive: a TCP probe whose kernel-chosen port is still
// claimed by an earlier probe (its socket is gone, its key is not yet
// unregistered) does not get the claim, so two registered waiters never
// share a key (icmpx keeps one waiter per key and Unregister deletes whoever
// holds it); the port is free again once released.
func TestTCPPortClaimsAreExclusive(t *testing.T) {
	var p tcpProber
	if !p.claim(40000) || !p.claim(40001) { // another port is independent
		t.Fatal("a free port could not be claimed")
	}
	if p.claim(40000) {
		t.Fatal("a second claim of port 40000 succeeded while the first was held")
	}
	p.release(40000)
	if !p.claim(40000) {
		t.Fatal("port 40000 could not be claimed again after the release")
	}
	p.release(40000)
	p.release(40001)
}

// TestProbeHopQueriesRunTogether: the queries of one TTL are sent at once,
// not one after another: each query waits until all three are under way,
// which queries sent in turn never are (before v1.5 the test timed three
// 100 ms queries against 250 ms).
func TestProbeHopQueriesRunTogether(t *testing.T) {
	var started sync.WaitGroup
	started.Add(3)
	all := make(chan struct{})
	go func() {
		started.Wait()
		close(all)
	}()
	var together atomic.Int32
	h := probeHop(context.Background(), fakeProber{func(ctx context.Context, ttl int) reply {
		started.Done()
		select {
		case <-all:
			together.Add(1)
		case <-time.After(10 * time.Second): // queries in turn: the others never start
		}
		return fakeHop(ttl)
	}}, 5, 3, time.Second)
	if together.Load() != 3 {
		t.Fatalf("%d of 3 queries saw all three under way, want all (concurrent)", together.Load())
	}
	if h.hop.TTL != 5 || len(h.hop.RTTs) != 3 || h.hop.IP != "192.0.2.5" {
		t.Fatalf("hop = %+v", h.hop)
	}
}

// TestHopsOnTheNodesSideAreHidden: a hop whose address the guard refuses is
// the node's side of the network — its routers and LAN (private, CGNAT,
// link-local), its own subnets and gateways, the center blocklist with the
// node's own public IPv4 and IPv6 /64 — and its address must not reach whoever
// ordered the test. Such a hop keeps its TTL and RTTs and loses its address,
// in the result and in every live frame; the destination itself, already
// checked, always shows.
func TestHopsOnTheNodesSideAreHidden(t *testing.T) {
	g := netguardtest.Guard(t, netguard.LocalNets{Prefixes: []netip.Prefix{netip.MustParsePrefix("45.76.10.0/24")},
		Gateways: []netip.Addr{netip.MustParseAddr("61.140.1.1")}}, "93.184.0.7/32")
	dst := netip.MustParseAddr("1.0.0.1")
	from := map[int]string{1: "192.168.1.1", 2: "100.64.0.1", 3: "45.76.10.1", 4: "61.140.1.1", 5: "93.184.0.7", 6: "8.8.4.4", 7: "1.0.0.1"}
	want := []string{"", "", "", "", "", "8.8.4.4", "1.0.0.1"}
	fake := fakeProber{func(_ context.Context, ttl int) reply {
		if from[ttl] == "" {
			return lost() // beyond the destination
		}
		r := reply{from: netip.MustParseAddr(from[ttl]), rtt: float64(ttl)}
		r.reached = r.from == dst
		return r
	}}
	pr := hideLocalHops(fake, g, dst)
	var emitted []proto.TraceHop
	res, err := traceVia(context.Background(), Env{ProbeTimeout: time.Second}, pr, dst, proto.TraceParams{Host: dst.String(), Protocol: "icmp", MaxHops: 30, Queries: 2},
		func(h proto.TraceHop) { emitted = append(emitted, h) })
	if err != nil || !res.Reached || len(res.Hops) != len(want) || len(emitted) != len(want) {
		t.Fatalf("trace = %+v, %v; %d emitted", res, err, len(emitted))
	}
	for i, w := range want {
		for _, h := range []proto.TraceHop{res.Hops[i], emitted[i]} {
			if h.TTL != i+1 || h.IP != w || len(h.RTTs) != 2 || h.RTTs[0] != float64(i+1) {
				t.Errorf("hop %d = %+v, want ip %q with its RTTs", i+1, h, w)
			}
		}
	}
	valid(t, "result-trace.json", res)

	var rounds []proto.MTRRound
	mres, err := mtrVia(context.Background(), Env{ProbeTimeout: time.Second, RoundInterval: 10 * time.Millisecond}, pr, dst,
		proto.MTRParams{Host: dst.String(), Protocol: "icmp", MaxHops: 30, Rounds: 2}, func(r proto.MTRRound) { rounds = append(rounds, r) })
	if err != nil || len(mres.Hops) != len(want) || len(rounds) != 2 {
		t.Fatalf("mtr = %+v, %v; %d rounds", mres, err, len(rounds))
	}
	for _, hops := range [][]proto.MTRHop{mres.Hops, rounds[0].Hops, rounds[1].Hops} {
		for i, w := range want {
			if h := hops[i]; h.TTL != i+1 || h.IP != w || h.Lost != 0 || h.AvgMs != float64(i+1) {
				t.Errorf("mtr hop %d = %+v, want ip %q with its times", i+1, h, w)
			}
		}
	}
	valid(t, "result-mtr.json", mres)
}

// TestTraceAndMTRHideHopsOnTheNodesSide: Trace and MTR themselves wrap the
// prober they open with hideLocalHops (not only traceVia/mtrVia in tests):
// with the prober replaced by a fake, a router on the node's LAN shows as a
// hidden hop, the destination as itself.
func TestTraceAndMTRHideHopsOnTheNodesSide(t *testing.T) {
	dst := netip.MustParseAddr("1.0.0.1")
	fake := fakeProber{func(_ context.Context, ttl int) reply {
		switch ttl {
		case 1:
			return reply{from: netip.MustParseAddr("192.168.1.1"), rtt: 1}
		case 2:
			return reply{from: dst, rtt: 2, reached: true}
		}
		return lost()
	}}
	orig := openProber
	openProber = func(protocol string, d netip.Addr, port int, guard netguard.Checker) (prober, error) {
		if d != dst {
			t.Errorf("prober opened for %v, want %v", d, dst)
		}
		return fake, nil
	}
	t.Cleanup(func() { openProber = orig })
	env := Env{Guard: netguardtest.Guard(t, netguard.LocalNets{}), Resolver: net.DefaultResolver, ProbeTimeout: time.Second,
		RoundInterval: 10 * time.Millisecond}
	var emitted []proto.TraceHop
	res, err := Trace(context.Background(), env, proto.TraceParams{Host: dst.String(), Protocol: "icmp", MaxHops: 30, Queries: 2},
		func(h proto.TraceHop) { emitted = append(emitted, h) })
	if err != nil || len(res.Hops) != 2 || len(emitted) != 2 || res.Hops[0].IP != "" || emitted[0].IP != "" ||
		res.Hops[0].RTTs[0] != 1 || res.Hops[1].IP != dst.String() {
		t.Fatalf("trace = %+v, emitted %+v, %v", res, emitted, err)
	}
	var rounds []proto.MTRRound
	mres, err := MTR(context.Background(), env, proto.MTRParams{Host: dst.String(), Protocol: "icmp", MaxHops: 30, Rounds: 2},
		func(r proto.MTRRound) { rounds = append(rounds, r) })
	if err != nil || len(mres.Hops) != 2 || mres.Hops[0].IP != "" || mres.Hops[0].Sent != 2 || mres.Hops[1].IP != dst.String() ||
		len(rounds) != 2 || rounds[0].Hops[0].IP != "" {
		t.Fatalf("mtr = %+v, rounds %+v, %v", mres, rounds, err)
	}
}

// The claims hold over tests: each of them has a socket that is given every ICMP
// message, also one about a port another test has just let go of.
func TestTCPPortClaimsHoldForEveryTest(t *testing.T) {
	var a, b tcpProber
	if !a.claim(40002) {
		t.Fatal("a free port could not be claimed")
	}
	if b.claim(40002) {
		t.Fatal("two tests have one port")
	}
	a.release(40002)
	if !b.claim(40002) {
		t.Fatal("not free after its release")
	}
	b.release(40002)
}
