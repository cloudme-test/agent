package awake

import (
	"math"
	"time"

	"golang.org/x/sys/unix"
)

// slept is how long this Mac has slept since it started. Of two of the kernel's
// clocks one goes on while it sleeps (CLOCK_MONOTONIC_RAW) and the other, which
// Go's monotonic clock is, does not (CLOCK_UPTIME_RAW). Both count the same
// ticks, and neither follows the time of day: a correction of the clock, however
// large, moves neither. 0 when they cannot be read.
//
// Of a few readings the one taken with the least delay between the clocks
// counts, so a busy machine does not look as if it had slept.
func slept() time.Duration {
	best, least := time.Duration(0), int64(math.MaxInt64)
	for range 5 {
		var before, on, after unix.Timespec
		if unix.ClockGettime(unix.CLOCK_UPTIME_RAW, &before) != nil || unix.ClockGettime(unix.CLOCK_MONOTONIC_RAW, &on) != nil ||
			unix.ClockGettime(unix.CLOCK_UPTIME_RAW, &after) != nil {
			return 0
		}
		if delay := after.Nano() - before.Nano(); delay < least {
			best, least = time.Duration(on.Nano()-before.Nano()-delay/2), delay
		}
		if least < int64(time.Millisecond) {
			break
		}
	}
	return max(best, 0)
}
