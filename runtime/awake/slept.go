//go:build linux

package awake

import (
	"time"

	"golang.org/x/sys/unix"
)

// slept is how long this machine has slept since it started: one of the kernel's
// clocks goes on meanwhile, the other, which Go's monotonic clock is, does not.
func slept() time.Duration {
	var boot, mono unix.Timespec
	if unix.ClockGettime(unix.CLOCK_MONOTONIC, &mono) != nil || unix.ClockGettime(unix.CLOCK_BOOTTIME, &boot) != nil {
		return 0
	}
	return max(time.Duration(boot.Nano()-mono.Nano()), 0)
}
