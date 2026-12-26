//go:build darwin

package rxstamp

import (
	"encoding/binary"
	"math/bits"
	"net"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// monotonic: see rxstamp.go. The kernel adds the stamp when it puts a datagram
// on a socket that asked for it, never when the datagram is read.
const monotonic = true

// Enable asks the kernel to stamp every datagram the socket behind rc
// receives from now on (SO_TIMESTAMP_MONOTONIC) and reports whether it agreed.
// There is one layout; m is ignored.
func Enable(rc syscall.RawConn, _ Mode) bool {
	ok := false
	_ = rc.Control(func(fd uintptr) {
		ok = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_TIMESTAMP_MONOTONIC, 1) == nil
	})
	return ok
}

// Parse returns the kernel's receive stamp in oob, the control data recvmsg
// returned with flags, as a time with a monotonic reading. ok is false when
// there is none, the control data was cut short (MSG_CTRUNC), or the message
// is not a stamp.
func Parse(oob []byte, flags int) (time.Time, bool) {
	if flags&unix.MSG_CTRUNC != 0 || len(oob) == 0 {
		return time.Time{}, false
	}
	msgs, err := unix.ParseSocketControlMessage(oob)
	if err != nil {
		return time.Time{}, false
	}
	for _, m := range msgs {
		if m.Header.Level == unix.SOL_SOCKET && m.Header.Type == unix.SCM_TIMESTAMP_MONOTONIC && len(m.Data) == 8 {
			return kernelClock().time(binary.NativeEndian.Uint64(m.Data))
		}
	}
	return time.Time{}, false
}

// tickClock converts the kernel's ticks (mach_absolute_time) to times. Go's
// monotonic clock on macOS counts the same ticks, so one pair of readings holds
// for as long as the program runs; neither goes on while the machine sleeps.
type tickClock struct {
	hz uint64        // ticks a second; 0: not known, no stamp is believed
	at time.Time     // a reading of time.Now
	up time.Duration // the kernel's clock at at
}

// kernelClock reads both clocks once, as close together as a few tries allow: a
// thread held up between the two would shift every stamp.
var kernelClock = sync.OnceValue(func() tickClock {
	hz, err := unix.SysctlUint64("hw.tbfrequency")
	if err != nil {
		return tickClock{}
	}
	c, best := tickClock{hz: hz}, time.Duration(-1)
	for range 20 {
		var ts unix.Timespec
		before := time.Now()
		if unix.ClockGettime(unix.CLOCK_UPTIME_RAW, &ts) != nil {
			return tickClock{}
		}
		if d := time.Since(before); best < 0 || d < best {
			c.at, c.up, best = before.Add(d/2), time.Duration(ts.Nano()), d
		}
	}
	return c
})

// time is the time of the stamp ticks. Its wall clock reading is right as of
// now, whatever has been done to the wall clock since the program started.
func (c tickClock) time(ticks uint64) (time.Time, bool) {
	if c.hz == 0 {
		return time.Time{}, false
	}
	hi, lo := bits.Mul64(ticks, uint64(time.Second))
	if hi >= c.hz {
		return time.Time{}, false // centuries: no stamp
	}
	ns, _ := bits.Div64(hi, lo, c.hz)
	arrival := c.at.Add(time.Duration(ns) - c.up)
	now := time.Now()
	return now.Add(-now.Sub(arrival)), true
}

// warm is not needed: there is no switch to wait for (Hold).
func warm(*net.UDPConn) bool { return false }
