package agent_test

import (
	"testing"
	"time"

	"go.cloud.me/test-agent/internal/awaketest"
	"go.cloud.me/test-agent/internal/fakegw"
	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/tasks/taskstest"
)

const probeEvery = 200 * time.Millisecond

// newProbeHarness is a registry harness that connects to hk (the fastest
// gateway), with a short probe period, no pause between probes and no wait
// after a welcome. Rand is fixed at 0.5, so a probe period is exactly
// 1.1 × probeEvery.
func newProbeHarness(t *testing.T, gateways ...string) *harness {
	t.Helper()
	h, _ := newRegistryHarness(t, fakegw.Options{Gateways: gateways,
		Config: proto.NodeConfig{HeartbeatSec: 1, GatewaysRev: "r1"}},
		map[string]time.Duration{"hk": 10 * time.Millisecond, "eu": 50 * time.Millisecond, "us": 90 * time.Millisecond})
	h.cfg.ProbeEvery = probeEvery
	h.cfg.ProbeRetry = probeEvery / 4
	h.cfg.ProbeSpacing = -1 // no pause between two probes of a round
	h.cfg.ProbeSettle = -1  // no wait after a welcome
	return h
}

func (h *harness) probes(id string) []fakegw.ProbeRecord { return h.c.Gateway(id).Probes() }

func (h *harness) waitProbes(what string, id string, n int) {
	h.t.Helper()
	eventually(h.t, what, func() bool { return len(h.probes(id)) >= n })
}

// probeSlack is how much closer than its schedule two probes of one gateway
// may be seen. The agent schedules a probe when it starts it, but the gateway
// records it when it has verified the signature, a TCP/TLS/WebSocket handshake
// and two round trips later; so two records differ from the schedule by the
// difference of two handshake times, which on a busy test host reaches tens of
// milliseconds. A schedule that a reconnect reset or that two loops shared
// would show gaps near zero or one session long, far below the bound.
const probeSlack = 50 * time.Millisecond

// wantGaps fails the test when two probes of gateway id are seen less than
// least (less probeSlack) apart.
func (h *harness) wantGaps(id string, least time.Duration) {
	h.t.Helper()
	ps := h.probes(id)
	for i := 1; i < len(ps); i++ {
		if gap := ps[i].At.Sub(ps[i-1].At); gap < least-probeSlack {
			h.t.Fatalf("%s probes %d and %d are %v apart, want at least %v (less %v of recording noise); gaps of %s: %v",
				id, i-1, i, gap, least, probeSlack, id, h.probeGaps(id))
		}
	}
}

// probeGaps lists the gaps between the probes of gateway id, for failure messages.
func (h *harness) probeGaps(id string) []time.Duration {
	ps := h.probes(id)
	var gaps []time.Duration
	for i := 1; i < len(ps); i++ {
		gaps = append(gaps, ps[i].At.Sub(ps[i-1].At).Round(time.Millisecond))
	}
	return gaps
}

// A probe that takes long must not bring the next one closer than ProbeEvery
// at the gateway. The period used to count from the probe's start only, so a
// probe the gateway answered late (here 3 periods late) was followed at once
// by the next, which the gateway then saw a few milliseconds after it. Under
// load (a full suite with -race) that made TestProbesEveryListedGatewayOncePerWindow
// fail now and then: one probe took 1.4 s, the next arrived 25 ms after it.
func TestSlowProbeDoesNotBringTheNextOneCloser(t *testing.T) {
	h := newProbeHarness(t, "hk")
	h.start()
	_ = h.session()
	h.waitProbes("the first probe of hk", "hk", 1)
	h.c.Gateway("hk").DelayNextProbe(3 * probeEvery)
	h.waitProbes("three probes of hk", "hk", 3)
	h.wantGaps("hk", probeEvery)
	_ = h.stop()
}

// A connected agent probes every listed gateway, the one it is connected to
// included, over IP-direct, at most once per ProbeEvery; never the fallback. A
// probe is not a session, so the live session sees nothing of it.
func TestProbesEveryListedGatewayOncePerWindow(t *testing.T) {
	h := newProbeHarness(t, "hk", "eu", "us")
	h.start()
	s1 := h.session()
	if s1.Gateway != "hk" || s1.Direct {
		t.Fatalf("first session on %s direct=%v, want hk", s1.Gateway, s1.Direct)
	}
	for _, id := range []string{"hk", "eu", "us"} {
		h.waitProbes("three probe windows of "+id, id, 3)
	}
	for _, id := range []string{"hk", "eu", "us"} {
		for i, p := range h.probes(id) {
			if p.NodeID != "nAgent1" || !p.Direct {
				t.Fatalf("%s probe %d = %+v, want an IP-direct probe of nAgent1", id, i, p)
			}
		}
		h.wantGaps(id, probeEvery)
	}
	// The gateways are probed one after the other, in list order.
	hk, eu, us := h.probes("hk"), h.probes("eu"), h.probes("us")
	for i := 0; i < min(len(hk), len(eu), len(us)); i++ {
		if hk[i].At.After(eu[i].At) || eu[i].At.After(us[i].At) {
			t.Fatalf("window %d: hk %v, eu %v, us %v, want list order", i, hk[i].At, eu[i].At, us[i].At)
		}
	}
	// Probes are no sessions: one handshake on hk (the session), none on eu and us.
	if n := h.c.Gateway("eu").Handshakes() + h.c.Gateway("us").Handshakes(); n != 0 {
		t.Fatalf("%d session handshakes on gateways the agent only probes", n)
	}
	if n := h.c.Gateway("hk").Handshakes(); n != 1 {
		t.Fatalf("hk handshakes = %d, want 1 (the session)", n)
	}
	// The live session was never disturbed: no duplicate_session or any other
	// frame from a gateway, no second session, nothing in status or log.
	if ended(s1, 0) {
		t.Fatal("the live session ended")
	}
	h.noSessionFor(100 * time.Millisecond)
	for _, f := range s1.Frames() {
		if f.Type != proto.TypeHeartbeat {
			t.Fatalf("the live session sent a %s frame", f.Type)
		}
	}
	if st := h.status(); !st.Connected || st.GatewayID != "hk" || st.LastError != "" {
		t.Fatalf("status = %+v", st)
	}
	if !h.logged("probed the gateways") {
		t.Fatal("no log line about a probe round")
	}
	_ = h.stop()
}

// A gateway whose probe endpoint is down (HTTP 503) neither disturbs the
// session nor the probes of the other gateways, and is probed again in a
// later window once it answers.
func TestProbeFailureIsIgnored(t *testing.T) {
	h := newProbeHarness(t, "hk", "eu", "us")
	eu := h.c.Gateway("eu")
	eu.SetProbeDown(true)
	h.start()
	s1 := h.session()
	h.waitProbes("three probes of us", "us", 3)
	if n := len(h.probes("eu")); n != 0 {
		t.Fatalf("%d probes recorded by a gateway whose probe endpoint is down", n)
	}
	if ended(s1, 0) {
		t.Fatal("the live session ended")
	}
	if st := h.status(); !st.Connected || st.LastError != "" || st.Phase != "connected" {
		t.Fatalf("status = %+v, want connected without an error", st)
	}
	h.noSessionFor(100 * time.Millisecond)

	eu.SetProbeDown(false)
	h.waitProbes("a probe of eu after it came back", "eu", 1)
	_ = h.stop()
}

// IP-direct path blocked: the probe goes over the gateway's domain instead;
// the other gateways are still probed over IP-direct.
func TestProbeUsesTheDomainWhenIPDirectIsBlocked(t *testing.T) {
	h := newProbeHarness(t, "hk", "eu", "us")
	if err := h.c.Gateway("eu").SetDirectDown(true); err != nil {
		t.Fatal(err)
	}
	h.start()
	h.session()
	h.waitProbes("two probes of eu", "eu", 2)
	h.waitProbes("an IP-direct probe of us", "us", 1)
	for i, p := range h.probes("eu") {
		if p.Direct {
			t.Fatalf("eu probe %d = %+v, want the domain path", i, p)
		}
	}
	if p := h.probes("us")[0]; !p.Direct {
		t.Fatalf("us probe = %+v, want IP-direct", p)
	}
	_ = h.stop()
}

// The gateways probed are those of the agent's current bootstrap: a gateway
// that the center removed from it (rev push, refresh) is no longer probed.
func TestProbeFollowsTheCurrentGatewayList(t *testing.T) {
	h := newProbeHarness(t, "hk", "eu", "us")
	h.start()
	s1 := h.session()
	h.waitProbes("a probe of eu", "eu", 1)
	h.waitProbes("a probe of us", "us", 1)

	queries := len(h.c.BootstrapQueries())
	h.c.SetActiveGateways([]string{"hk", "us"})
	h.pushRev(s1, "r2")
	eventually(t, "the refresh", func() bool { return len(h.c.BootstrapQueries()) > queries })
	time.Sleep(3 * probeEvery) // a round that already took the old list is over by then
	euBefore, usBefore := len(h.probes("eu")), len(h.probes("us"))
	time.Sleep(5 * probeEvery)
	if n := len(h.probes("eu")); n != euBefore {
		t.Fatalf("eu is no longer listed but was probed %d more times", n-euBefore)
	}
	if n := len(h.probes("us")); n <= usBefore {
		t.Fatal("us stopped being probed")
	}
	if ended(s1, 0) {
		t.Fatal("the session ended")
	}
	_ = h.stop()
}

// Connected to the fallback because no listed gateway can be reached (with no
// gateway listed at all the agent signs nothing on the fallback): the fallback
// itself is never probed (the fake records a violation), and the unreachable
// gateways record no probe.
func TestNothingToProbeOnTheFallback(t *testing.T) {
	h := newProbeHarness(t, "hk", "eu")
	for _, id := range []string{"hk", "eu"} {
		if err := h.c.Gateway(id).SetDown(true); err != nil {
			t.Fatal(err)
		}
	}
	h.start()
	if s := h.session(); s.Gateway != "fallback" {
		t.Fatalf("session on %s, want the fallback", s.Gateway)
	}
	time.Sleep(6 * probeEvery)
	for _, id := range []string{"hk", "eu"} {
		if n := len(h.probes(id)); n != 0 {
			t.Fatalf("%s recorded %d probes, it is down", id, n)
		}
	}
	_ = h.stop()
}

// Probes run during sessions: they stop when the agent stops, and a new
// session starts one probe loop, not a second one beside the old.
func TestProbesStopWithTheSession(t *testing.T) {
	h := newProbeHarness(t, "hk", "eu")
	h.start()
	s1 := h.session()
	h.waitProbes("a probe of eu", "eu", 2)

	// The session ends, the agent reconnects to hk: still one probe loop. With a
	// second one running, eu would be probed about twice per window.
	s1.Close()
	h.session()
	before := len(h.probes("eu"))
	time.Sleep(1200 * time.Millisecond)
	if n := len(h.probes("eu")) - before; n > 7 {
		t.Fatalf("eu probed %d times in 1.2 s with a window of %v: more than one loop is running", n, probeEvery)
	}

	if err := h.stop(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond) // a probe cut off right after its auth may still be recorded
	n := len(h.probes("eu"))
	time.Sleep(4 * probeEvery)
	if m := len(h.probes("eu")); m != n {
		t.Fatalf("%d probes after the agent stopped", m-n)
	}
}

// Stopping the agent while a round waits between two probes does not wait for
// the round: Run returns at once.
func TestStopDuringTheSpacingBetweenProbes(t *testing.T) {
	h := newProbeHarness(t, "hk", "eu", "us")
	h.cfg.ProbeSpacing = 2 * time.Minute // Rand 0.5: a pause of one minute
	h.start()
	h.session()
	h.waitProbes("the first probe of the round", "hk", 1)
	start := time.Now()
	if err := h.stop(); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("Run took %v to return", d)
	}
	if n := len(h.probes("eu")) + len(h.probes("us")); n != 0 {
		t.Fatalf("eu and us were probed %d times, the round should still have been waiting", n)
	}
}

// The pause between two probes is random, up to ProbeSpacing: with Rand 0.5 it
// is half of it.
func TestProbeSpacing(t *testing.T) {
	h := newProbeHarness(t, "hk", "eu", "us")
	h.cfg.ProbeSpacing = 600 * time.Millisecond // a pause of 300 ms
	h.start()
	h.session()
	h.waitProbes("a probe of us", "us", 1)
	gap := h.probes("us")[0].At.Sub(h.probes("eu")[0].At)
	if gap < 250*time.Millisecond {
		t.Fatalf("us was probed %v after eu, want a pause of about 300 ms", gap)
	}
	_ = h.stop()
}

// The default wait after a welcome is one to five minutes: nothing is probed in the
// first moments of a session, so a process that ends then again and again probes
// nobody.
func TestDefaultProbePeriodIsLong(t *testing.T) {
	h, _ := newRegistryHarness(t, fakegw.Options{Gateways: []string{"hk", "eu"}},
		map[string]time.Duration{"hk": 10 * time.Millisecond, "eu": 50 * time.Millisecond})
	h.start()
	h.session()
	time.Sleep(700 * time.Millisecond)
	if n := len(h.probes("hk")) + len(h.probes("eu")); n != 0 {
		t.Fatalf("%d probes right after the welcome", n)
	}
	_ = h.stop()
}

// The schedule belongs to the agent, not to a session: sessions shorter than a
// probe period still get every gateway probed once per period, and a reconnect
// never probes a gateway again within ProbeEvery.
//
// Only a probe in a short session counts, one whose session ended less than
// ProbeEvery after the one before: a schedule of the session's own would wait
// a full period first. The sessions go on until each gateway was probed three
// times in short ones, within 20 s. A busy CI host stops the whole test
// process for a while now and then: in one run a 150 ms session lasted 1.5 s,
// and the probes a fixed window of 2.5 s expected fell into the stop.
func TestProbeScheduleSurvivesReconnects(t *testing.T) {
	h := newProbeHarness(t, "hk", "eu")
	h.cfg.ProbeEvery = 400 * time.Millisecond // a period of 440 ms with Rand 0.5
	h.start()
	type window struct{ from, to time.Time } // a short session's, from the close before it
	var short []window
	inShort := func(id string) int {
		n := 0
		for _, p := range h.probes(id) {
			for _, w := range short {
				if p.At.After(w.from) && !p.At.After(w.to) {
					n++
					break
				}
			}
		}
		return n
	}
	from := time.Now()
	s := h.session()
	for deadline := time.Now().Add(20 * time.Second); inShort("hk") < 3 || inShort("eu") < 3; {
		if time.Now().After(deadline) {
			t.Fatalf("in 20 s of 150 ms sessions, %d of them shorter than ProbeEvery: hk probed %d and eu %d times in those, want 3 each "+
				"(all gaps: hk %v, eu %v)", len(short), inShort("hk"), inShort("eu"), h.probeGaps("hk"), h.probeGaps("eu"))
		}
		time.Sleep(150 * time.Millisecond)
		s.Close()
		to := time.Now()
		if to.Sub(from) < h.cfg.ProbeEvery {
			short = append(short, window{from, to})
		}
		from = to
		s = h.session()
	}
	for _, id := range []string{"hk", "eu"} {
		h.wantGaps(id, 400*time.Millisecond)
	}
	_ = h.stop()
}

// While tasks run the probes are put off: a busy uplink would only inflate the
// round trip, and probes must not compete with measurements. They follow once
// the node is idle again.
func TestProbesWaitWhileTasksRun(t *testing.T) {
	h := newProbeHarness(t, "hk", "eu")
	// The first probe of a gateway is due after the wait that follows the welcome,
	// and the task must be running by then, or a probe goes out first and the test
	// proves nothing. With Rand 0.5 the wait is 1.2 s, enough on a busy CI host too.
	h.cfg.ProbeSettle = 2 * time.Second
	h.cfg.ProbeIdleBelow = 1 // probe only while no task runs
	h.cfg.ProbeBusyRetry = 50 * time.Millisecond
	release := make(chan struct{})
	h.fake.Fn = taskstest.Blocking(release)
	h.start()
	s := h.session()
	_ = s.SendTask(newTask("k1", proto.KindPing, `{"host":"example.com"}`))
	if _, err := s.WaitFor(ctx10(t), proto.TypeAck, "k1"); err != nil {
		t.Fatal(err)
	}
	// Wait for the probes to fall due while the task runs (the log line says
	// they were put off) instead of sleeping for a guessed time, then let a few
	// more retries pass: still no probe.
	eventually(t, "a log line about probes put off", func() bool { return h.logged("probes put off") })
	if n := len(h.probes("hk")) + len(h.probes("eu")); n != 0 {
		t.Fatalf("%d probes while a task was running", n)
	}
	time.Sleep(4 * h.cfg.ProbeBusyRetry)
	if n := len(h.probes("hk")) + len(h.probes("eu")); n != 0 {
		t.Fatalf("%d probes while a task was running, after the probes were put off", n)
	}
	close(release)
	h.waitProbes("a probe of hk once the task is over", "hk", 1)
	h.waitProbes("a probe of eu once the task is over", "eu", 1)
	_ = h.stop()
}

// Every gateway hears of a new process soon after its first welcome, once, also when
// the period is long and the sessions change; and so does it of the next process.
func TestEachGatewayIsProbedSoonAfterTheStart(t *testing.T) {
	h := newProbeHarness(t, "hk", "eu", "us")
	h.cfg.ProbeEvery, h.cfg.ProbeRetry = time.Hour, time.Hour
	h.cfg.ProbeSettle = time.Second // 0.6 s with Rand 0.5
	for process := 1; process <= 2; process++ {
		h.start()
		s := h.session()
		welcomed := time.Now()
		for _, id := range []string{"hk", "eu", "us"} {
			h.waitProbes("the first probe of "+id, id, process)
			if d := h.probes(id)[process-1].At.Sub(welcomed); d < 500*time.Millisecond {
				t.Errorf("process %d: %s probed %v after the welcome, want a wait of 0.6 s first", process, id, d)
			}
		}
		s.Close()
		h.session()
		time.Sleep(time.Second)
		for _, id := range []string{"hk", "eu", "us"} {
			if n := len(h.probes(id)); n != process {
				t.Errorf("process %d: %s probed %d times in all, want one a process", process, id, n)
			}
		}
		if err := h.stop(); err != nil {
			t.Fatal(err)
		}
	}
}

// A first probe that fails is repeated soon and not a whole period later, and the
// other gateways do not notice.
func TestAFirstProbeThatFailsIsRepeatedSoon(t *testing.T) {
	h := newProbeHarness(t, "hk", "eu")
	h.cfg.ProbeEvery, h.cfg.ProbeRetry = time.Hour, 50*time.Millisecond
	eu := h.c.Gateway("eu")
	eu.SetProbeDown(true)
	h.start()
	h.session()
	eventually(t, "two failed probes", func() bool { return h.logCount("probe failed") >= 2 })
	eu.SetProbeDown(false)
	h.waitProbes("a probe of eu", "eu", 1)
	time.Sleep(time.Second)
	if hk, eu := len(h.probes("hk")), len(h.probes("eu")); hk != 1 || eu != 1 {
		t.Errorf("hk accepted %d probes and eu %d, want one each: the period is an hour", hk, eu)
	}
	_ = h.stop()
}

// A phone that sleeps is woken for the probes: its timers stand still meanwhile, and
// the time asleep counts.
func TestAPhoneIsWokenForTheProbes(t *testing.T) {
	h := newProbeHarness(t, "hk", "eu")
	h.cfg.ProbeEvery = 6 * time.Hour
	h.cfg.ProbeSettle = time.Hour
	phone := awaketest.New()
	h.cfg.Awake = phone
	h.start()
	s := h.session()
	probed := func(n int) func() bool {
		return func() bool {
			phone.Ring()
			return len(h.probes("hk")) >= n && len(h.probes("eu")) >= n
		}
	}
	eventually(t, "the first probes", probed(1))
	phone.Sleep(5 * time.Hour)
	for range 20 {
		probed(2)()
		time.Sleep(20 * time.Millisecond)
	}
	if n := len(h.probes("hk")); n != 1 {
		t.Errorf("hk probed %d times within a period", n)
	}
	h.c.Gateway("eu").DelayNextProbe(time.Second)
	phone.Sleep(3 * time.Hour)
	eventually(t, "the second probe of hk", func() bool { phone.Ring(); return len(h.probes("hk")) == 2 })
	for range 20 {
		if phone.Held() == 0 {
			t.Fatal("the phone may sleep while eu is probed")
		}
		time.Sleep(20 * time.Millisecond)
	}
	eventually(t, "the second probe of eu", func() bool { return len(h.probes("eu")) == 2 })
	if ended(s, 0) {
		t.Error("the session ended")
	}
	_ = h.stop()
}
