//go:build darwin

package rxstamp

import (
	"encoding/binary"
	"net"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

func cmsg(level, typ int32, data []byte) []byte {
	b := make([]byte, unix.CmsgSpace(len(data)))
	h := (*unix.Cmsghdr)(unsafe.Pointer(&b[0]))
	h.Level, h.Type = level, typ
	h.SetLen(unix.CmsgLen(len(data)))
	copy(b[unix.CmsgLen(0):], data)
	return b
}

func TestParse(t *testing.T) {
	var ts unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_UPTIME_RAW, &ts); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	hz, err := unix.SysctlUint64("hw.tbfrequency")
	if err != nil {
		t.Fatal(err)
	}
	const ago = 30 * time.Millisecond
	ticks := binary.NativeEndian.AppendUint64(nil, uint64(float64(ts.Nano()-int64(ago))*float64(hz)/1e9))
	good := cmsg(unix.SOL_SOCKET, unix.SCM_TIMESTAMP_MONOTONIC, ticks)
	other := cmsg(unix.IPPROTO_IP, unix.IP_TTL, []byte{64, 0, 0, 0})
	for _, c := range []struct {
		name  string
		oob   []byte
		flags int
		ok    bool
	}{
		{"stamp", good, 0, true},
		{"after another message", append(other, good...), 0, true},
		{"none", nil, 0, false},
		{"another message only", other, 0, false},
		{"cut short", good, unix.MSG_CTRUNC, false},
		{"wrong length", cmsg(unix.SOL_SOCKET, unix.SCM_TIMESTAMP_MONOTONIC, ticks[:4]), 0, false},
		{"wall clock (SO_TIMESTAMP)", cmsg(unix.SOL_SOCKET, unix.SCM_TIMESTAMP, make([]byte, 16)), 0, false},
		{"other level", cmsg(unix.IPPROTO_IP, unix.SCM_TIMESTAMP_MONOTONIC, ticks), 0, false},
		{"garbage", []byte{1, 2, 3}, 0, false},
	} {
		got, ok := Parse(c.oob, c.flags)
		if ok != c.ok {
			t.Errorf("%s: %v %v, want ok %v", c.name, got, ok, c.ok)
			continue
		}
		if !ok {
			continue
		}
		mono, wall := now.Sub(got), now.Round(-1).Sub(got.Round(-1))
		if mono < ago-time.Millisecond || mono > ago+20*time.Millisecond || wall < ago-time.Millisecond || wall > ago+20*time.Millisecond {
			t.Errorf("%s: %v ago by the monotonic clock, %v by the wall clock, want %v", c.name, mono, wall, ago)
		}
	}
}

// A stamp is believed only up to MaxLag before the read and never after it;
// one that arrived while the read was under way counts.
func TestAdjustAndUse(t *testing.T) {
	pre := time.Now()
	userAt := pre.Add(50 * time.Microsecond)
	for name, c := range map[string]struct {
		stamp  time.Time
		kernel bool
	}{
		"before the read": {pre.Add(-2 * time.Millisecond), true},
		"during the read": {pre.Add(10 * time.Microsecond), true},
		"after the read":  {userAt.Add(time.Microsecond), false},
		"too long ago":    {userAt.Add(-MaxLag - time.Second), false},
	} {
		want := userAt
		if c.kernel {
			want = c.stamp
		}
		if at, kernel := Use(pre, userAt, c.stamp); kernel != c.kernel || at.Sub(want) != 0 {
			t.Errorf("Use, %s: %v from the stamp, kernel %v", name, at.Sub(want), kernel)
		}
		if at, kernel := Adjust(userAt, c.stamp); kernel != c.kernel || at.Sub(want) != 0 {
			t.Errorf("Adjust, %s: %v from the stamp, kernel %v", name, at.Sub(want), kernel)
		}
	}
}

// TestStampIsTheArrival reads datagrams 40 ms after they came, over IPv4 and
// IPv6: the stamp is from their arrival. Nobody holds anything (Hold).
func TestStampIsTheArrival(t *testing.T) {
	if !On() {
		t.Error("On is false where every stamp is an arrival")
	}
	for _, ip := range []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback} {
		rx, err := net.ListenUDP("udp", &net.UDPAddr{IP: ip})
		if err != nil {
			t.Fatal(err)
		}
		defer rx.Close()
		raw, err := rx.SyscallConn()
		if err != nil {
			t.Fatal(err)
		}
		if !Enable(raw, Auto) {
			t.Fatal("the kernel refused the stamps")
		}
		for range 3 {
			sent := time.Now()
			if _, err := rx.WriteToUDP([]byte("x"), rx.LocalAddr().(*net.UDPAddr)); err != nil {
				t.Fatal(err)
			}
			wrote := time.Now()
			time.Sleep(40 * time.Millisecond)
			buf, oob := make([]byte, 16), make([]byte, OOBSize)
			_ = rx.SetReadDeadline(time.Now().Add(5 * time.Second))
			_, oobn, flags, _, err := rx.ReadMsgUDP(buf, oob)
			userAt := time.Now()
			if err != nil {
				t.Fatal(err)
			}
			stamp, ok := Parse(oob[:oobn], flags)
			if !ok {
				t.Fatalf("no stamp in %x", oob[:oobn])
			}
			at, ok := Adjust(userAt, stamp)
			// The clocks are matched to a microsecond or so.
			if !ok || at.Before(sent.Add(-5*time.Microsecond)) || at.After(wrote.Add(20*time.Millisecond)) || userAt.Sub(at) < 20*time.Millisecond {
				t.Fatalf("%v: stamp %v after the send, read %v after it, ok %v", ip, at.Sub(sent), userAt.Sub(sent), ok)
			}
		}
	}
}
