//go:build linux

package perf

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

// threadCPU is the CPU time the calling thread has used. The caller is locked
// to its thread (measureCPU), so the difference of two readings is the CPU
// time of the work in between, without the time other threads or processes
// held the CPU.
func threadCPU() time.Duration {
	var ts unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_THREAD_CPUTIME_ID, &ts); err != nil {
		return time.Duration(time.Now().UnixNano()) // wall time: still a difference of two readings
	}
	return time.Duration(ts.Nano())
}

// cpuNice is the nice value of the measuring thread.
const cpuNice = 10

// onMainThread reports whether the calling (locked) goroutine runs on the
// process's main thread; a variable for tests.
var onMainThread = func() bool { return unix.Gettid() == unix.Getpid() }

// lowerPriority sets the calling thread's nice value to cpuNice unless it is
// already at least that (it never raises a priority the owner lowered). On
// Linux a nice value belongs to the thread, so the rest of the agent keeps its
// own. The kernel's getpriority returns 20 - nice. restore puts the old value
// back and reports whether the thread has it again (raising a priority needs
// root or CAP_SYS_NICE); it is true when nothing was changed.
func lowerPriority() (restore func() bool) {
	tid := unix.Gettid()
	nice := func() (int, bool) {
		raw, err := unix.Getpriority(unix.PRIO_PROCESS, tid)
		return 20 - raw, err == nil
	}
	old, ok := nice()
	if !ok || old >= cpuNice || unix.Setpriority(unix.PRIO_PROCESS, tid, cpuNice) != nil {
		return func() bool { return true } // unchanged (or unreadable: left alone)
	}
	return func() bool {
		_ = unix.Setpriority(unix.PRIO_PROCESS, tid, old)
		n, ok := nice()
		return ok && n == old
	}
}

// maxTimerRes is the coarsest CLOCK_MONOTONIC resolution the wake-up part
// trusts: with coarse kernel timers (no high-resolution timers, one tick of
// 1–10 ms) a timerfd fires up to a tick after the time it was set to, and that
// lateness is the timer's, not the agent's.
const maxTimerRes = 100 * time.Microsecond

// monotonic reads CLOCK_MONOTONIC, the clock of the timerfd.
func monotonic() (time.Duration, error) {
	var ts unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_MONOTONIC, &ts); err != nil {
		return 0, err
	}
	return time.Duration(ts.Nano()), nil
}

// measureWake takes o.WakeSamples pairs of samples: a sleep of o.Gap, and a
// read that waits for a timerfd armed o.Gap ahead. The timerfd becomes
// readable when the kernel's timer fires, the way a socket becomes readable
// when an answer arrives, and the read waits in the Go runtime's poller like
// every socket read; how long after the expiry the read returns is how late
// the agent notices an answer (its median, p90, p99 and share over 1 ms). On a
// kernel whose timers are coarser than maxTimerRes only the sleep is measured
// (the wake-up delay stays 0: unknown).
// A read that the timer has not ended a second after its expiry (an
// overloaded node) counts as a sample of that second.
func measureWake(ctx context.Context, o Options) (wakeResult, error) {
	var res unix.Timespec
	coarse := unix.ClockGetres(unix.CLOCK_MONOTONIC, &res) != nil || time.Duration(res.Nano()) > maxTimerRes
	sleeps := make([]time.Duration, 0, o.WakeSamples)
	if coarse {
		for range o.WakeSamples {
			if err := ctx.Err(); err != nil {
				return wakeResult{}, err
			}
			sleeps = append(sleeps, sleepOvershoot(o.Gap))
		}
		return wakeResult{sleepP90: percentile(sleeps, 0.9)}, nil
	}
	fd, err := unix.TimerfdCreate(unix.CLOCK_MONOTONIC, unix.TFD_NONBLOCK|unix.TFD_CLOEXEC)
	if err != nil {
		return wakeResult{}, fmt.Errorf("perf: timerfd: %w", err)
	}
	f := os.NewFile(uintptr(fd), "perf-timerfd") // non-blocking: the runtime polls it; f owns fd
	defer f.Close()
	buf := make([]byte, 8)
	wakes := make([]time.Duration, 0, o.WakeSamples)
	for range o.WakeSamples {
		if err := ctx.Err(); err != nil {
			return wakeResult{}, err
		}
		sleeps = append(sleeps, sleepOvershoot(o.Gap))
		now, err := monotonic()
		if err != nil {
			return wakeResult{}, fmt.Errorf("perf: clock: %w", err)
		}
		at := now + o.Gap
		// Arming resets the expiry count, so a late expiry of the previous
		// sample is never read as this one's.
		spec := unix.ItimerSpec{Value: unix.NsecToTimespec(int64(at))}
		if err := unix.TimerfdSettime(fd, unix.TFD_TIMER_ABSTIME, &spec, nil); err != nil {
			return wakeResult{}, fmt.Errorf("perf: arm timerfd: %w", err)
		}
		if err := f.SetReadDeadline(time.Now().Add(o.Gap + time.Second)); err != nil {
			return wakeResult{}, fmt.Errorf("perf: timerfd deadline: %w", err)
		}
		if _, err := f.Read(buf); err != nil && !errors.Is(err, os.ErrDeadlineExceeded) {
			return wakeResult{}, fmt.Errorf("perf: read timerfd: %w", err)
		}
		woke, err := monotonic()
		if err != nil {
			return wakeResult{}, fmt.Errorf("perf: clock: %w", err)
		}
		wakes = append(wakes, woke-at)
	}
	w := wakeResult{wakeP50: percentile(wakes, 0.5), wakeP90: percentile(wakes, 0.9), sleepP90: percentile(sleeps, 0.9)}
	w.wakeTail(wakes)
	return w, nil
}

// hasWake reports whether measureWake can measure the wake-up delay here (a
// kernel with fine timers).
func hasWake() bool {
	var res unix.Timespec
	return unix.ClockGetres(unix.CLOCK_MONOTONIC, &res) == nil && time.Duration(res.Nano()) <= maxTimerRes
}
