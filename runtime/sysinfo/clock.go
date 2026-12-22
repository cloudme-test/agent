package sysinfo

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ErrClockUnsynced means WaitClock gave up; the caller logs it and continues.
var ErrClockUnsynced = errors.New("sysinfo: clock not confirmed; continuing anyway")

// MinPlausible is the earliest wall time the agent believes (the project did
// not exist before). Routers without an RTC boot at 1970 or at firmware build time.
var MinPlausible = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

// maxBuildAheadYears bounds how far past MinPlausible a build time is believed.
// A larger one is a build mistake (for example BuildUnix given in
// milliseconds), and using it as the floor would make every router start wait
// out the whole ClockWait.
const maxBuildAheadYears = 50

// ClockFloor returns max(MinPlausible, build - 24h). A zero build time, or one
// more than maxBuildAheadYears after MinPlausible, is ignored.
func ClockFloor(build time.Time) time.Time {
	f := MinPlausible
	if build.IsZero() || build.After(MinPlausible.AddDate(maxBuildAheadYears, 0, 0)) {
		return f
	}
	if b := build.Add(-24 * time.Hour); b.After(f) {
		f = b
	}
	return f
}

// ClockOptions configures WaitClock.
type ClockOptions struct {
	Floor       time.Time
	RequireSync bool // routers: also wait for the kernel's NTP flag
	// Synced reports whether the kernel considers the clock disciplined
	// (default KernelSynced). A returned error means the check itself does not
	// work (EPERM from seccomp, ENOSYS, a sandbox) and waiting cannot fix that,
	// so WaitClock stops requiring sync for the rest of that wait, keeps
	// checking Floor, and does not call Synced again.
	Synced func() (bool, error)
	// Confirm, when set, asks an authenticated outside source whether the wall clock is
	// right, and a nil answer stands in for the kernel's NTP flag: BusyBox ntpd (OpenWrt's
	// sysntpd) steps the clock but often never clears STA_UNSYNC, and the wait would run
	// out on every start. It is asked only while RequireSync is not yet met by the kernel,
	// and only at or after Floor and before the end of the wait: first right away, then
	// after 5 s, doubling up to every ConfirmEvery (default 30 s; a router's network is
	// often not up at the first try). Its context ends with the wait. An error is a "no":
	// the wait goes on exactly as without Confirm, so the clock is never taken for right
	// on less than a "yes".
	Confirm      func(ctx context.Context) error
	ConfirmEvery time.Duration
	Now          func() time.Time // default time.Now
	Poll         time.Duration    // default 2 s
	MaxWait      time.Duration
}

// WaitClock blocks until the wall clock is at or after Floor and, with
// RequireSync, the kernel reports NTP sync. TLS certificate checks fail with a
// wrong clock, so routers call this before their first TLS connection. The wait
// itself is timed with the monotonic clock.
//
// With Confirm, an authenticated "the clock is right" also ends the wait (see
// ClockOptions.Confirm). If the sync check itself fails (Synced returns an error),
// sync is no longer required and only Floor decides. On timeout the returned error wraps
// ErrClockUnsynced (errors.Is matches) and says why: the clock and floor, and
// either the last sync error (also wrapped) or that the kernel reports the
// clock unsynced.
func WaitClock(ctx context.Context, o ClockOptions) error {
	if o.Synced == nil {
		o.Synced = KernelSynced
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Poll <= 0 {
		o.Poll = 2 * time.Second
	}
	if o.ConfirmEvery <= 0 {
		o.ConfirmEvery = 30 * time.Second
	}
	deadline := time.Now().Add(o.MaxWait)
	var (
		syncErr       error // the sync check failed: stop requiring it
		kernelSync    bool  // last answer of a working sync check
		confirmErr    error // last answer of Confirm that was not a yes (and not the end of the wait)
		nextConfirm   time.Time
		confirmPeriod = min(5*time.Second, o.ConfirmEvery)
	)
	for {
		now := o.Now()
		floorOK := !now.Before(o.Floor)
		// Query even below the floor, so that a broken check is noticed (and
		// can be explained) without waiting for the floor first.
		if o.RequireSync && syncErr == nil {
			kernelSync, syncErr = o.Synced()
		}
		if floorOK && (!o.RequireSync || syncErr != nil || kernelSync) {
			return nil
		}
		if floorOK && o.Confirm != nil && time.Now().Before(deadline) && !time.Now().Before(nextConfirm) {
			cctx, cancel := context.WithDeadline(ctx, deadline)
			err := o.Confirm(cctx)
			ended := cctx.Err() != nil
			cancel()
			if err == nil {
				return nil
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			// A try cut short by the end of the wait does not replace a better reason.
			if !ended || confirmErr == nil {
				confirmErr = err
			}
			nextConfirm = time.Now().Add(confirmPeriod)
			confirmPeriod = min(2*confirmPeriod, o.ConfirmEvery)
		}
		if !time.Now().Before(deadline) {
			var why []string
			if !floorOK {
				why = append(why, fmt.Sprintf("clock %s is before floor %s",
					now.UTC().Format(time.RFC3339), o.Floor.UTC().Format(time.RFC3339)))
			}
			switch {
			case syncErr != nil:
				why = append(why, "kernel sync check failed and is no longer required")
			case o.RequireSync && !kernelSync:
				why = append(why, "kernel reports the clock unsynced")
			}
			if confirmErr != nil {
				why = append(why, "not confirmed: "+confirmErr.Error())
			}
			if syncErr != nil {
				return fmt.Errorf("%w (%s): %w", ErrClockUnsynced, strings.Join(why, "; "), syncErr)
			}
			return fmt.Errorf("%w (%s)", ErrClockUnsynced, strings.Join(why, "; "))
		}
		t := time.NewTimer(o.Poll)
		select {
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		case <-t.C:
		}
	}
}
