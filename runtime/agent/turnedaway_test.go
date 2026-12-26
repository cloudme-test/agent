package agent_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"go.cloud.me/test-agent/internal/fakegw"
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

// A gateway that is full or busy (HTTP 503) says nothing against the new version: it gets more time, and stays.
func TestAnUpgradeTurnedAwayForNowIsNotRolledBack(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	const health = 500 * time.Millisecond
	bin := pendingV2(t, h, health)
	gw := h.c.Gateway("fallback")
	gw.SetDraining(true)
	h.start()
	eventually(t, "a second health window", func() bool { return h.logged("gets more time") })
	gw.SetDraining(false)
	h.session()
	eventually(t, "the upgrade confirmed", func() bool { st, _ := upgrade.LoadState(bin); return st.Pending == nil })
	if st, _ := upgrade.LoadState(bin); st.Current == nil || st.Current.Version != "v2.0.0" || st.Report != nil {
		t.Fatalf("state = %+v", st)
	}
	if err := h.stop(); err != nil {
		t.Fatal(err)
	}
}

// Its time is bounded all the same.
func TestAnUpgradeTurnedAwayForGoodIsRolledBack(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	const health = 400 * time.Millisecond
	bin := pendingV2(t, h, health)
	h.c.Gateway("fallback").SetDraining(true)
	start := time.Now()
	h.start()
	if err := h.wait(20 * time.Second); !errors.Is(err, agent.ErrRestart) {
		t.Fatalf("Run = %v, want ErrRestart", err)
	}
	if d := time.Since(start); d < 4*health {
		t.Errorf("rolled back after %v, before its %v were over", d, 5*health)
	}
	if st, _ := upgrade.LoadState(bin); st.Current == nil || st.Current.Version != "v1.0.0" || st.Report == nil || st.Report.Reason != "no_welcome" {
		t.Fatalf("state = %+v", st)
	}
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
