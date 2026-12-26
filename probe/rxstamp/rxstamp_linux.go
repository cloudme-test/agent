//go:build linux

package rxstamp

import (
	"encoding/binary"
	"math/bits"
	"net"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// monotonic: see rxstamp.go.
const monotonic = false

// Enable asks the kernel to stamp every datagram the socket behind rc
// receives (SO_TIMESTAMPNS_NEW, else SO_TIMESTAMPNS_OLD; Old asks only for
// the latter) and reports whether it agreed. A socket it refuses keeps
// working without stamps.
func Enable(rc syscall.RawConn, m Mode) bool {
	opts := []int{unix.SO_TIMESTAMPNS_NEW, unix.SO_TIMESTAMPNS_OLD}
	if m == Old {
		opts = opts[1:]
	}
	ok := false
	_ = rc.Control(func(fd uintptr) {
		for _, opt := range opts {
			if unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, opt, 1) == nil {
				ok = true
				return
			}
		}
	})
	return ok
}

// wordBytes is the size of this program's native long, the field size of the
// old layout: the kernel writes the old layout in the caller's ABI, so a
// 32-bit agent on a 64-bit kernel gets 32-bit fields (the compat path).
const wordBytes = bits.UintSize / 8

// earliest is the earliest stamp believed: a stamp before it comes from a
// clock that is not set (or is not a stamp).
var earliest = time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC).Unix()

// Parse returns the kernel's receive stamp in oob, the control data recvmsg
// returned with flags. ok is false when there is none, the control data was
// cut short (MSG_CTRUNC), or the message is not exactly one of the two
// layouts with a believable time.
func Parse(oob []byte, flags int) (time.Time, bool) {
	if flags&unix.MSG_CTRUNC != 0 || len(oob) == 0 {
		return time.Time{}, false
	}
	msgs, err := unix.ParseSocketControlMessage(oob)
	if err != nil {
		return time.Time{}, false
	}
	for _, m := range msgs {
		if m.Header.Level != unix.SOL_SOCKET {
			continue
		}
		var sec, nsec int64
		switch {
		case m.Header.Type == unix.SO_TIMESTAMPNS_NEW && len(m.Data) == 16:
			sec, nsec = int64(binary.NativeEndian.Uint64(m.Data[0:8])), int64(binary.NativeEndian.Uint64(m.Data[8:16]))
		case m.Header.Type == unix.SO_TIMESTAMPNS_OLD && wordBytes == 8 && len(m.Data) == 16:
			sec, nsec = int64(binary.NativeEndian.Uint64(m.Data[0:8])), int64(binary.NativeEndian.Uint64(m.Data[8:16]))
		case m.Header.Type == unix.SO_TIMESTAMPNS_OLD && wordBytes == 4 && len(m.Data) == 8:
			sec, nsec = int64(int32(binary.NativeEndian.Uint32(m.Data[0:4]))), int64(int32(binary.NativeEndian.Uint32(m.Data[4:8])))
		default:
			continue
		}
		if sec < earliest || nsec < 0 || nsec >= 1e9 {
			return time.Time{}, false
		}
		return time.Unix(sec, nsec), true
	}
	return time.Time{}, false
}

// warmLimit bounds warm: the switch usually takes a few milliseconds, longer
// on a busy or emulated CPU (the kernel worker must get to run).
const warmLimit = time.Second

// warm waits until the kernel really stamps arriving packets: the first
// socket asking for stamps only schedules the switch (a kernel worker flips
// netstamp_needed_key a little later), and until then a datagram read gets the
// time of the read as its stamp. c, stamped, sends itself a byte until the
// stamp it reads is from before the read, for at most warmLimit, and reports
// whether it saw one; the probe sockets' own reads are checked anyway (Use)
// unless it did (On).
func warm(c *net.UDPConn) bool {
	self, ok := c.LocalAddr().(*net.UDPAddr)
	if !ok {
		return false
	}
	buf, oob := make([]byte, 1), make([]byte, OOBSize)
	for end := time.Now().Add(warmLimit); time.Now().Before(end); time.Sleep(time.Millisecond) {
		if _, err := c.WriteToUDP([]byte{0}, self); err != nil {
			return false
		}
		_ = c.SetReadDeadline(time.Now().Add(20 * time.Millisecond))
		pre := time.Now()
		_, oobn, flags, _, err := c.ReadMsgUDP(buf, oob)
		if err != nil {
			continue
		}
		if t, ok := Parse(oob[:oobn], flags); ok && t.Before(pre.Round(-1)) {
			return true
		}
	}
	return false
}
