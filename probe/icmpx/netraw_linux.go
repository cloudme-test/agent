//go:build linux

package icmpx

import (
	"net"
	"runtime"

	"golang.org/x/sys/unix"
)

// The calling thread's capability sets (capget and capset with pid 0); variables so that the
// tests can stand in for the kernel.
var (
	getThreadCaps = func(d *[2]unix.CapUserData) error {
		return unix.Capget(&unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}, &d[0])
	}
	setThreadCaps = func(d *[2]unix.CapUserData) error {
		return unix.Capset(&unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}, &d[0])
	}
	unlockOSThread = runtime.UnlockOSThread
)

// withNetRaw runs open (which opens a raw socket) on a locked OS thread that has CAP_NET_RAW
// effective while it runs, when the process has the capability at all. The kernel checks it in
// the thread that calls socket(), and nothing done with the socket afterwards needs it. Where
// CAP_NET_RAW is permitted but not effective it is raised in this thread's effective set for the
// call and the set is put back as it was. That is the agent's case under rootful Podman on an
// AppArmor host with no_new_privs: the image's binary has CAP_NET_RAW permitted only (its file
// capability), and the kernel refuses the signals that would make it effective in every thread
// (cmd/cloudme-test-agent, keepNetRawAcrossExec). Elsewhere it is effective already (systemd,
// procd, Docker after keepNetRawAcrossExec, root) or not permitted, and open runs as it is.
// open runs exactly once whatever happens; it fails as before without the capability.
//
// The set is put back in a deferred call that runs before the thread is unlocked, so also
// when open panics. Should putting it back fail (lowering the effective set is always
// allowed, so it should not), the thread is not unlocked: it stays with the calling goroutine
// and ends with it, and no other goroutine runs with CAP_NET_RAW effective.
func withNetRaw(open func() (net.PacketConn, error)) (net.PacketConn, error) {
	runtime.LockOSThread()
	unlock := true
	defer func() {
		if unlock {
			unlockOSThread()
		}
	}()
	const bit = 1 << unix.CAP_NET_RAW
	var d [2]unix.CapUserData
	if err := getThreadCaps(&d); err != nil || d[0].Permitted&bit == 0 || d[0].Effective&bit != 0 {
		return open()
	}
	was := d
	d[0].Effective |= bit
	if err := setThreadCaps(&d); err != nil {
		return open()
	}
	defer func() { unlock = setThreadCaps(&was) == nil }()
	return open()
}
