//go:build linux

package rxstamp

import (
	"net"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// ConnectRTT returns the kernel's round trip of the TCP connect c has just
// made, in microseconds (TCP_INFO's tcpi_rtt; see connectSample), user being
// the agent's own time for that connect. Call it right after the connect,
// before anything is sent. ok is false when there is no sample: c is not a
// TCP socket, TCP_INFO cannot be read, or the value is not this connect's
// round trip.
func ConnectRTT(c net.Conn, user time.Duration) (us int64, ok bool) {
	if !rttKernel() {
		return 0, false
	}
	sc, isSys := c.(syscall.Conn)
	if !isSys {
		return 0, false
	}
	rc, err := sc.SyscallConn()
	if err != nil {
		return 0, false
	}
	var info *unix.TCPInfo
	var gerr error
	if err := rc.Control(func(fd uintptr) {
		// The kernel copies at most its own struct: an older kernel leaves the
		// newer fields zero, never the ones read here (in the struct since 2.6).
		info, gerr = unix.GetsockoptTCPInfo(int(fd), unix.IPPROTO_TCP, unix.TCP_INFO)
	}); err != nil || gerr != nil || info == nil {
		return 0, false
	}
	return connectSample(info.Rtt, info.Total_retrans, user)
}

// rttKernel reports whether the running kernel is at least minRTTKernel.
var rttKernel = sync.OnceValue(func() bool {
	var u unix.Utsname
	if unix.Uname(&u) != nil {
		return false
	}
	return releaseAtLeast(unix.ByteSliceToString(u.Release[:]), minRTTKernel[0], minRTTKernel[1])
})
