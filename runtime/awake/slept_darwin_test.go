package awake

import (
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// What the clocks say about this Mac: the time since the start that is not in
// Go's monotonic clock. The kernel tells the start in the time of day, which NTP
// moves, so the two agree to some seconds only; that shows that the clocks are the
// right ones. Between two readings nothing is slept.
func TestSleptIsWhatGoesMissing(t *testing.T) {
	first := slept()
	for range 2000 {
		if d := slept() - first; d > time.Millisecond || d < -time.Millisecond {
			t.Fatalf("the time asleep moved by %v while awake", d)
		}
	}
	boot, err := unix.SysctlTimeval("kern.boottime")
	if err != nil {
		t.Fatal(err)
	}
	var up unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_UPTIME_RAW, &up); err != nil {
		t.Fatal(err)
	}
	since := time.Since(time.Unix(boot.Unix()))
	if d := since - time.Duration(up.Nano()) - first; d > time.Minute || d < -time.Minute {
		t.Errorf("up %v since %v ago and asleep %v: %v are missing", time.Duration(up.Nano()), since, first, d)
	}
	t.Logf("asleep %v in %v", first, since)
}
