//go:build linux

package icmpx

import (
	"errors"
	"net"
	"runtime"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

const testNetRaw = uint32(1) << unix.CAP_NET_RAW

// testCaps reads (set == nil) or sets the calling thread's capability sets.
func testCaps(set *unix.CapUserData) (unix.CapUserData, error) {
	hdr := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
	var d [2]unix.CapUserData
	if set != nil {
		d[0] = *set
		return d[0], unix.Capset(&hdr, &d[0])
	}
	err := unix.Capget(&hdr, &d[0])
	return d[0], err
}

// onOwnThread runs f on an OS thread of its own whose capability sets change adjusted first;
// f gets them. The thread is never unlocked: it ends with the goroutine, its changed sets with
// it, and no other test runs on it. It fails the test when f does not return within a minute.
func onOwnThread(t *testing.T, change func(*unix.CapUserData), f func(set unix.CapUserData)) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		runtime.LockOSThread()
		d, err := testCaps(nil)
		if err != nil {
			t.Errorf("capget: %v", err)
			return
		}
		if d.Permitted&testNetRaw == 0 {
			t.Error("this test process has no CAP_NET_RAW: the tests run as root with NET_RAW")
			return
		}
		change(&d)
		if _, err := testCaps(&d); err != nil {
			t.Errorf("capset: %v", err)
			return
		}
		f(d)
	}()
	select {
	case <-done:
	case <-time.After(time.Minute):
		t.Fatal("did not return within a minute")
	}
}

// A thread that has CAP_NET_RAW permitted but not effective opens a raw socket all the same,
// and keeps its sets as they were. Rootful Podman on an AppArmor host with no_new_privs: the
// image's binary has NET_RAW permitted only (its file capability), and the kernel refuses the
// signals that would make it effective in every thread (cmd/cloudme-test-agent, ambient_linux.go):
// the capability is raised on the thread that opens the socket, and the hello's raw_socket
// (package caps, through ListenRaw) says what the probes can do.
func TestRawSocketPermittedNotEffective(t *testing.T) {
	onOwnThread(t, func(d *unix.CapUserData) { d.Effective &^= testNetRaw }, func(set unix.CapUserData) {
		c, err := ListenRaw(4)
		if err != nil {
			t.Errorf("raw socket with CAP_NET_RAW permitted, not effective: %v", err)
		} else {
			c.Close()
		}
		if after, err := testCaps(nil); err != nil {
			t.Errorf("capget: %v", err)
		} else if after != set {
			t.Errorf("the thread's capabilities changed: %+v, were %+v", after, set)
		}
	})
}

// Without CAP_NET_RAW permitted there is no raw socket: an error at once (EPERM), the thread's
// sets unchanged.
func TestRawSocketNotPermitted(t *testing.T) {
	onOwnThread(t, func(d *unix.CapUserData) { d.Effective &^= testNetRaw; d.Permitted &^= testNetRaw }, func(set unix.CapUserData) {
		c, err := ListenRaw(4)
		if err == nil {
			c.Close()
			t.Error("a raw socket without CAP_NET_RAW permitted")
		} else if !errors.Is(err, syscall.EPERM) {
			t.Errorf("want EPERM, got %v", err)
		}
		if after, err := testCaps(nil); err != nil {
			t.Errorf("capget: %v", err)
		} else if after != set {
			t.Errorf("the thread's capabilities changed: %+v, were %+v", after, set)
		}
	})
}

// withNetRaw against a stand-in for the kernel: open runs exactly once on every path, with
// CAP_NET_RAW effective exactly when it is permitted and the raise worked, the sets end as
// they were (also when open panics) and the thread is unlocked; only when putting the set back
// fails does the thread keep it, and then it stays locked to the goroutine.
func TestWithNetRawPaths(t *testing.T) {
	errKernel := errors.New("kernel says no")
	for _, tc := range []struct {
		name          string
		eff, prm      uint32
		getErr, raise error
		wantEffAtOpen bool
		wantSets      int
		openErr       error // what open returns (the kernel's answer to socket())
		restore       error // what putting the set back returns
		panics        bool  // open panics
	}{
		{name: "effective already", eff: testNetRaw, prm: testNetRaw, wantEffAtOpen: true},
		{name: "permitted, not effective", prm: testNetRaw, wantEffAtOpen: true, wantSets: 2},
		{name: "not permitted", openErr: syscall.EPERM},
		{name: "capget fails", prm: testNetRaw, getErr: errKernel, openErr: syscall.EPERM},
		{name: "raise fails", prm: testNetRaw, raise: errKernel, wantSets: 1, openErr: syscall.EPERM},
		{name: "restore fails", prm: testNetRaw, restore: errKernel, wantEffAtOpen: true, wantSets: 2},
		{name: "open panics", prm: testNetRaw, panics: true, wantEffAtOpen: true, wantSets: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var d [2]unix.CapUserData
			d[0] = unix.CapUserData{Effective: tc.eff, Permitted: tc.prm}
			start, sets := d, 0
			oldGet, oldSet, oldUnlock := getThreadCaps, setThreadCaps, unlockOSThread
			t.Cleanup(func() { getThreadCaps, setThreadCaps, unlockOSThread = oldGet, oldSet, oldUnlock })
			unlocks := 0
			unlockOSThread = func() { unlocks++; runtime.UnlockOSThread() }
			getThreadCaps = func(out *[2]unix.CapUserData) error {
				if tc.getErr != nil {
					return tc.getErr
				}
				*out = d
				return nil
			}
			setThreadCaps = func(in *[2]unix.CapUserData) error {
				if sets++; sets > 2 {
					t.Fatal("more than a raise and a restore")
				}
				if sets == 1 && tc.raise != nil {
					return tc.raise
				}
				if sets == 2 && tc.restore != nil {
					return tc.restore
				}
				if in[0].Effective&^in[0].Permitted != 0 {
					return syscall.EPERM // as the kernel: effective only within permitted
				}
				d = *in
				return nil
			}
			opens, effAtOpen, panicked := 0, false, false
			var pc net.PacketConn
			var err error
			func() {
				defer func() { panicked = recover() != nil }()
				pc, err = withNetRaw(func() (net.PacketConn, error) {
					opens++
					effAtOpen = d[0].Effective&testNetRaw != 0
					if tc.panics {
						panic("open panics")
					}
					return nil, tc.openErr
				})
			}()
			if panicked != tc.panics {
				t.Fatalf("panicked: %v, want %v", panicked, tc.panics)
			}
			if opens != 1 {
				t.Fatalf("open ran %d times, want once", opens)
			}
			if pc != nil || !errors.Is(err, tc.openErr) {
				t.Fatalf("got %v, %v; want open's answer %v", pc, err, tc.openErr)
			}
			if effAtOpen != tc.wantEffAtOpen {
				t.Fatalf("CAP_NET_RAW effective while open ran: %v, want %v", effAtOpen, tc.wantEffAtOpen)
			}
			if sets != tc.wantSets {
				t.Fatalf("capset ran %d times, want %d", sets, tc.wantSets)
			}
			if tc.restore != nil {
				// The thread keeps CAP_NET_RAW effective, so it must stay locked to this
				// goroutine (and end with it: t.Run's goroutine exits locked).
				if d[0].Effective&testNetRaw == 0 || unlocks != 0 {
					t.Fatalf("restore failed: effective %#x, %d unlocks; want CAP_NET_RAW kept and the thread still locked", d[0].Effective, unlocks)
				}
				return
			}
			if d != start {
				t.Fatalf("the sets ended as %+v, were %+v", d[0], start[0])
			}
			if unlocks != 1 {
				t.Fatalf("the thread was unlocked %d times, want once", unlocks)
			}
		})
	}
}
