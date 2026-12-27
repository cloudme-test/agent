package agent_test

import (
	"context"
	"regexp"
	"strings"
	"testing"
	"time"

	"go.cloud.me/test-agent/internal/awaketest"
	"go.cloud.me/test-agent/internal/fakegw"
	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/gwselect"
)

// One measurement is one moment (registry.go): a node looks once more at a new
// list, and right before a move that rests on a measurement.

// looks counts the log lines of measurements for this reason ("" for all).
func (h *harness) looks(why string) int {
	n := 0
	for _, l := range h.measured() {
		if strings.Contains(l, why) {
			n++
		}
	}
	return n
}

// measured returns the log lines of the measurements.
func (h *harness) measured() []string {
	var out []string
	for _, l := range strings.Split(h.logs.String(), "\n") {
		if strings.Contains(l, "gateways measured") {
			out = append(out, l)
		}
	}
	return out
}

// onHK starts an agent on hk (100 ms) and then lists sg as well, at sg (0: it does
// not answer).
func onHK(t *testing.T, sg time.Duration, set func(*harness)) (*harness, *rttProber, *fakegw.Session) {
	t.Helper()
	return onHKThen(t, sg, func(*rttProber) {}, set)
}

// onHKThen is onHK with a change of the latencies right before the new list.
func onHKThen(t *testing.T, sg time.Duration, then func(*rttProber), set func(*harness)) (*harness, *rttProber, *fakegw.Session) {
	t.Helper()
	rtt := map[string]time.Duration{"hk": 100 * time.Millisecond}
	if sg > 0 {
		rtt["sg"] = sg
	}
	h, p := newRegistryHarness(t, fakegw.Options{Gateways: []string{"hk", "sg"},
		Config: proto.NodeConfig{HeartbeatSec: 1, GatewaysRev: "r1"}}, rtt)
	h.cfg.BackoffMin, h.cfg.BackoffMax = 30*time.Second, 30*time.Second
	set(h)
	h.c.SetActiveGateways([]string{"hk"})
	h.start()
	s := h.session()
	if s.Gateway != "hk" {
		t.Fatalf("first session on %s, want hk", s.Gateway)
	}
	if n := h.looks(""); n != 0 {
		t.Fatalf("%d measurements before the list changed", n)
	}
	then(p)
	h.c.SetActiveGateways([]string{"hk", "sg"})
	h.pushRev(s, "r2")
	return h, p, s
}

// The new gateway does not answer in the one moment the agent measures it: the
// agent stays, looks again later, without asking the center, and moves then.
func TestSecondLookFindsTheFasterGateway(t *testing.T) {
	h, p, s1 := onHK(t, 0, func(h *harness) { h.cfg.LookAgain = time.Second }) // Rand is 0.5: 1.5 s
	eventually(t, "the first measurement", func() bool { return h.looks("new gateway list") == 1 })
	if l := h.measured()[0]; !strings.Contains(l, "decision=stay") || !strings.Contains(l, "sg=none") {
		t.Fatalf("the first measurement says %s", l)
	}
	queries := len(h.c.BootstrapQueries())
	p.set("sg", 10*time.Millisecond)
	eventually(t, "a move after the second look", func() bool { return h.logged("migration scheduled") })
	if h.looks("second look") != 1 || h.looks("") < 2 {
		t.Fatalf("measurements: %q", h.measured())
	}
	if n := len(h.c.BootstrapQueries()); n != queries {
		t.Fatalf("the second look asked the center %d times", n-queries)
	}
	if s2 := h.sessionWithin(3 * time.Second); s2.Gateway != "sg" {
		t.Fatalf("session after the second look on %s, want sg", s2.Gateway)
	}
	if !ended(s1, 2*time.Second) {
		t.Fatal("the old session is still up")
	}
	_ = h.stop()
}

// A phone that sleeps is woken for the second look and for the move after it, and kept
// awake while it measures: its timers stand still meanwhile.
func TestAPhoneIsWokenForTheSecondLook(t *testing.T) {
	phone := awaketest.New()
	// Neither the heartbeats and the probes, which hold the phone awake too, nor the
	// periodic refresh.
	ring := func() { phone.RingBetween(time.Minute, 2*time.Hour) }
	h, p, s1 := onHK(t, 0, func(h *harness) {
		h.cfg.Awake, h.cfg.LookAgain, h.cfg.MigrateMaxDelay, h.cfg.SwitchMaxDelay = phone, time.Hour, time.Hour, time.Hour
		h.cfg.ProbeSettle = 24 * time.Hour
	})
	eventually(t, "the first measurement", func() bool { phone.RingBetween(time.Second, time.Minute); return h.looks("new gateway list") == 1 })
	p.set("sg", 10*time.Millisecond)
	free := false
	p.onMeasure(func() { free = free || phone.Held() == 0 })
	eventually(t, "the second look", func() bool { ring(); return h.looks("second look") == 1 })
	p.onMeasure(nil)
	if free {
		t.Error("the phone may sleep while the agent measures")
	}
	eventually(t, "the move", func() bool { ring(); return ended(s1, 0) })
	if s2 := h.sessionWithin(3 * time.Second); s2.Gateway != "sg" {
		t.Fatalf("session on %s, want sg", s2.Gateway)
	}
	_ = h.stop()
}

// The second look is one look, not a loop.
func TestSecondLookIsTheLast(t *testing.T) {
	h, _, s1 := onHK(t, 0, func(h *harness) { h.cfg.LookAgain = 100 * time.Millisecond })
	eventually(t, "the second look", func() bool { return h.looks("second look") == 1 })
	h.noSessionFor(time.Second) // six times as long as the wait for the second look
	if n := h.looks(""); n != 2 || h.logged("migration scheduled") || ended(s1, 0) {
		t.Fatalf("%d measurements after one new list, want 2: %q", n, h.measured())
	}
	_ = h.stop()
}

// The periodic refresh is a look of its own: none follows it. Neither does one
// follow an empty list: the agent keeps its old one, whose gateways may be the
// disabled ones.
func TestNoSecondLookWithoutANewList(t *testing.T) {
	t.Run("periodic", func(t *testing.T) {
		h, _ := newRegistryHarness(t, fakegw.Options{Gateways: []string{"hk", "sg"}},
			map[string]time.Duration{"hk": 100 * time.Millisecond, "sg": 90 * time.Millisecond})
		h.cfg.RefreshEvery, h.cfg.LookAgain = 400*time.Millisecond, 50*time.Millisecond
		h.start()
		_ = h.session()
		eventually(t, "three periodic refreshes", func() bool { return h.looks("periodic") >= 3 })
		if h.looks("second look") != 0 {
			t.Fatalf("a second look after a periodic refresh: %q", h.measured())
		}
		_ = h.stop()
	})
	t.Run("empty list", func(t *testing.T) {
		h, _ := newRegistryHarness(t, fakegw.Options{Gateways: []string{"hk", "sg"},
			Config: proto.NodeConfig{HeartbeatSec: 1, GatewaysRev: "r1"}},
			map[string]time.Duration{"hk": 50 * time.Millisecond, "sg": 60 * time.Millisecond})
		h.cfg.LookAgain = 50 * time.Millisecond
		h.start()
		s := h.session()
		h.c.SetActiveGateways([]string{})
		h.pushRev(s, "r2")
		eventually(t, "the empty list", func() bool { return h.logged("gateway list from the center is empty; staying") })
		h.noSessionFor(500 * time.Millisecond)
		if n := h.looks(""); n != 0 {
			t.Fatalf("%d measurements after an empty list: %q", n, h.measured())
		}
		_ = h.stop()
	})
}

// The reason for a move is gone when its time comes: the agent stays, keeps its
// session and goes on taking tasks.
func TestMoveIsDroppedWhenItsReasonIsGone(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		sg           time.Duration
		plan, gone   func(p *rttProber)
	}{
		{"no faster gateway any more", "a much faster gateway is listed", 10 * time.Millisecond,
			func(*rttProber) {}, func(p *rttProber) { p.set("sg", 95*time.Millisecond) }},
		{"the own gateway answers again", "gateway unreachable in the new measurement", 90 * time.Millisecond,
			func(p *rttProber) { p.drop("hk") }, func(p *rttProber) { p.set("hk", 100*time.Millisecond) }},
		{"the node's own line is down", "a much faster gateway is listed", 10 * time.Millisecond,
			func(*rttProber) {}, func(p *rttProber) { p.drop("hk"); p.drop("sg") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, p, s := onHKThen(t, tc.sg, tc.plan, func(h *harness) {
				h.cfg.SwitchMaxDelay, h.cfg.MigrateMaxDelay = 2*time.Second, 2*time.Second // half of it: 1 s
			})
			eventually(t, "a move is planned", func() bool { return h.logged("migration scheduled") })
			if !h.logged(tc.reason) {
				t.Fatalf("planned for another reason than %q: %q", tc.reason, h.measured())
			}
			tc.gone(p)
			eventually(t, "the move is dropped", func() bool { return h.logged("scheduled migration cancelled") })
			if h.looks("right before the move") != 1 {
				t.Fatalf("measurements: %q", h.measured())
			}
			h.noSessionFor(500 * time.Millisecond)
			if h.logged("migrating to another gateway") || ended(s, 0) {
				t.Fatal("the agent left although the reason was gone")
			}
			_ = s.SendTask(newTask("k1", proto.KindDNS, `{"name":"example.com"}`))
			f, err := s.WaitFor(ctx10(t), proto.TypeAck, "k1")
			if err != nil {
				t.Fatal(err)
			}
			if a, _ := proto.Payload[proto.Ack](f); !a.Accepted {
				t.Fatalf("a task after the dropped move: ack %+v, want accepted", a)
			}
			_ = h.stop()
		})
	}
}

// A move dropped at a bad moment is not lost: the second look finds the reason
// again.
func TestDroppedMoveIsLookedAtAgain(t *testing.T) {
	h, p, _ := onHK(t, 10*time.Millisecond, func(h *harness) {
		h.cfg.SwitchMaxDelay, h.cfg.LookAgain = time.Second, time.Second
	})
	eventually(t, "a move is planned", func() bool { return h.logged("migration scheduled") })
	p.drop("sg")
	eventually(t, "the move is dropped", func() bool { return h.logged("scheduled migration cancelled") })
	p.set("sg", 10*time.Millisecond)
	if s := h.sessionWithin(5 * time.Second); s.Gateway != "sg" {
		t.Fatalf("session on %s, want sg", s.Gateway)
	}
	if n := h.looks(""); n != 4 || h.looks("second look") != 1 || h.looks("right before the move") != 2 {
		t.Fatalf("%d measurements, want 4 (new list, before the move, second look, before the move): %q", n, h.measured())
	}
	_ = h.stop()
}

// A newer list comes while the agent looks again: the newer decision counts,
// not the one of the look.
func TestNewerListWinsOverTheSecondLook(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	h, _, s := onHK(t, 0, func(h *harness) {
		h.cfg.LookAgain = 200 * time.Millisecond
		inner := h.cfg.Prober
		h.cfg.Prober = func(ctx context.Context, c gwselect.Candidate) (time.Duration, error) {
			if c.ID == "sg" && c.Pin == "" && h.looks("new gateway list") > 0 {
				select {
				case started <- struct{}{}:
					<-release
				default:
				}
			}
			return inner(ctx, c)
		}
	})
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("no second look")
	}
	h.c.SetActiveGateways([]string{"sg"}) // hk leaves: a decision that needs no measurement
	h.pushRev(s, "r3")
	eventually(t, "the newest list", func() bool { return h.logCount("gateway list changed") == 2 })
	time.Sleep(300 * time.Millisecond) // the refresh fetches the list and hands its decision over
	close(release)
	eventually(t, "the move off the gateway that left", func() bool { return h.logged("gateway left the active list") })
	if s2 := h.sessionWithin(3 * time.Second); s2.Gateway != "sg" {
		t.Fatalf("session on %s, want sg", s2.Gateway)
	}
	_ = h.stop()
}

// Every measurement leaves one line with the values and the decision, and no
// address: neither a URL nor an IP address, also when a gateway does not answer.
func TestMeasurementsAreLoggedWithoutAddresses(t *testing.T) {
	h, p, _ := onHK(t, 10*time.Millisecond, func(h *harness) { h.cfg.SwitchMaxDelay = time.Second })
	p.set("sg/direct", 12*time.Millisecond)
	_ = h.sessionWithin(5 * time.Second)
	lines := h.measured()
	if len(lines) != 2 {
		t.Fatalf("%d lines, want 2 (new list, before the move): %q", len(lines), lines)
	}
	address := regexp.MustCompile(`://|\d+\.\d+\.\d+\.\d+|\[[0-9a-f:]+\]|:\d{4,5}\b`)
	for _, l := range lines {
		rtt := l[strings.Index(l, "rtt="):]
		for _, want := range []string{"sg=10ms", "hk=100ms", "sg/ip=", "hk/ip=none"} {
			if !strings.Contains(rtt, want) {
				t.Errorf("the line lacks %q: %s", want, l)
			}
		}
		if !strings.Contains(l, `decision="a much faster gateway is listed"`) || !strings.Contains(l, "gateway=hk") {
			t.Errorf("the line lacks the decision or the gateway: %s", l)
		}
		if a := address.FindString(l[strings.Index(l, "gateways measured"):]); a != "" {
			t.Errorf("the line has an address (%s): %s", a, l)
		}
	}
	_ = h.stop()
}
