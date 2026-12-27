package agent_test

import (
	"errors"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"go.cloud.me/test-agent/internal/fakegw"
	"go.cloud.me/test-agent/runtime/agent"
	"go.cloud.me/test-agent/runtime/upgrade"
)

// fullDisk makes the harness's saves of the upgrade state fail while full is set.
func fullDisk(h *harness) (full *atomic.Bool, tries *atomic.Int32) {
	full, tries = new(atomic.Bool), new(atomic.Int32)
	full.Store(true)
	h.cfg.SaveRetry = 100 * time.Millisecond
	h.cfg.SaveUpgrade = func(dir string, st upgrade.State) error {
		tries.Add(1)
		if full.Load() {
			return syscall.ENOSPC
		}
		return upgrade.SaveState(dir, st)
	}
	return full, tries
}

// A version that does not reach the center on a full disk is rolled back as soon
// as that can be saved.
func TestARollbackIsTriedAgain(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	bin := pendingV2(t, h, 200*time.Millisecond)
	h.c.RejectVersion("v2.0.0", true)
	full, _ := fullDisk(h)
	h.start()
	eventually(t, "a try that fails", func() bool { return h.logged("cannot roll back") })
	full.Store(false)
	if err := h.wait(10 * time.Second); !errors.Is(err, agent.ErrRestart) {
		t.Fatalf("Run = %v, want ErrRestart", err)
	}
	if st, _ := upgrade.LoadState(bin); st.Current == nil || st.Current.Version != "v1.0.0" || st.Report == nil || !st.IsBlocked("v2.0.0", time.Now()) {
		t.Fatalf("state = %+v", st)
	}
}

// When it never can, the agent restarts all the same: the launcher does not start
// the version again whose start it cannot count, and the one before runs.
func TestARollbackThatCannotBeSavedEndsTheVersion(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	bin := pendingV2(t, h, 200*time.Millisecond)
	h.c.RejectVersion("v2.0.0", true)
	fullDisk(h)
	h.start()
	if err := h.wait(10 * time.Second); !errors.Is(err, agent.ErrRestart) {
		t.Fatalf("Run = %v, want ErrRestart", err)
	}
	if st, _ := upgrade.LoadState(bin); st.Pending == nil {
		t.Fatalf("state = %+v", st)
	}
}

// A version that works stays, also when that cannot be saved for a while.
func TestAnUpgradeThatWorksIsConfirmedLater(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	bin := pendingV2(t, h, 200*time.Millisecond)
	full, tries := fullDisk(h)
	h.start()
	h.session()
	eventually(t, "more tries than a rollback gets", func() bool { return tries.Load() > 8 })
	select {
	case err := <-h.done:
		t.Fatalf("Run returned %v", err)
	default:
	}
	full.Store(false)
	eventually(t, "the upgrade confirmed", func() bool { st, _ := upgrade.LoadState(bin); return st.Pending == nil })
	if st, _ := upgrade.LoadState(bin); st.Current == nil || st.Current.Version != "v2.0.0" || st.Report != nil {
		t.Fatalf("state = %+v", st)
	}
	if err := h.stop(); err != nil {
		t.Fatal(err)
	}
}

// The launcher did not start the new version on a full disk: the version before
// serves, and restarts when there is room.
func TestAVersionHeldBackIsStartedLater(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	v1 := h.cfg.Self
	pendingV2(t, h, time.Minute)
	h.cfg.Self = v1
	full, tries := fullDisk(h)
	h.start()
	h.session()
	eventually(t, "tries", func() bool { return tries.Load() > 2 })
	select {
	case err := <-h.done:
		t.Fatalf("Run returned %v on a full disk", err)
	default:
	}
	full.Store(false)
	if err := h.wait(10 * time.Second); !errors.Is(err, agent.ErrRestart) {
		t.Fatalf("Run = %v, want ErrRestart", err)
	}
}
