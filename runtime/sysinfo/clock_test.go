package sysinfo

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

var errSyncProbe = errors.New("adjtimex: operation not permitted")

// A kernel sync check that itself fails (EPERM from seccomp, ENOSYS, a
// sandbox) cannot be fixed by waiting, so WaitClock stops requiring sync and
// only keeps checking the floor.
func TestWaitClockSyncErrorStopsRequiringSync(t *testing.T) {
	floor := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	good := func() time.Time { return floor.Add(time.Hour) }
	calls := 0
	broken := func() (bool, error) { calls++; return false, errSyncProbe }

	start := time.Now()
	err := WaitClock(context.Background(), ClockOptions{Floor: floor, RequireSync: true, Synced: broken, Now: good,
		Poll: time.Millisecond, MaxWait: 5 * time.Second})
	if err != nil {
		t.Fatalf("clock above floor with a broken sync check: %v", err)
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("returned after %v, want well before MaxWait", d)
	}
	if calls != 1 {
		t.Fatalf("Synced called %d times, want 1 (not required after the first error)", calls)
	}

	// The floor is still enforced: the clock is set late, the broken check is
	// not consulted again, and the wait ends as soon as the floor is reached.
	calls = 0
	nowCalls := 0
	late := func() time.Time {
		nowCalls++
		if nowCalls <= 3 {
			return time.Unix(0, 0)
		}
		return good()
	}
	if err := WaitClock(context.Background(), ClockOptions{Floor: floor, RequireSync: true, Synced: broken, Now: late,
		Poll: time.Millisecond, MaxWait: 5 * time.Second}); err != nil {
		t.Fatalf("clock set later with a broken sync check: %v", err)
	}
	if calls != 1 {
		t.Fatalf("Synced called %d times, want 1", calls)
	}
}

func TestWaitClockSyncErrorBelowFloorExplains(t *testing.T) {
	floor := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	epoch := func() time.Time { return time.Unix(0, 0).UTC() }
	broken := func() (bool, error) { return false, errSyncProbe }

	err := WaitClock(context.Background(), ClockOptions{Floor: floor, RequireSync: true, Synced: broken, Now: epoch,
		Poll: time.Millisecond, MaxWait: 30 * time.Millisecond})
	if !errors.Is(err, ErrClockUnsynced) {
		t.Fatalf("err = %v, want it to match ErrClockUnsynced", err)
	}
	if !errors.Is(err, errSyncProbe) {
		t.Errorf("err = %v, want the sync error to stay reachable with errors.Is", err)
	}
	for _, want := range []string{errSyncProbe.Error(), "1970-01-01", "2026-12-01"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("err = %q, want it to mention %q", err, want)
		}
	}
}

func TestWaitClockUnsyncedTimeoutExplains(t *testing.T) {
	floor := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	good := func() time.Time { return floor.Add(time.Hour) }
	never := func() (bool, error) { return false, nil }

	err := WaitClock(context.Background(), ClockOptions{Floor: floor, RequireSync: true, Synced: never, Now: good,
		Poll: time.Millisecond, MaxWait: 30 * time.Millisecond})
	if !errors.Is(err, ErrClockUnsynced) {
		t.Fatalf("err = %v, want it to match ErrClockUnsynced", err)
	}
	if !strings.Contains(err.Error(), "unsynced") {
		t.Errorf("err = %q, want it to say the kernel reports unsynced", err)
	}
	if strings.Contains(err.Error(), "before floor") {
		t.Errorf("err = %q: the clock is above the floor, it must not blame the floor", err)
	}

	// Below the floor with a working sync check: blame the floor only.
	epoch := func() time.Time { return time.Unix(0, 0).UTC() }
	yes := func() (bool, error) { return true, nil }
	err = WaitClock(context.Background(), ClockOptions{Floor: floor, RequireSync: true, Synced: yes, Now: epoch,
		Poll: time.Millisecond, MaxWait: 30 * time.Millisecond})
	if !errors.Is(err, ErrClockUnsynced) || !strings.Contains(err.Error(), "before floor") {
		t.Fatalf("below floor: err = %v, want ErrClockUnsynced mentioning the floor", err)
	}
	if strings.Contains(err.Error(), "unsynced") {
		t.Errorf("err = %q: the kernel says synced, it must not blame sync", err)
	}
}

func TestWaitClock(t *testing.T) {
	floor := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	good := func() time.Time { return floor.Add(time.Hour) }
	synced := func() (bool, error) { return true, nil }
	if err := WaitClock(context.Background(), ClockOptions{Floor: floor, RequireSync: true, Synced: synced,
		Now: good, MaxWait: time.Second}); err != nil {
		t.Fatalf("good clock: %v", err)
	}

	calls := 0
	late := func() time.Time { // 1970 for three polls, then real time
		calls++
		if calls <= 3 {
			return time.Unix(0, 0)
		}
		return good()
	}
	if err := WaitClock(context.Background(), ClockOptions{Floor: floor, Now: late, Poll: time.Millisecond,
		MaxWait: 5 * time.Second}); err != nil || calls < 4 {
		t.Fatalf("clock set later: err=%v calls=%d", err, calls)
	}

	never := func() (bool, error) { return false, nil }
	err := WaitClock(context.Background(), ClockOptions{Floor: floor, RequireSync: true, Synced: never, Now: good,
		Poll: time.Millisecond, MaxWait: 30 * time.Millisecond})
	if !errors.Is(err, ErrClockUnsynced) {
		t.Fatalf("never synced: %v", err)
	}
	if err := WaitClock(context.Background(), ClockOptions{Floor: floor, RequireSync: false, Synced: never, Now: good,
		MaxWait: time.Second}); err != nil {
		t.Fatalf("servers do not wait for sync: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := WaitClock(ctx, ClockOptions{Floor: floor, RequireSync: true, Synced: never, Now: good,
		Poll: time.Millisecond, MaxWait: time.Hour}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
}

func TestClockFloor(t *testing.T) {
	if !ClockFloor(time.Time{}).Equal(MinPlausible) {
		t.Fatal("zero build time must give MinPlausible")
	}
	b := MinPlausible.Add(30 * 24 * time.Hour)
	if !ClockFloor(b).Equal(b.Add(-24 * time.Hour)) {
		t.Fatal("newer build must raise the floor")
	}
}

// A mistaken -X version.BuildUnix (milliseconds instead of seconds, or any
// other absurd value) must not become the floor, or every router would wait
// the full ClockWait on each start.
func TestClockFloorIgnoresImplausibleBuildTimes(t *testing.T) {
	oneYear := MinPlausible.AddDate(1, 0, 0)
	if got := ClockFloor(oneYear); !got.Equal(oneYear.Add(-24 * time.Hour)) {
		t.Fatalf("build one year after MinPlausible: floor = %v, want build-24h", got)
	}
	// A build time before MinPlausible (an old firmware) cannot lower the floor.
	if got := ClockFloor(MinPlausible.Add(-100 * 24 * time.Hour)); !got.Equal(MinPlausible) {
		t.Fatalf("old build: floor = %v, want MinPlausible", got)
	}
	// The 50-year limit itself: exactly at it is believed, one second later is not.
	limit := MinPlausible.AddDate(50, 0, 0)
	if got := ClockFloor(limit); !got.Equal(limit.Add(-24 * time.Hour)) {
		t.Fatalf("build at the 50-year limit: floor = %v, want build-24h", got)
	}
	if got := ClockFloor(limit.Add(time.Second)); !got.Equal(MinPlausible) {
		t.Fatalf("build just past the limit: floor = %v, want MinPlausible", got)
	}
	// Year 3000, and a millisecond timestamp read as seconds (year ~57000).
	for name, build := range map[string]time.Time{
		"year 3000":            time.Date(3000, 1, 1, 0, 0, 0, 0, time.UTC),
		"milliseconds as secs": time.Unix(MinPlausible.UnixMilli()+3600*1000, 0),
		"year 36000":           time.Unix(1<<40, 0),
	} {
		if got := ClockFloor(build); !got.Equal(MinPlausible) {
			t.Errorf("%s: floor = %v, want MinPlausible", name, got)
		}
	}
}

// KernelSynced must be a pure query: adjtimex with Modes == 0 needs no
// privilege. If it ever tried to adjust the clock, an unprivileged test
// container would get EPERM.
func TestKernelSyncedIsReadOnlyQuery(t *testing.T) {
	_, err := KernelSynced()
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		if err == nil {
			t.Fatal("a system that is not asked must not pass for synced")
		}
		return
	}
	if errors.Is(err, syscall.EPERM) {
		t.Fatalf("KernelSynced got EPERM: it must be a read-only query that needs no CAP_SYS_TIME (or the sandbox's seccomp blocks even read-only adjtimex): %v", err)
	}
	if err != nil {
		t.Fatalf("KernelSynced: %v", err)
	}
}

// Confirm (the center's time on routers) stands in for the kernel's NTP flag: a yes ends
// the wait at once; it is not asked below the floor, nor when the kernel reports sync,
// nor more often than ConfirmEvery; a no or an error leaves the wait as it was, and the
// timeout says why.
func TestWaitClockConfirm(t *testing.T) {
	floor := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	good := func() time.Time { return floor.Add(time.Hour) }
	unsynced := func() (bool, error) { return false, nil }
	synced := func() (bool, error) { return true, nil }

	// a yes right away
	calls := 0
	yes := func(ctx context.Context) error {
		calls++
		if _, ok := ctx.Deadline(); !ok {
			t.Error("Confirm got a context without the wait's deadline")
		}
		return nil
	}
	start := time.Now()
	if err := WaitClock(context.Background(), ClockOptions{Floor: floor, RequireSync: true, Synced: unsynced, Confirm: yes,
		Now: good, Poll: time.Millisecond, MaxWait: 5 * time.Second}); err != nil {
		t.Fatalf("confirmed clock: %v", err)
	}
	if calls != 1 || time.Since(start) > time.Second {
		t.Fatalf("Confirm called %d times, returned after %v; want once, at once", calls, time.Since(start))
	}

	// the kernel reports sync: Confirm is not asked
	calls = 0
	if err := WaitClock(context.Background(), ClockOptions{Floor: floor, RequireSync: true, Synced: synced, Confirm: yes,
		Now: good, Poll: time.Millisecond, MaxWait: 5 * time.Second}); err != nil || calls != 0 {
		t.Fatalf("synced kernel: err %v, Confirm called %d times", err, calls)
	}

	// below the floor: never asked, the wait runs out
	calls = 0
	epoch := func() time.Time { return time.Unix(0, 0).UTC() }
	err := WaitClock(context.Background(), ClockOptions{Floor: floor, RequireSync: true, Synced: unsynced, Confirm: yes,
		Now: epoch, Poll: time.Millisecond, MaxWait: 50 * time.Millisecond})
	if !errors.Is(err, ErrClockUnsynced) || calls != 0 {
		t.Fatalf("below the floor: err %v, Confirm called %d times", err, calls)
	}

	// a no: the wait runs out, asked once per ConfirmEvery, the reason is in the error
	calls = 0
	no := func(context.Context) error { calls++; return errors.New("the center's Date is an hour later") }
	err = WaitClock(context.Background(), ClockOptions{Floor: floor, RequireSync: true, Synced: unsynced, Confirm: no,
		ConfirmEvery: 40 * time.Millisecond, Now: good, Poll: time.Millisecond, MaxWait: 150 * time.Millisecond})
	if !errors.Is(err, ErrClockUnsynced) || !strings.Contains(err.Error(), "an hour later") ||
		!strings.Contains(err.Error(), "kernel reports the clock unsynced") {
		t.Fatalf("not confirmed: %v", err)
	}
	if calls < 2 || calls > 5 {
		t.Fatalf("Confirm called %d times in 150 ms every 40 ms", calls)
	}

	// a no first, a yes later
	calls = 0
	later := func(context.Context) error {
		calls++
		if calls < 3 {
			return errors.New("not yet")
		}
		return nil
	}
	if err := WaitClock(context.Background(), ClockOptions{Floor: floor, RequireSync: true, Synced: unsynced, Confirm: later,
		ConfirmEvery: time.Millisecond, Now: good, Poll: time.Millisecond, MaxWait: 5 * time.Second}); err != nil || calls != 3 {
		t.Fatalf("confirmed on the third try: err %v, calls %d", err, calls)
	}

	// a stop during Confirm ends the wait with the context's error, not a confirmation
	ctx, cancel := context.WithCancel(context.Background())
	stopping := func(context.Context) error { cancel(); return context.Canceled }
	if err := WaitClock(ctx, ClockOptions{Floor: floor, RequireSync: true, Synced: unsynced, Confirm: stopping,
		Now: good, Poll: time.Millisecond, MaxWait: 5 * time.Second}); !errors.Is(err, context.Canceled) {
		t.Fatalf("stopped during Confirm: %v", err)
	}
}
