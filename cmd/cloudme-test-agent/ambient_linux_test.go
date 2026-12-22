//go:build linux

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// capLine returns the capability set NAME (CapPrm, CapAmb, ...) of a /proc/<pid>/status text.
func capLine(t *testing.T, status, name string) uint64 {
	t.Helper()
	for _, l := range strings.Split(status, "\n") {
		if v, ok := strings.CutPrefix(l, name+":"); ok {
			n, err := strconv.ParseUint(strings.TrimSpace(v), 16, 64)
			if err != nil {
				t.Fatal(err)
			}
			return n
		}
	}
	t.Fatalf("no %s in %q", name, status)
	return 0
}

// The ambient capability is raised in a child process of the test (it changes the
// process for good), which then starts /bin/cat on its own status: what an exec keeps.
// The test binary links cgo wherever a C compiler is (the CI's golang image), so this
// takes keepNetRawAcrossExec's path for cgo: only the calling thread changes.
func TestKeepNetRawAcrossExec(t *testing.T) {
	if os.Getenv("CMT_TEST_AMBIENT_HELPER") == "1" {
		ambientHelper()
	}
	runAmbientHelper(t, os.Args[0])
}

// Release builds have no cgo (CGO_ENABLED=0): there keepNetRawAcrossExec changes every
// thread, the thread group leader's too. The same helper, from a test binary built so
// (without this test only the path with cgo would be tested).
func TestKeepNetRawAcrossExecWithoutCgo(t *testing.T) {
	cgo, leader := runAmbientHelper(t, buildWithoutCgo(t))
	if cgo != "CGO_ENABLED=0" {
		t.Fatalf("the helper was built with %s, want CGO_ENABLED=0", cgo)
	}
	const bit = uint64(1) << capNetRaw
	if capLine(t, leader, "CapAmb")&bit == 0 || capLine(t, leader, "CapInh")&bit == 0 {
		t.Fatalf("without cgo every thread changes, but the thread group leader did not:\n%s", leader)
	}
}

// The kernel may refuse the signals the process sends to its own threads: rootful Podman
// with crun and NoNewPrivileges on an AppArmor host (Debian 13, Ubuntu 24.04) runs the
// container under a stacked AppArmor label that may not signal itself. There
// syscall.AllThreadsSyscall, which reaches the other threads with a signal, waits for them
// for ever, and the agent hung at start. The helper, built without cgo, refuses them with a
// seccomp filter (tgkill fails with EACCES, as under that label): keepNetRawAcrossExec
// must return and still keep CAP_NET_RAW for the program the calling thread starts.
func TestKeepNetRawAcrossExecSignalsDenied(t *testing.T) {
	cgo, _ := runAmbientHelper(t, buildWithoutCgo(t), "CMT_TEST_AMBIENT_DENY_SIGNALS=1")
	if cgo != "CGO_ENABLED=0" {
		t.Fatalf("the helper was built with %s, want CGO_ENABLED=0", cgo)
	}
}

// buildWithoutCgo builds this package's test binary with CGO_ENABLED=0 and returns its path.
func buildWithoutCgo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("go"); err != nil {
		t.Fatal("no go command to build the test binary without cgo: the tests run where go is (the golang image of scripts/ci/run-go.sh)")
	}
	bin := filepath.Join(t.TempDir(), "agent.test")
	build := exec.Command("go", "test", "-c", "-o", bin, ".")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go test -c: %v\n%s", err, out)
	}
	return bin
}

// ambientHelper runs keepNetRawAcrossExec and prints the build's CGO_ENABLED, the
// calling thread's status, the thread group leader's and that of a program started
// afterwards, then exits. With CMT_TEST_AMBIENT_DENY_SIGNALS=1 the process may not
// signal its own threads first (denySignals).
func ambientHelper() {
	deny := os.Getenv("CMT_TEST_AMBIENT_DENY_SIGNALS") == "1"
	if deny {
		if err := denySignals(); err != nil {
			fmt.Println("ERROR", err)
			os.Exit(1)
		}
	}
	// Refused signals: only the calling thread can change, and keepNetRawAcrossExec says so.
	if err := keepNetRawAcrossExec(); deny && !errors.Is(err, errSignalsRefused) {
		fmt.Println("ERROR want errSignalsRefused, got", err)
		os.Exit(1)
	} else if !deny && err != nil {
		fmt.Println("ERROR", err)
		os.Exit(1)
	}
	cgo := "?"
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, s := range bi.Settings {
			if s.Key == "CGO_ENABLED" {
				cgo = s.Value
			}
		}
	}
	// The calling thread's status: with cgo linked, keepNetRawAcrossExec can only change
	// the calling thread (AllThreadsSyscall returns ENOTSUP) and keeps it locked to this
	// goroutine; /proc/self/status is the thread group leader's, which this goroutine may
	// not run on. Without cgo every thread changed.
	self, _ := os.ReadFile("/proc/thread-self/status")
	leader, _ := os.ReadFile("/proc/self/status")
	child, err := exec.Command("/bin/cat", "/proc/self/status").Output()
	if err != nil {
		fmt.Println("ERROR", err)
		os.Exit(1)
	}
	fmt.Print(strings.Join([]string{"CGO_ENABLED=" + cgo, string(self), string(leader), string(child)}, "\n=====\n"))
	os.Exit(0)
}

// denySignals makes tgkill fail with EACCES in every thread of this process, as the
// AppArmor label of rootful Podman with crun and NoNewPrivileges does: a seccomp filter
// for all threads (SECCOMP_FILTER_FLAG_TSYNC; it needs no_new_privs). Programs started
// afterwards inherit it, which /bin/cat does not mind.
func denySignals() error {
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return fmt.Errorf("no_new_privs: %w", err)
	}
	filter := []unix.SockFilter{
		{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: 0}, // seccomp_data.nr
		{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, Jt: 0, Jf: 1, K: unix.SYS_TGKILL},
		{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ERRNO | uint32(unix.EACCES)},
		{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ALLOW},
	}
	prog := unix.SockFprog{Len: uint16(len(filter)), Filter: &filter[0]}
	if _, _, e := unix.Syscall(unix.SYS_SECCOMP, unix.SECCOMP_SET_MODE_FILTER, unix.SECCOMP_FILTER_FLAG_TSYNC,
		uintptr(unsafe.Pointer(&prog))); e != 0 {
		return fmt.Errorf("seccomp: %w", e)
	}
	if err := unix.Tgkill(unix.Getpid(), unix.Gettid(), unix.SIGURG); !errors.Is(err, unix.EACCES) {
		return fmt.Errorf("the seccomp filter does not refuse tgkill: %v", err)
	}
	return nil
}

// runAmbientHelper runs bin as the helper, with the variables env added, and checks what
// every run must show: the calling thread has CAP_NET_RAW effective, ambient and
// inheritable, and a program started afterwards has it. It returns the build's
// CGO_ENABLED line and the thread group leader's status. A helper that does not end within
// a minute (it takes well under a second) is killed: keepNetRawAcrossExec did not return.
func runAmbientHelper(t *testing.T, bin string, env ...string) (cgo, leader string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "-test.run=^TestKeepNetRawAcrossExec$")
	cmd.Env = append(append(os.Environ(), env...), "CMT_TEST_AMBIENT_HELPER=1")
	out, err := cmd.Output()
	if ctx.Err() != nil {
		t.Fatalf("the helper did not end within a minute (keepNetRawAcrossExec does not return): %v\n%s", err, out)
	}
	if err != nil {
		t.Fatalf("helper: %v\n%s", err, out)
	}
	parts := strings.Split(string(out), "\n=====\n")
	if len(parts) != 4 {
		t.Fatalf("helper output: %q", out)
	}
	cgo, self, leader, child := parts[0], parts[1], parts[2], parts[3]
	const bit = uint64(1) << capNetRaw
	if capLine(t, self, "CapPrm")&bit == 0 {
		if capLine(t, self, "CapAmb")&bit != 0 {
			t.Fatal("CAP_NET_RAW became ambient without being permitted")
		}
		t.Fatal("this test process has no CAP_NET_RAW: the tests run as root with NET_RAW (scripts/ci/run-go.sh), where it has")
	}
	if capLine(t, self, "CapAmb")&bit == 0 || capLine(t, self, "CapInh")&bit == 0 || capLine(t, self, "CapEff")&bit == 0 {
		t.Fatalf("CAP_NET_RAW is not effective, ambient and inheritable after keepNetRawAcrossExec:\n%s", self)
	}
	if capLine(t, child, "CapPrm")&bit == 0 {
		t.Fatalf("a program started afterwards has no CAP_NET_RAW:\n%s", child)
	}
	if os.Getuid() != 0 && capLine(t, child, "CapAmb")&bit == 0 { // root gets its capabilities anyway
		t.Fatalf("a program started afterwards has CAP_NET_RAW, but not as an ambient one:\n%s", child)
	}
	// Nothing but CAP_NET_RAW is added to the ambient set.
	if amb := capLine(t, self, "CapAmb") &^ capLine(t, self, "CapPrm"); amb != 0 {
		t.Fatalf("ambient capabilities %x that are not permitted", amb)
	}
	return cgo, leader
}
