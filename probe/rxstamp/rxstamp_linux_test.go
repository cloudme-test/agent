//go:build linux

package rxstamp

import (
	"encoding/binary"
	"math/bits"
	"net"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"

	"go.cloud.me/test-agent/proto"
)

// cmsg builds one control message as the kernel lays it out on this
// architecture: a header of the native size and alignment, then data.
func cmsg(level, typ int32, data []byte) []byte {
	b := make([]byte, unix.CmsgSpace(len(data)))
	h := (*unix.Cmsghdr)(unsafe.Pointer(&b[0]))
	h.Level, h.Type = level, typ
	h.SetLen(unix.CmsgLen(len(data)))
	copy(b[unix.CmsgLen(0):], data)
	return b
}

func ts64(sec, nsec int64) []byte {
	b := make([]byte, 16)
	binary.NativeEndian.PutUint64(b[0:8], uint64(sec))
	binary.NativeEndian.PutUint64(b[8:16], uint64(nsec))
	return b
}

func ts32(sec, nsec int32) []byte {
	b := make([]byte, 8)
	binary.NativeEndian.PutUint32(b[0:4], uint32(sec))
	binary.NativeEndian.PutUint32(b[4:8], uint32(nsec))
	return b
}

// tsNative is the old layout of this architecture (two native longs).
func tsNative(sec, nsec int64) []byte {
	if bits.UintSize == 32 {
		return ts32(int32(sec), int32(nsec))
	}
	return ts64(sec, nsec)
}

func TestParse(t *testing.T) {
	sec, nsec := int64(1796600000), int64(123456789)
	want := time.Unix(sec, nsec)
	other := cmsg(unix.IPPROTO_IP, unix.IP_TTL, []byte{64, 0, 0, 0})
	for _, c := range []struct {
		name  string
		oob   []byte
		flags int
		ok    bool
	}{
		{"new layout", cmsg(unix.SOL_SOCKET, unix.SO_TIMESTAMPNS_NEW, ts64(sec, nsec)), 0, true},
		{"old layout", cmsg(unix.SOL_SOCKET, unix.SO_TIMESTAMPNS_OLD, tsNative(sec, nsec)), 0, true},
		{"after another message", append(other, cmsg(unix.SOL_SOCKET, unix.SO_TIMESTAMPNS_NEW, ts64(sec, nsec))...), 0, true},
		{"none", nil, 0, false},
		{"another message only", other, 0, false},
		{"cut short", cmsg(unix.SOL_SOCKET, unix.SO_TIMESTAMPNS_NEW, ts64(sec, nsec)), unix.MSG_CTRUNC, false},
		{"new type, old length", cmsg(unix.SOL_SOCKET, unix.SO_TIMESTAMPNS_NEW, ts32(int32(sec), int32(nsec))), 0, false},
		{"old type, wrong length", cmsg(unix.SOL_SOCKET, unix.SO_TIMESTAMPNS_OLD, make([]byte, 12)), 0, false},
		{"microseconds (SO_TIMESTAMP)", cmsg(unix.SOL_SOCKET, unix.SO_TIMESTAMP, tsNative(sec, 123456)), 0, false},
		{"other level", cmsg(unix.IPPROTO_IP, unix.SO_TIMESTAMPNS_NEW, ts64(sec, nsec)), 0, false},
		{"nanoseconds too big", cmsg(unix.SOL_SOCKET, unix.SO_TIMESTAMPNS_NEW, ts64(sec, 1e9)), 0, false},
		{"negative nanoseconds", cmsg(unix.SOL_SOCKET, unix.SO_TIMESTAMPNS_NEW, ts64(sec, -1)), 0, false},
		{"clock not set", cmsg(unix.SOL_SOCKET, unix.SO_TIMESTAMPNS_NEW, ts64(1000, nsec)), 0, false},
		{"garbage", []byte{1, 2, 3}, 0, false},
	} {
		got, ok := Parse(c.oob, c.flags)
		if ok != c.ok || (ok && !got.Equal(want)) {
			t.Errorf("%s: %v %v, want ok %v", c.name, got, ok, c.ok)
		}
	}
	// On a 32-bit architecture the old layout is two 32-bit fields: two 64-bit
	// ones there are not believed (and the other way round on 64-bit ones).
	wrong := ts32(int32(sec), int32(nsec))
	if bits.UintSize == 32 {
		wrong = ts64(sec, nsec)
	}
	if _, ok := Parse(cmsg(unix.SOL_SOCKET, unix.SO_TIMESTAMPNS_OLD, wrong), 0); ok {
		t.Error("an old message of the other word size was believed")
	}
}

func TestAdjust(t *testing.T) {
	now := time.Now()
	at, ok := Adjust(now, now.Add(-3*time.Millisecond))
	if !ok || now.Sub(at) != 3*time.Millisecond {
		t.Fatalf("3 ms wait: %v %v", now.Sub(at), ok)
	}
	if !strings.Contains(at.String(), " m=") { // still on the monotonic clock
		t.Fatalf("the adjusted time lost its monotonic reading: %s", at)
	}
	for name, stamp := range map[string]time.Time{
		"stamp after the read": now.Add(time.Millisecond),
		"wait too long":        now.Add(-MaxLag - time.Second),
	} {
		if at, ok := Adjust(now, stamp); ok || !at.Equal(now) {
			t.Errorf("%s: %v %v", name, at, ok)
		}
	}
}

func TestClock(t *testing.T) {
	var c Clock
	if c.Name() != "" {
		t.Fatal(c.Name())
	}
	c.Add(true)
	if c.Name() != proto.RxClockKernel {
		t.Fatal(c.Name())
	}
	c.Add(false)
	if c.Name() != proto.RxClockMixed {
		t.Fatal(c.Name())
	}
	var u Clock
	u.Add(false)
	if u.Name() != proto.RxClockUser {
		t.Fatal(u.Name())
	}
}

// TestKernelStamps reads a real datagram with each layout: the kernel's
// stamp arrives, parses, and lies a little before the read.
func TestKernelStamps(t *testing.T) {
	for _, m := range []Mode{Auto, Old} {
		rx, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			t.Fatal(err)
		}
		defer rx.Close()
		raw, err := rx.SyscallConn()
		if err != nil {
			t.Fatal(err)
		}
		if !Enable(raw, m) {
			t.Fatalf("mode %d: the kernel refused the stamps", m)
		}
		tx, err := net.DialUDP("udp4", nil, rx.LocalAddr().(*net.UDPAddr))
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Close()
		sent := time.Now()
		if _, err := tx.Write([]byte("x")); err != nil {
			t.Fatal(err)
		}
		buf, oob := make([]byte, 16), make([]byte, OOBSize)
		_ = rx.SetReadDeadline(time.Now().Add(5 * time.Second))
		_, oobn, flags, _, err := rx.ReadMsgUDP(buf, oob)
		userAt := time.Now()
		if err != nil {
			t.Fatal(err)
		}
		stamp, ok := Parse(oob[:oobn], flags)
		if !ok {
			t.Fatalf("mode %d: no stamp in %x", m, oob[:oobn])
		}
		at, ok := Adjust(userAt, stamp)
		if !ok || at.After(userAt) || at.Before(sent.Add(-time.Second)) {
			t.Fatalf("mode %d: stamp %v, adjusted %v, sent %v, read %v", m, stamp, at, sent, userAt)
		}
		h := (*unix.Cmsghdr)(unsafe.Pointer(&oob[0]))
		t.Logf("mode %d: control message type %#x, %d bytes, wait %v", m, h.Type, oobn, userAt.Sub(at))
	}
}

// A stamp at or after the start of the read is the time of the read (the
// kernel stamps a datagram it had not stamped on arrival when it is read):
// the read time is used, and the RTT is not labelled kernel.
func TestUseRejectsReadTimeStamps(t *testing.T) {
	pre := time.Now()
	userAt := pre.Add(50 * time.Microsecond)
	for name, c := range map[string]struct {
		stamp  time.Time
		kernel bool
	}{
		"arrival before the read": {pre.Add(-2 * time.Millisecond), true},
		"stamped at the read":     {pre.Add(10 * time.Microsecond), false},
		"stamped exactly at pre":  {pre.Round(-1), false},
	} {
		at, kernel := Use(pre, userAt, c.stamp)
		if kernel != c.kernel || (!kernel && !at.Equal(userAt)) || (kernel && !at.Before(pre)) {
			t.Errorf("%s: %v %v", name, at, kernel)
		}
	}
}

// The holder keeps one stamped socket while held and HoldIdle after the last
// release, then closes it; a new Hold reopens it.
func TestHold(t *testing.T) {
	saved := HoldIdle
	HoldIdle = 50 * time.Millisecond
	t.Cleanup(func() { HoldIdle = saved })
	r1, r2 := Hold(), Hold()
	if !holding() || !On() {
		t.Fatalf("no stamping holder socket while held (On %v)", On())
	}
	r1()
	r1() // a second call changes nothing
	time.Sleep(150 * time.Millisecond)
	if !holding() {
		t.Fatal("the holder closed while still held")
	}
	r2()
	if !holding() {
		t.Fatal("the holder closed at once, not after HoldIdle")
	}
	deadline := time.Now().Add(5 * time.Second)
	for holding() {
		if time.Now().After(deadline) {
			t.Fatal("the holder stayed open after HoldIdle")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if On() {
		t.Fatal("On without a holder")
	}
	r3 := Hold()
	defer r3()
	if !holding() {
		t.Fatal("Hold did not reopen the holder")
	}
}
