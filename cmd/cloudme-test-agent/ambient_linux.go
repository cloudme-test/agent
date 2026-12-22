//go:build linux

package main

import (
	"errors"
	"runtime"
	"syscall"
	"unsafe"
)

const (
	capNetRaw           = 13 // CAP_NET_RAW
	prCapAmbient        = 47 // PR_CAP_AMBIENT
	prCapAmbientIsSet   = 1  // PR_CAP_AMBIENT_IS_SET
	prCapAmbientRaise   = 2  // PR_CAP_AMBIENT_RAISE
	linuxCapabilityVer3 = 0x20080522
)

type capHeader struct {
	version uint32
	pid     int32
}

type capData struct{ effective, permitted, inheritable uint32 }

// keepNetRawAcrossExec makes CAP_NET_RAW effective and ambient (in every thread) when the
// process has it in its permitted set, so that this program can use it and the binaries the
// launcher starts keep it. The Docker image runs the agent as an unprivileged user: the
// image's own binary gets CAP_NET_RAW from its file capability, which is permitted only (not
// effective, so that the binary still starts in a container without NET_RAW, just without
// raw sockets), and an upgrade the agent downloaded into the volume has none and would start
// without it. systemd (AmbientCapabilities) and procd (the capabilities file) make it
// effective and ambient already: then this does nothing. It never adds a capability the
// process does not have.
//
// Release builds have no cgo, and every thread is changed. A build with cgo (go test on a
// machine with a C compiler) can not do that: there the calling thread is changed and stays
// locked to the calling goroutine, which starts the next program; the caller unlocks it
// (runtime.UnlockOSThread) once no exec follows.
//
// Changing every thread takes signals to the process's own threads, which the kernel may
// refuse (signalsReachThreads). Then only the calling thread is made to keep CAP_NET_RAW
// across an exec (inheritable and ambient, locked as with cgo), and the error is
// errSignalsRefused. The effective sets stay as they are: package icmpx raises CAP_NET_RAW in
// the thread that opens a raw socket, for that call.
func keepNetRawAcrossExec() error {
	hdr := capHeader{version: linuxCapabilityVer3}
	var data [2]capData
	if _, _, e := syscall.RawSyscall(syscall.SYS_CAPGET, uintptr(unsafe.Pointer(&hdr)), uintptr(unsafe.Pointer(&data[0])), 0); e != 0 {
		return e
	}
	const bit = 1 << capNetRaw
	if data[0].permitted&bit == 0 {
		return nil
	}
	set, _, e := syscall.RawSyscall6(syscall.SYS_PRCTL, prCapAmbient, prCapAmbientIsSet, capNetRaw, 0, 0, 0)
	ambient := e == 0 && set == 1
	if ambient && data[0].effective&bit != 0 {
		return nil
	}
	// An ambient capability must be in the inheritable set too; a process may add to that
	// set, and to its effective set, what it has in its permitted set. Capabilities belong to
	// threads: all of them get it.
	data[0].inheritable |= bit
	if !signalsReachThreads() {
		// Not made effective here: icmpx raises it where a raw socket is opened.
		if err := keepOnThisThread(&data[0], ambient); err != nil {
			return err
		}
		return errSignalsRefused
	}
	data[0].effective |= bit
	hdr = capHeader{version: linuxCapabilityVer3}
	_, _, e = syscall.AllThreadsSyscall(syscall.SYS_CAPSET, uintptr(unsafe.Pointer(&hdr)), uintptr(unsafe.Pointer(&data[0])), 0)
	if errors.Is(e, syscall.ENOTSUP) {
		return keepOnThisThread(&data[0], ambient)
	}
	if e != 0 {
		return e
	}
	if !ambient {
		if _, _, e := syscall.AllThreadsSyscall6(syscall.SYS_PRCTL, prCapAmbient, prCapAmbientRaise, capNetRaw, 0, 0, 0); e != 0 {
			return e
		}
	}
	return nil
}

// keepOnThisThread sets the calling thread's capabilities to data and raises CAP_NET_RAW in
// its ambient set (unless it is there already), and locks the thread to the calling
// goroutine, which starts the next program; the caller unlocks it once no exec follows.
func keepOnThisThread(data *capData, ambient bool) error {
	runtime.LockOSThread()
	hdr := capHeader{version: linuxCapabilityVer3}
	if _, _, e := syscall.RawSyscall(syscall.SYS_CAPSET, uintptr(unsafe.Pointer(&hdr)), uintptr(unsafe.Pointer(data)), 0); e != 0 {
		return e
	}
	if !ambient {
		if _, _, e := syscall.RawSyscall6(syscall.SYS_PRCTL, prCapAmbient, prCapAmbientRaise, capNetRaw, 0, 0, 0); e != 0 {
			return e
		}
	}
	return nil
}

// signalsReachThreads reports whether the kernel lets this process signal its own threads.
// syscall.AllThreadsSyscall makes the other threads run the system call from a signal
// handler: it sends each one a signal, ignores an error of that send and then waits for
// every thread for ever, with the world stopped. Rootful Podman with crun and
// NoNewPrivileges on an AppArmor host (Debian 13, Ubuntu 24.04) runs the container under the
// stacked label containers-default-<version>//&crun, which its profile does not let signal
// itself (EACCES): the agent hung at start. Signal 0 is not checked there, any other signal
// is: the probe is SIGURG, which the Go runtime takes as a spurious preemption request and
// otherwise ignores.
func signalsReachThreads() bool {
	return syscall.Tgkill(syscall.Getpid(), syscall.Gettid(), syscall.SIGURG) == nil
}
