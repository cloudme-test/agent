package sysinfo

import "go.cloud.me/test-agent/internal/libsystem"

// maxClockError is the kernel's estimate of the clock's error from which on the
// clock no longer counts as kept, in microseconds: the 16 s after which Linux
// says so by itself. The system's time service (timed) sets the estimate with
// each correction, every quarter of an hour while there is a network, and the
// kernel adds half a millisecond each second: 16 s are about nine hours without
// a correction.
const maxClockError = 16_000_000

// KernelSynced asks the kernel (ntp_adjtime, read-only) whether the system's
// time service keeps the clock. An error means that this cannot be told.
func KernelSynced() (bool, error) {
	state, tx, err := libsystem.NTPAdjtime()
	if err != nil {
		return false, err
	}
	return clockKept(state, tx.Status, tx.MaxError), nil
}

// clockKept judges what ntp_adjtime said. Unlike Linux, the kernel of macOS does
// not raise STA_UNSYNC when the corrections stay away, so its estimate of the
// error counts too.
func clockKept(state int, status int32, maxError int64) bool {
	const timeError = 5      // TIME_ERROR
	const staUnsync = 0x0040 // STA_UNSYNC
	return state != timeError && status&staUnsync == 0 && maxError >= 0 && maxError < maxClockError
}
