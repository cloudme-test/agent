//go:build darwin || cmt_android

package agent_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"go.cloud.me/test-agent/internal/awaketest"
	"go.cloud.me/test-agent/internal/fakegw"
	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/upgrade"
)

// sleeper is a harness on a computer that sleeps, with waits so long that only a
// sleep can explain a session soon after the last one.
func sleeper(t *testing.T) (*harness, awaketest.Computer) {
	pc := awaketest.NewComputer()
	pc.Sleep(5 * time.Hour) // before the agent started
	h := newHarness(t, fakegw.Options{Config: proto.NodeConfig{HeartbeatSec: 300}})
	h.cfg.Awake = pc
	h.cfg.BackoffMin, h.cfg.BackoffMax, h.cfg.ReconnectSpread, h.cfg.LongWait = time.Hour, time.Hour, time.Hour, time.Hour
	return h, pc
}

func (h *harness) noSession(d time.Duration, when string) {
	h.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	if _, err := h.c.NextSession(ctx); err == nil {
		h.t.Fatalf("a session %s", when)
	}
}

// After a sleep the agent leaves the connection, dead or not, and makes a new one
// at once, whatever it was doing: in a session, or waiting after one that ended.
func TestTheAgentConnectsAgainAfterASleep(t *testing.T) {
	h, pc := sleeper(t)
	h.start()
	s := h.session()
	for range 2 { // in a session
		start := time.Now()
		pc.Sleep(time.Hour)
		next := h.session()
		if d := time.Since(start); d > 5*time.Second {
			t.Errorf("connected again %v after waking up", d)
		}
		select {
		case <-s.Done():
		case <-time.After(5 * time.Second):
			t.Error("the old connection is still there")
		}
		s = next
	}
	eventually(t, "connected", func() bool { st := h.status(); return st.Connected && st.LastError == "" })
	if n := h.logCount("the computer was asleep, connecting again"); n != 2 {
		t.Errorf("%d sleeps in the log, want 2", n)
	}

	s.Close() // now the agent waits out its hour
	eventually(t, "the wait", func() bool { return h.status().Phase == "waiting" })
	h.noSession(1500*time.Millisecond, "while the agent waits, awake")
	pc.Sleep(time.Minute)
	h.session()
	if err := h.stop(); err != nil {
		t.Fatal(err)
	}
}

// A wait the gateway asked for holds over a sleep, which counts as waited.
func TestALongWaitHoldsOverASleep(t *testing.T) {
	h, pc := sleeper(t)
	h.start()
	if err := h.session().SendError(proto.CodeDuplicateSession, "another one"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the wait", func() bool { return h.status().Phase == "waiting" })
	pc.Sleep(30 * time.Minute)
	h.noSession(2500*time.Millisecond, "after half of the wait")
	pc.Sleep(31 * time.Minute)
	h.session()
	if err := h.stop(); err != nil {
		t.Fatal(err)
	}
}

// A window in which the computer slept says nothing about the new version.
func TestASleepIsNoReasonToRollBack(t *testing.T) {
	h, pc := sleeper(t)
	const health = 1500 * time.Millisecond
	bin := pendingV2(t, h, health)
	h.c.Gateway("fallback").SetDraining(true)
	h.cfg.BackoffMin, h.cfg.BackoffMax = 50*time.Millisecond, 50*time.Millisecond
	h.start()
	for start := time.Now(); time.Since(start) < 9*health; time.Sleep(200 * time.Millisecond) { // longer than all the windows it would get
		pc.Sleep(time.Minute)
	}
	if st, _ := upgrade.LoadState(bin); st.Pending == nil || st.Report != nil {
		t.Fatalf("rolled back while the computer slept again and again: %+v, %+v", st, st.Report)
	}
	h.c.Gateway("fallback").SetDraining(false)
	h.session()
	eventually(t, "the upgrade confirmed", func() bool { st, _ := upgrade.LoadState(bin); return st.Pending == nil && st.Report == nil })
	if err := h.stop(); err != nil {
		t.Fatal(err)
	}
}

// A Mac that goes to sleep right after the upgrade: the window begins anew when it wakes
// up, and what it says then counts as always.
func TestASleepRightAfterTheUpgrade(t *testing.T) {
	h, pc := newHarness(t, fakegw.Options{}), awaketest.NewComputer()
	w := watchedV2(t, h)
	h.cfg.Awake = pc
	h.cfg.Settings.CenterURL, h.cfg.Settings.FallbackURL = "https://127.0.0.1:1", "wss://127.0.0.1:1/v1/ws"
	h.start()
	for range 3 {
		w.pass(1, 1)
		pc.Sleep(8 * time.Hour)
		w.pass(window-1, 1)
	}
	w.pass(window, 1) // awake, and it cannot connect
	w.rolledBack()
	if h.logged("gets more time") {
		t.Error("one of the five windows is used up")
	}
}

// A download cut off by a sleep is given up, not held against the version: the
// same offer is taken in the next session.
func TestADownloadCutOffByASleepIsTakenUpAgain(t *testing.T) {
	h, pc := sleeper(t)
	up := h.offer("v1.1.0")
	release := h.c.HoldDownloads()
	defer release()
	h.start()
	s := h.session()
	if err := s.Send(proto.TypeUpgrade, up); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the download", func() bool { return h.c.Downloads("agent-v1.1.0") > 0 })
	pc.Sleep(time.Hour)
	eventually(t, "the download given up", func() bool { return h.logged("slept during the download of an upgrade") })
	release()
	s = h.session()
	if r := s.Hello.LastUpgrade; r != nil {
		t.Errorf("reported as a failure: %+v", r)
	}
	if err := s.Send(proto.TypeUpgrade, up); err != nil {
		t.Fatal(err)
	}
	if err := h.wait(20 * time.Second); err == nil {
		t.Error("the upgrade was not installed")
	}
	if st, _ := upgrade.LoadState(h.cfg.Profile.BinDir); st.Current == nil || st.Current.Version != "v1.1.0" {
		t.Errorf("state %+v", st)
	}
}

// The center does not wait for a result while the computer sleeps: one that was not
// confirmed before is not sent any more after a night.
func TestAResultExpiresInASleep(t *testing.T) {
	pc := awaketest.NewComputer()
	pc.Sleep(5 * time.Hour)
	h := newHarness(t, fakegw.Options{NoResultAck: true, Config: proto.NodeConfig{HeartbeatSec: 300}})
	h.cfg.Awake = pc
	h.start()
	s := h.session()
	if err := s.SendTask(newTask("k1", proto.KindDNS, `{"name":"example.com"}`)); err != nil { // deadline: 1 minute from now
		t.Fatal(err)
	}
	if _, err := s.WaitFor(ctx10(t), proto.TypeResult, "k1"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "result kept", func() bool { return h.status().BufferedResults == 1 })
	pc.Sleep(5 * time.Minute)
	s = h.session()
	if !slices.Equal(s.Hello.BufferedTasks, []string{"k1"}) {
		t.Fatalf("after a nap: hello.buffered_tasks = %v", s.Hello.BufferedTasks)
	}
	pc.Sleep(8 * time.Hour)
	s = h.session()
	if len(s.Hello.BufferedTasks) != 0 {
		t.Fatalf("after a night: hello.buffered_tasks = %v", s.Hello.BufferedTasks)
	}
	if err := h.stop(); err != nil {
		t.Fatal(err)
	}
}

// The time a computer sleeps counts for the period of the probes: one that is awake
// for a few hours a day would else be probed days late.
func TestTheTimeAsleepCountsForTheProbes(t *testing.T) {
	h, pc := newProbeHarness(t, "hk"), awaketest.NewComputer()
	h.cfg.Awake, h.cfg.ProbeEvery = pc, 6*time.Hour
	hk := h.c.Gateway("hk")
	h.start()
	h.session()
	eventually(t, "the first probe", func() bool { return len(hk.Probes()) == 1 })
	for i, d := range []time.Duration{3 * time.Hour, 3 * time.Hour, time.Hour} { // 6.6 h with Rand 0.5
		if n := len(hk.Probes()); n != 1 {
			t.Fatalf("%d probes after %d sleeps", n, i)
		}
		pc.Sleep(d)
		h.session()
		time.Sleep(300 * time.Millisecond)
	}
	eventually(t, "the second probe", func() bool { return len(hk.Probes()) == 2 })
	if err := h.stop(); err != nil {
		t.Fatal(err)
	}
}
