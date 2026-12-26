// Package rxstamp gives a probe the time the kernel received an answer
// instead of the time the Go runtime handed it to the reading goroutine.
//
// On a saturated node the two differ: the netpoller wakes the reader late
// (measured: a p99 of about 4 ms on two busy CPUs, against 11 µs for the
// kernel's stamp). The kernel stamps a datagram when it enters the network
// stack (SO_TIMESTAMPNS); the stamp travels as a control message with every
// datagram read by recvmsg.
//
// The stamp is wall-clock time (CLOCK_REALTIME). A probe's send time and its
// RTT stay on the monotonic clock: Adjust moves the reader's own receive time
// (time.Now() right after the read, with its monotonic reading) back by how
// long the datagram had waited since the kernel stamped it. Only that short
// wait is measured on the wall clock, so a clock step between send and
// receive cannot distort an RTT.
//
// The control message has two layouts (Linux include/uapi/linux/time_types.h):
//   - SO_TIMESTAMPNS_NEW (Linux 5.1 and later): struct __kernel_timespec, two
//     64-bit fields on every architecture;
//   - SO_TIMESTAMPNS_OLD (Linux 2.6.22 and later): struct timespec of the
//     kernel's native long, two 32-bit fields on 32-bit architectures (ARMv7,
//     MIPS, 386) and two 64-bit fields elsewhere.
//
// Both are in the CPU's byte order (big-endian on MIPS). Enable asks for the
// new layout and falls back to the old one; Parse reads either, and only
// when the length is exactly that of the layout, the nanoseconds are below a
// second and the time is believable. Anything else is no stamp, and the probe
// keeps its own receive time.
//
// macOS stamps with the clock Go's monotonic readings come from
// (SO_TIMESTAMP_MONOTONIC, the constant monotonic): the wait is measured on
// that clock, and a change of the wall clock does not touch it. The stamp is
// put on when the datagram reaches the socket, whoever else asks for stamps,
// so it is always an arrival, and Hold has nothing to do there.
//
// A TCP connect has no stamp to read: ConnectRTT gives the kernel's own
// measurement of its round trip instead (TCP_INFO, Linux).
package rxstamp

import (
	"sync/atomic"
	"time"

	"go.cloud.me/test-agent/proto"
)

// Mode is what Enable asks the kernel for.
type Mode int

const (
	// Auto asks for the 64-bit layout and falls back to the native one.
	Auto Mode = iota
	// Old asks for the native layout only (tests: an old kernel's message).
	Old
)

// OOBSize is enough control-message space for one stamp of either layout
// with its header, on every architecture.
const OOBSize = 64

// MaxLag bounds how long a datagram may have waited after its stamp for the
// stamp to count: a longer wait (or a stamp later than the read) means the
// wall clock moved, and the reader's own time is used.
const MaxLag = 10 * time.Second

// Use returns the receive time to use for a datagram read by a recvmsg that
// started at pre (time.Now() just before the call) and returned at userAt,
// with the kernel's stamp stamp: Adjust's result, unless the stamp is not
// before pre. A datagram the kernel did not stamp when it arrived (it was
// queued before stamping was on) is stamped by recvmsg itself, with the time
// of the read: that stamp says nothing, and the read time is used (kernel
// false). A socket whose stamps are known to be arrivals (On) uses Adjust, and
// so does Use itself on macOS.
func Use(pre, userAt, stamp time.Time) (at time.Time, kernel bool) {
	if !monotonic && !stamp.Before(pre.Round(-1)) {
		return userAt, false
	}
	return Adjust(userAt, stamp)
}

// Adjust returns the receive time to use for a datagram whose read returned
// at userAt (time.Now(), with its monotonic reading) and that the kernel
// stamped at stamp (wall clock; on macOS with a monotonic reading): userAt
// moved back by the wait between the two. ok is false, and userAt is returned, when the wait is negative or
// longer than MaxLag. The result keeps userAt's monotonic reading, minus the
// wait.
func Adjust(userAt, stamp time.Time) (time.Time, bool) {
	lag := userAt.Round(-1).Sub(stamp) // wall clock: the stamp has no monotonic reading
	if monotonic {
		lag = userAt.Sub(stamp)
	}
	if lag < 0 || lag > MaxLag {
		return userAt, false
	}
	return userAt.Add(-lag), true
}

// Clock counts which receive times a result's RTTs come from (the rx_clock
// of the results). Safe for concurrent use.
type Clock struct{ kernel, user atomic.Int32 }

// Add counts one RTT taken with the kernel's stamp (kernel) or the reader's
// own time.
func (c *Clock) Add(kernel bool) {
	if kernel {
		c.kernel.Add(1)
	} else {
		c.user.Add(1)
	}
}

// Name is proto.RxClockKernel when every counted RTT used the kernel's stamp,
// RxClockUser when none did, RxClockMixed otherwise, and "" when nothing was
// counted.
func (c *Clock) Name() string { return ClockName(int(c.kernel.Load()), int(c.user.Load())) }

// ClockName is the rx_clock of a result with kernel RTTs taken with the
// kernel's stamp and user RTTs taken with the reader's own time, as Clock.Name
// tells it (for results that count per hop: traceroute, MTR).
func ClockName(kernel, user int) string {
	switch {
	case kernel <= 0 && user <= 0:
		return ""
	case user <= 0:
		return proto.RxClockKernel
	case kernel <= 0:
		return proto.RxClockUser
	}
	return proto.RxClockMixed
}
