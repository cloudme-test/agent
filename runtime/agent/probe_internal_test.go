package agent

import (
	"testing"
	"time"

	"go.cloud.me/test-agent/internal/awaketest"
	"go.cloud.me/test-agent/proto"
)

// What a gateway's answers do to its place in the schedule.
func TestProbeTurns(t *testing.T) {
	now := time.Now()
	rand := 0.0
	a := &agent{c: Config{Now: func() time.Time { return now }, Awake: awaketest.New(), Rand: func() float64 { return rand },
		ProbeEvery: 6 * time.Hour, ProbeRetry: 15 * time.Minute, ProbeSettle: 5 * time.Minute}}
	a.boot.Gateways = []proto.GatewayInfo{{ID: "hk"}}
	// next probes hk, which takes 10 s, and says when it is due after that.
	next := func(accepted bool) time.Duration {
		t.Helper()
		if due, _ := a.dueProbes(); len(due) != 1 || !a.claimProbe("hk") {
			t.Fatalf("not due: %+v", a.probeNext)
		}
		if a.claimProbe("hk") {
			t.Fatal("claimed twice")
		}
		now = now.Add(10 * time.Second)
		if due, _ := a.dueProbes(); len(due) != 0 {
			t.Fatal("due for a second loop while the probe goes on")
		}
		a.probeDone("hk", accepted)
		_, wait := a.dueProbes()
		now = now.Add(wait)
		return wait
	}
	for i, want := range []time.Duration{15 * time.Minute, 30 * time.Minute, time.Hour, 2 * time.Hour, 4 * time.Hour, 6 * time.Hour, 6 * time.Hour} {
		if d := next(false); d != want {
			t.Errorf("after failure %d: due in %v, want %v", i+1, d, want)
		}
	}
	for range 2 {
		if d := next(true); d != 6*time.Hour {
			t.Errorf("after an accepted probe: due in %v", d)
		}
		if d := next(false); d != 6*time.Hour {
			t.Errorf("after a failure later on: due in %v", d)
		}
	}
	a.probeNext = nil
	next(false)
	if d := next(true); d != 6*time.Hour {
		t.Errorf("accepted at the second try: due in %v", d)
	}
	rand = 1
	a.probeNext = nil
	if d := next(false); d != 18*time.Minute {
		t.Errorf("the longest first wait is %v", d)
	}
	if d := next(true); d != 6*time.Hour { // 7.2 h, of which dueProbes gives a period at most
		t.Errorf("due in %v", d)
	}
}

// The wait after a welcome: never so short that a process which ends at once probes.
func TestProbeSettle(t *testing.T) {
	for r, want := range map[float64]time.Duration{0: time.Minute, 0.5: 3 * time.Minute, 1: 5 * time.Minute} {
		a := &agent{c: Config{Rand: func() float64 { return r }, ProbeSettle: 5 * time.Minute}}
		if d := a.probeSettle().Round(time.Millisecond); d != want {
			t.Errorf("Rand %v: %v, want %v", r, d, want)
		}
		a.c.ProbeSettle = -1
		if d := a.probeSettle(); d != 0 {
			t.Errorf("no wait: %v", d)
		}
	}
}
