package perf

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"runtime"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// threadCPU is the CPU time the calling thread has used, as on Linux.
func threadCPU() time.Duration {
	var ts unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_THREAD_CPUTIME_ID, &ts); err != nil {
		return time.Duration(time.Now().UnixNano()) // wall time: still a difference of two readings
	}
	return time.Duration(ts.Nano())
}

var onMainThread = func() bool { return false }

// lowerPriority changes nothing: a nice value belongs to the whole process here,
// and what macOS has for one thread (the background policy, a quality-of-service
// class) also moves it to the slower cores. The figure would then not be the
// one of the agent's work, which this is about. The CPU part takes some
// milliseconds an hour.
func lowerPriority() (restore func() bool) { return func() bool { return true } }

// uptime reads the clock both ends of a wake-up sample are taken from. It stands
// still while the Mac sleeps and is not corrected.
func uptime() (int64, error) {
	var ts unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_UPTIME_RAW, &ts); err != nil {
		return 0, err
	}
	return ts.Nano(), nil
}

// maxWake is how long measureWake waits for one sample.
const maxWake = 10 * time.Second

// measureWake takes o.WakeSamples pairs of samples: a sleep of o.Gap, and a read
// that waits in the Go runtime's poller until a socket becomes readable, as the
// reads of every probe do. macOS has no descriptor that a timer makes readable and
// that the poller accepts, so a thread of its own does it: it lets the kernel wake
// it o.Gap later, takes the time and writes it into the other end of a socket
// pair. How long after that time the read returns is how late the agent notices
// an answer; that the thread itself is woken late does not count, the write (a
// microsecond or two) does.
func measureWake(ctx context.Context, o Options) (wakeResult, error) {
	syscall.ForkLock.RLock() // no program started now inherits the pair
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM, 0)
	if err == nil {
		unix.CloseOnExec(pair[0])
		unix.CloseOnExec(pair[1])
	}
	syscall.ForkLock.RUnlock()
	if err != nil {
		return wakeResult{}, fmt.Errorf("perf: socket pair: %w", err)
	}
	if err := unix.SetNonblock(pair[0], true); err != nil {
		_, _ = unix.Close(pair[0]), unix.Close(pair[1])
		return wakeResult{}, fmt.Errorf("perf: socket pair: %w", err)
	}
	f := os.NewFile(uintptr(pair[0]), "perf-wake") // non-blocking: the runtime polls it; f owns the descriptor
	defer f.Close()
	next := make(chan struct{}, 1)
	defer close(next)
	go ring(pair[1], o.Gap, next)

	buf := make([]byte, 8)
	sleeps := make([]time.Duration, 0, o.WakeSamples)
	wakes := make([]time.Duration, 0, o.WakeSamples)
	for range o.WakeSamples {
		if err := ctx.Err(); err != nil {
			return wakeResult{}, err
		}
		sleeps = append(sleeps, sleepOvershoot(o.Gap))
		if err := f.SetReadDeadline(time.Now().Add(maxWake)); err != nil {
			return wakeResult{}, fmt.Errorf("perf: wake-up deadline: %w", err)
		}
		next <- struct{}{}
		if _, err := io.ReadFull(f, buf); err != nil {
			return wakeResult{}, fmt.Errorf("perf: read the wake-up: %w", err)
		}
		woke, err := uptime()
		if err != nil {
			return wakeResult{}, fmt.Errorf("perf: clock: %w", err)
		}
		wakes = append(wakes, time.Duration(woke-int64(binary.NativeEndian.Uint64(buf))))
	}
	w := wakeResult{wakeP50: percentile(wakes, 0.5), wakeP90: percentile(wakes, 0.9), sleepP90: percentile(sleeps, 0.9)}
	w.wakeTail(wakes)
	return w, nil
}

// ring writes the time into fd, gap after each value of next, and closes fd when
// next is closed or something fails; the reader then sees the end. It keeps its
// thread for itself, which spends the gap in the kernel: the runtime's other
// threads are as idle, or as busy, as when an answer arrives.
func ring(fd int, gap time.Duration, next <-chan struct{}) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer unix.Close(fd)
	buf := make([]byte, 8)
	for range next {
		wait := unix.NsecToTimeval(int64(gap))
		if _, err := unix.Select(0, nil, nil, nil, &wait); err != nil && err != unix.EINTR {
			return
		}
		now, err := uptime()
		if err != nil {
			return
		}
		binary.NativeEndian.PutUint64(buf, uint64(now))
		if n, err := unix.Write(fd, buf); err != nil || n != len(buf) {
			return
		}
	}
}

// hasWake reports whether measureWake measures the wake-up delay here.
func hasWake() bool { return true }
