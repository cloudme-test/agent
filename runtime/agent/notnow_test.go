package agent_test

import (
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"go.cloud.me/test-agent/internal/fakegw"
	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/agent"
	"go.cloud.me/test-agent/runtime/upgrade"
)

// routerWaits makes the agent one that would not be started again until free is set.
func (h *harness) routerWaits() (free *atomic.Bool) {
	free = new(atomic.Bool)
	h.cfg.NotNow = func() error {
		if free.Load() {
			return nil
		}
		return errors.New("restart the router")
	}
	return free
}

// An upgrade that waits for a restart of the router: the node stays connected, the owner reads
// why in the status, also after a new welcome, the center hears it, and the upgrade is taken as
// soon as it can be.
func TestAnUpgradeThatWaitsForTheRouterIsExplained(t *testing.T) {
	const note = "the upgrade waits: restart the router"
	h := newHarness(t, fakegw.Options{})
	free := h.routerWaits()
	up := h.offer("v2.0.0")
	h.c.SetPushUpgrade(&up)
	h.start()
	_ = h.session()
	eventually(t, "the waiting upgrade explained", func() bool { st := h.status(); return st.Connected && st.LastError == note })

	_, st := h.dropAndReconnect()
	if st.LastError != note {
		t.Errorf("after a new welcome: %q", st.LastError)
	}
	h.holdsLastError(note, 300*time.Millisecond)
	if n := h.c.Downloads("agent-v2.0.0"); n != 0 {
		t.Errorf("%d downloads", n)
	}
	free.Store(true)
	fb := h.c.Gateway("fallback")
	if err := fb.SetDown(true); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the node disconnected", func() bool { return !h.status().Connected })
	if err := fb.SetDown(false); err != nil {
		t.Fatal(err)
	}
	s := h.session()
	if r := s.Hello.LastUpgrade; r == nil || r.Outcome != proto.UpgradeFailed || r.Reason != "router_restart" || r.ToVersion != "v2.0.0" {
		t.Errorf("the center is told %+v", r)
	}
	if err := h.wait(20 * time.Second); !errors.Is(err, agent.ErrRestart) {
		t.Fatalf("Run = %v, want a restart into the new version", err)
	}
}

// A new version that does not reach the center stays while the agent would not be started
// again, and is rolled back as soon as it would be.
func TestANewVersionIsJudgedWhenTheRouterIsBack(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	bin := h.cfg.Profile.BinDir
	v2 := filepath.Join(bin, upgrade.BinaryPrefix+"v2.0.0")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(v2, []byte("#!/bin/sh\necho v2.0.0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	v1 := h.cfg.Self
	if err := upgrade.SaveState(bin, upgrade.State{Format: 1, Current: &upgrade.Binary{Version: "v2.0.0", Path: v2}, Previous: &v1,
		Pending: &upgrade.Pending{Version: "v2.0.0", FromVersion: "v1.0.0", DeadlineUnixMs: time.Now().Add(time.Hour).UnixMilli()}}); err != nil {
		t.Fatal(err)
	}
	h.c.RejectVersion("v2.0.0", true)
	h.cfg.Self = upgrade.Binary{Version: "v2.0.0", Path: v2}
	h.cfg.Settings.UpgradeHealth, h.cfg.SaveRetry = 300*time.Millisecond, 50*time.Millisecond
	free := h.routerWaits()
	h.start()
	eventually(t, "the verdict put off", func() bool { return h.logCount("but stays: the agent would not be started again now") == 1 })
	time.Sleep(500 * time.Millisecond)
	select {
	case err := <-h.done:
		t.Fatalf("Run = %v while the agent would not be started again", err)
	default:
	}
	if st, _ := upgrade.LoadState(bin); st.Pending == nil || st.Current == nil || st.Current.Version != "v2.0.0" {
		t.Fatalf("state = %+v", st)
	}
	free.Store(true)
	if err := h.wait(10 * time.Second); !errors.Is(err, agent.ErrRestart) {
		t.Fatalf("Run = %v, want a restart into the version before", err)
	}
	if st, _ := upgrade.LoadState(bin); st.Current == nil || st.Current.Version != "v1.0.0" || st.Report == nil || st.Report.Reason != "no_welcome" {
		t.Fatalf("state = %+v", st)
	}
}

// Below the center's minimum version the node stays offline; the status says why no upgrade could
// be installed.
func TestTheMinimumVersionDoesNotHideWhyTheUpgradeWaits(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	h.routerWaits()
	up := h.offer("v2.0.0")
	h.c.SetBootstrapUpgrade(&up, "v2.0.0")
	h.start()
	const want = "agent v1.0.0 is older than the minimum version v2.0.0 and no upgrade could be installed: the upgrade waits: restart the router"
	eventually(t, "both reasons in the status", func() bool { return h.status().LastError == want })
	_ = h.stop()
}
