package agent_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"go.cloud.me/test-agent/internal/awaketest"
	"go.cloud.me/test-agent/internal/fakegw"
	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/agent"
	"go.cloud.me/test-agent/runtime/upgrade"
)

// pendingV2 makes the harness's agent a freshly installed v2.0.0 that waits for its welcome.
func pendingV2(t *testing.T, h *harness, health time.Duration) (bin string) {
	t.Helper()
	bin = h.cfg.Profile.BinDir
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	v1, v2 := h.cfg.Self, filepath.Join(bin, upgrade.BinaryPrefix+"v2.0.0")
	if err := os.WriteFile(v2, []byte("#!/bin/sh\necho v2.0.0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := upgrade.SaveState(bin, upgrade.State{Format: 1, Current: &upgrade.Binary{Version: "v2.0.0", Path: v2}, Previous: &v1,
		Pending: &upgrade.Pending{Version: "v2.0.0", FromVersion: "v1.0.0", DeadlineUnixMs: time.Now().Add(time.Hour).UnixMilli()}}); err != nil {
		t.Fatal(err)
	}
	h.cfg.Self, h.cfg.Settings.UpgradeHealth = upgrade.Binary{Version: "v2.0.0", Path: v2}, health
	return bin
}

// watched runs the health windows by hand, so that a test does not depend on how fast
// the host is: a step of a window passes when the test says so.
type watched struct {
	*harness
	bin   string
	steps chan int
}

// watchedV2 is a pendingV2 whose window is an hour: after a round the agent tries again
// a quarter of it later, which no test waits for.
func watchedV2(t *testing.T, h *harness) *watched {
	w := &watched{h, pendingV2(t, h, time.Hour), make(chan int)}
	h.cfg.BackoffMin, h.cfg.BackoffMax = time.Hour, time.Hour
	h.cfg.HealthStep = func(ctx context.Context, d time.Duration) time.Duration {
		select {
		case n := <-w.steps:
			return time.Duration(n) * d
		case <-ctx.Done():
			return 0
		}
	}
	return w
}

// pass lets n steps pass, each of which took long times as long as it should have.
func (w *watched) pass(n, long int) {
	w.t.Helper()
	for i := range n {
		select {
		case w.steps <- long:
		case <-time.After(10 * time.Second):
			w.t.Fatalf("nobody waits for step %d of %d: the window was over before", i+1, n)
		}
	}
}

const window = 20 // steps

// attempt waits until an attempt to connect has ended from now on, and what it said is
// known: the next one has ended too.
func (w *watched) attempt() {
	w.t.Helper()
	before := w.logCount("session ended")
	eventually(w.t, "an attempt", func() bool { return w.logCount("session ended") > before+2 })
}

func (w *watched) moreTime(n int) {
	w.t.Helper()
	eventually(w.t, "one more window", func() bool { return w.logCount("the new version gets more time") == n })
}

func (w *watched) rolledBack() {
	w.t.Helper()
	if err := w.wait(20 * time.Second); !errors.Is(err, agent.ErrRestart) {
		w.t.Fatalf("Run = %v, want ErrRestart", err)
	}
	if st, _ := upgrade.LoadState(w.bin); st.Current == nil || st.Current.Version != "v1.0.0" || st.Report == nil || st.Report.Reason != "no_welcome" {
		w.t.Fatalf("state = %+v", st)
	}
}

// round waits until the agent has tried every gateway once and waits for the next round.
func (w *watched) round() {
	w.t.Helper()
	eventually(w.t, "the end of a round", func() bool { return w.status().Phase == "waiting" })
}

// quick lets the agent try again and again.
func (w *watched) quick() *watched {
	w.cfg.BackoffMin, w.cfg.BackoffMax = 10*time.Millisecond, 50*time.Millisecond
	return w
}

// A gateway that is full or busy (HTTP 503) says nothing against the new version: it gets more time, and stays.
func TestAnUpgradeTurnedAwayForNowIsNotRolledBack(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	w := watchedV2(t, h).quick()
	gw := h.c.Gateway("fallback")
	gw.SetDraining(true)
	h.start()
	w.attempt()
	w.pass(window, 1)
	w.moreTime(1)
	gw.SetDraining(false)
	h.session()
	eventually(t, "the upgrade confirmed", func() bool { st, _ := upgrade.LoadState(w.bin); return st.Pending == nil })
	if st, _ := upgrade.LoadState(w.bin); st.Current == nil || st.Current.Version != "v2.0.0" || st.Report != nil {
		t.Fatalf("state = %+v", st)
	}
	if err := h.stop(); err != nil {
		t.Fatal(err)
	}
}

// Its time is bounded all the same: five windows.
func TestAnUpgradeTurnedAwayForGoodIsRolledBack(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	w := watchedV2(t, h).quick()
	h.c.Gateway("fallback").SetDraining(true)
	h.start()
	for n := 1; n <= 4; n++ {
		w.attempt()
		w.pass(window, 1)
		w.moreTime(n)
	}
	w.attempt()
	w.pass(window, 1)
	w.rolledBack()
}

// A version that cannot connect goes back after one window, whether it is refused, nobody
// answers or none of its attempts ever ends.
func TestAnUpgradeThatCannotConnectIsRolledBackAfterOneWindow(t *testing.T) {
	for name, center := range map[string]string{"refused": "", "nobody answers": "127.0.0.1:1", "nothing ends": blackhole(t)} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, fakegw.Options{})
			w := watchedV2(t, h)
			h.c.Gateway("fallback").SetRefuse(proto.CodeAuthFailed)
			if center != "" {
				h.cfg.Settings.CenterURL, h.cfg.Settings.FallbackURL = "https://"+center, "wss://"+center+"/v1/ws"
			}
			h.start()
			if center == "" {
				w.round()
			}
			w.pass(window, 1)
			w.rolledBack()
			if h.logged("gets more time") {
				t.Error("it got more time")
			}
		})
	}
}

// A window in which no attempt ended, since the agent waited for the disk, does not count
// against a version the gateways had turned away before it. A second one does.
func TestAWindowWithoutAnAttempt(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	w := watchedV2(t, h)
	h.c.Gateway("fallback").SetDraining(true)
	h.start()
	w.round() // the next one begins in 15 minutes
	w.pass(window, 1)
	w.moreTime(1)
	w.pass(window, 1)
	w.moreTime(2)
	if !h.logged("no attempt to connect has ended meanwhile") {
		t.Error("no word about it")
	}
	w.pass(window, 1)
	w.rolledBack()
}

// A process that stood still, on a host that froze it, has not tried anything meanwhile.
func TestAStandstillIsNoPartOfAWindow(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	w := watchedV2(t, h)
	h.cfg.Settings.CenterURL, h.cfg.Settings.FallbackURL = "https://127.0.0.1:1", "wss://127.0.0.1:1/v1/ws"
	h.start()
	w.pass(2, 1000) // each fifty windows long, and each counts for two steps
	w.pass(window-4, 1)
	w.rolledBack() // it had the rest of its window, and cannot connect
}

// Another gateway asks for a long wait in the same round: the busy one is tried again
// within the window all the same. Without a busy one the wait holds.
func TestABusyGatewayIsTriedAgainBesideOneThatRefuses(t *testing.T) {
	for _, busy := range []bool{true, false} {
		h := newHarness(t, fakegw.Options{Gateways: []string{"hk", "eu"}})
		w := watchedV2(t, h).quick()
		h.cfg.Settings.UpgradeHealth, h.cfg.LongWait = 400*time.Millisecond, time.Hour
		h.c.Gateway("hk").SetDraining(busy)
		if !busy {
			h.c.Gateway("hk").SetRefuse(proto.CodeAuthFailed)
		}
		h.c.Gateway("eu").SetRefuse(proto.CodeAuthFailed)
		h.c.Gateway("fallback").SetRefuse(proto.CodeAuthFailed)
		h.start()
		w.round()
		first := h.c.Gateway("eu").Handshakes()
		if busy {
			eventually(t, "two more rounds", func() bool { return h.c.Gateway("eu").Handshakes() >= first+2 })
		} else if time.Sleep(time.Second); h.c.Gateway("eu").Handshakes() != first {
			t.Error("tried again within the wait the gateways asked for")
		}
		if err := h.stop(); err != nil {
			t.Fatal(err)
		}
	}
}

// A phone in Doze is woken for every round, so the gateways turn it away in every window;
// the time it is asleep is in none of them. A version that cannot connect goes back there too.
func TestAnUpgradeOnAPhoneInDoze(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	w := watchedV2(t, h)
	phone := awaketest.New()
	h.cfg.Awake = phone
	gw := h.c.Gateway("fallback")
	gw.SetDraining(true)
	h.start()
	w.round()
	for n := 1; n <= 3; n++ {
		phone.Sleep(8 * time.Hour)
		tried := h.logCount("session ended")
		eventually(t, "a round after an alarm", func() bool { phone.Ring(); return h.logCount("session ended") > tried+2 })
		w.pass(window, 1)
		w.moreTime(n)
	}
	if h.logged("no attempt to connect has ended meanwhile") {
		t.Error("a window without an attempt")
	}
	gw.SetDraining(false)
	eventually(t, "the upgrade confirmed", func() bool {
		phone.Ring()
		st, _ := upgrade.LoadState(w.bin)
		return st.Pending == nil && st.Report == nil
	})
	if err := h.stop(); err != nil {
		t.Fatal(err)
	}

	h = newHarness(t, fakegw.Options{})
	w = watchedV2(t, h)
	h.cfg.Awake = phone
	h.cfg.Settings.CenterURL, h.cfg.Settings.FallbackURL = "https://127.0.0.1:1", "wss://127.0.0.1:1/v1/ws"
	h.start()
	phone.Sleep(8 * time.Hour)
	w.pass(window, 1)
	w.rolledBack()
}

// The new version is told to stop before its welcome (a phone that goes to Wi-Fi, a changed setting): that start does not
// count as a crash, and the launcher, which may be an old one, is given time for the next.
func TestAnUpgradeToldToStopIsNotCountedAsACrash(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	bin := pendingV2(t, h, time.Minute)
	st, _ := upgrade.LoadState(bin)
	st.Pending.Starts, st.Pending.DeadlineUnixMs = 2, time.Now().Add(3*time.Minute).UnixMilli()
	if err := upgrade.SaveState(bin, st); err != nil {
		t.Fatal(err)
	}
	h.c.Gateway("fallback").SetDraining(true)
	h.start()
	eventually(t, "turned away", func() bool { return h.status().LastError != "" })
	if err := h.stop(); err != nil {
		t.Fatal(err)
	}
	st, _ = upgrade.LoadState(bin)
	if st.Pending == nil || st.Pending.Starts != 1 || time.Until(time.UnixMilli(st.Pending.DeadlineUnixMs)) < 24*time.Hour {
		t.Fatalf("pending = %+v", st.Pending)
	}
}
