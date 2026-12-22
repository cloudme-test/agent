//go:build linux

package icmpx

import (
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"go.cloud.me/test-agent/probe/rxstamp"
)

// echoStamped sends one echo through d and returns the packet and its send time.
func echoStamped(t *testing.T, d *Demux, seq int, timeout time.Duration) (Packet, time.Time, bool) {
	t.Helper()
	k := d.EchoKey(seq)
	ch := d.Register(k)
	defer d.Unregister(k)
	sent, err := d.SendEcho(seq, 0, make([]byte, 56))
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	select {
	case p := <-ch:
		return p, sent, true
	case <-time.After(timeout):
		return Packet{}, sent, false
	}
}

// TestEchoKernelStamps: on raw and ping sockets, IPv4 and IPv6, with either
// layout of the stamp, an echo reply carries the kernel's receive time, which
// lies between the send and the read. The holder keeps stamping on (as ping
// tasks take it): without it each new socket switches stamping on anew, and
// its first reply may come before the switch (stamped at the read, which Use
// rejects: TestFirstReplyWithoutHolder).
func TestEchoKernelStamps(t *testing.T) {
	defer rxstamp.Hold()()
	type socket struct {
		name string
		fam  int
		ping bool
		mode rxstamp.Mode
	}
	var socks []socket
	for _, fam := range []int{4, 6} {
		for _, ping := range []bool{false, true} {
			for _, m := range []rxstamp.Mode{rxstamp.Auto, rxstamp.Old} {
				socks = append(socks, socket{fmt.Sprintf("v%d ping=%v mode=%d", fam, ping, m), fam, ping, m})
			}
		}
	}
	for _, s := range socks {
		t.Run(s.name, func(t *testing.T) {
			var c *Conn
			var err error
			if s.ping {
				if c, err = Listen(s.fam, true); err == nil && c.Mode() != ModePing {
					c.Close()
					t.Fatal("no ping sockets here: net.ipv4.ping_group_range excludes this group (Docker and openwrt-exec-all.sh allow every group)")
				}
			} else {
				c, err = ListenRaw(s.fam)
			}
			if err != nil {
				t.Fatalf("no ICMPv%d socket (the tests run as root with NET_RAW): %v", s.fam, err)
			}
			if !c.s.enableStamps(s.mode) {
				c.Close()
				t.Fatalf("the kernel refused receive stamps (mode %d)", s.mode)
			}
			dst := netip.MustParseAddr("127.0.0.1")
			if s.fam == 6 {
				dst = netip.IPv6Loopback()
			}
			d := NewDemux(c, dst)
			defer d.Close()
			for seq := 1; seq <= 5; seq++ {
				p, sent, ok := echoStamped(t, d, seq, 2*time.Second)
				if !ok {
					if s.fam == 6 && seq == 1 {
						t.Fatal("no IPv6 echo reply on loopback (the CI containers answer on ::1)")
					}
					t.Fatalf("no echo reply %d", seq)
				}
				if p.Kind != KindEchoReply || !p.Kernel || p.At.Before(sent) || p.At.After(p.UserAt) {
					t.Fatalf("reply %d: %+v (sent %v)", seq, p, sent)
				}
				if seq == 5 {
					t.Logf("RTT %v by the kernel's stamp, %v by the read", p.At.Sub(sent), p.UserAt.Sub(sent))
				}
			}
		})
	}
}

// TestEchoWithoutStamps: a Conn that did not ask for stamps keeps the read
// time.
func TestEchoWithoutStamps(t *testing.T) {
	c, err := ListenRaw(4)
	if err != nil {
		t.Fatalf("no raw socket (the tests run as root with NET_RAW): %v", err)
	}
	d := NewDemux(c, netip.MustParseAddr("127.0.0.1"))
	defer d.Close()
	p, _, ok := echoStamped(t, d, 1, 2*time.Second)
	if !ok || p.Kernel || !p.At.Equal(p.UserAt) {
		t.Fatalf("%+v %v", p, ok)
	}
}

// busyEnv makes the test binary a busy loop (TestBusyLoop) for the
// saturation test.
const busyEnv = "CMT_ICMPX_BUSY_LOOP"

// TestBusyLoop is not a test: started by TestKernelStampTailUnderSaturation
// with busyEnv set, it keeps a CPU busy until it is killed, its parent goes
// away (it also gets SIGKILL then, Pdeathsig) or ten minutes have passed (an
// emulated guest is slow).
func TestBusyLoop(t *testing.T) {
	if os.Getenv(busyEnv) != "1" {
		t.Skip("helper process of TestKernelStampTailUnderSaturation")
	}
	parent, end := os.Getppid(), time.Now().Add(10*time.Minute)
	for i := 0; ; i++ {
		if i%(1<<22) == 0 && (os.Getppid() != parent || time.Now().After(end)) {
			return
		}
	}
}

// pinTo moves every thread of this process to cpus (threads started later
// inherit the mask from the thread that starts them).
func pinTo(t *testing.T, cpus unix.CPUSet) {
	t.Helper()
	ents, err := os.ReadDir("/proc/self/task")
	if err != nil {
		t.Fatalf("no /proc/self/task (every Linux has it): %v", err)
	}
	for _, e := range ents {
		tid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		if err := unix.SchedSetaffinity(tid, &cpus); err != nil && err != unix.ESRCH {
			t.Fatalf("cannot pin thread %d to the CPUs this process may use: %v", tid, err)
		}
	}
}

func percentiles(ds []time.Duration) (p50, p90, p99, maxd time.Duration) {
	s := slices.Clone(ds)
	slices.Sort(s)
	at := func(q float64) time.Duration { return s[min(len(s)-1, int(q*float64(len(s))))] }
	return at(0.5), at(0.9), at(0.99), s[len(s)-1]
}

// TestKernelStampTailUnderSaturation is the reason for the stamps: echoes to
// 127.0.0.1 while busy processes (four per CPU) keep the CPUs this process
// runs on busy (two of them, or the one there is).
// The read time then carries the scheduling delay of the reading goroutine
// (a tail of milliseconds), the kernel's stamp does not. Every RTT by the
// stamp is at most the RTT by the read; with a saturated CPU (read p99 above
// 2 ms) the stamp's p99 is below the read's. The numbers are logged.
func TestKernelStampTailUnderSaturation(t *testing.T) {
	if testing.Short() {
		t.Skip("takes several seconds")
	}
	defer rxstamp.Hold()()
	c, err := Listen(4, true)
	if err != nil {
		t.Fatalf("no ICMP socket (the tests run as root with NET_RAW, ping sockets allowed): %v", err)
	}
	if !c.EnableRxStamps() {
		c.Close()
		t.Fatal("the kernel refused receive stamps")
	}
	var allowed unix.CPUSet
	if err := unix.SchedGetaffinity(0, &allowed); err != nil {
		t.Fatalf("no CPU affinity (sched_getaffinity works on every Linux): %v", err)
	}
	var two unix.CPUSet
	for cpu := 0; cpu < 1024 && two.Count() < 2; cpu++ {
		if allowed.IsSet(cpu) {
			two.Set(cpu)
		}
	}
	runtime.LockOSThread() // the pinning below must not miss this thread
	defer runtime.UnlockOSThread()
	pinTo(t, two)
	defer pinTo(t, allowed)

	const busyPerCPU, samples = 4, 2000
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var children []*exec.Cmd
	for range busyPerCPU * two.Count() {
		cmd := exec.Command(exe, "-test.run=^TestBusyLoop$")
		cmd.Env = append(os.Environ(), busyEnv+"=1")
		cmd.Dir = filepath.Dir(exe)
		// Killed with this process however it ends (a test timeout, SIGKILL). The
		// fork happens on this locked thread, whose end is what Pdeathsig watches.
		cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
		children = append(children, cmd)
	}
	time.Sleep(200 * time.Millisecond) // let them get going
	running := func() (n int) {
		for _, c := range children {
			if b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", c.Process.Pid)); err == nil && !strings.Contains(string(b), ") Z ") {
				n++
			}
		}
		return n
	}
	before := running()

	d := NewDemux(c, netip.MustParseAddr("127.0.0.1"))
	defer d.Close()
	var kernel, user []time.Duration
	unstamped := 0
	for seq := 1; seq <= samples; seq++ {
		p, sent, ok := echoStamped(t, d, seq, 5*time.Second)
		if !ok {
			continue
		}
		u := p.UserAt.Sub(sent)
		k := u
		if p.Kernel {
			k = p.At.Sub(sent) // never above u: Adjust only moves the read time back
		} else {
			unstamped++
		}
		kernel, user = append(kernel, k), append(user, u)
		time.Sleep(time.Millisecond)
	}
	if len(user) < samples*9/10 || unstamped > len(user)/100 {
		t.Fatalf("%d of %d echoes answered, %d without a stamp", len(user), samples, unstamped)
	}
	if before != len(children) {
		t.Fatalf("busy processes running: %d of %d before the echoes", before, len(children))
	}
	if after := running(); after != len(children) {
		t.Logf("only %d of %d busy processes were still running after the echoes", after, len(children))
	}
	k50, k90, k99, kmax := percentiles(kernel)
	u50, u90, u99, umax := percentiles(user)
	t.Logf("%d echoes on %d CPU(s) with %d busy processes (%s, %s): RTT p50/p90/p99/max by the read %v/%v/%v/%v, by the kernel's stamp %v/%v/%v/%v",
		len(user), two.Count(), len(children), runtime.GOARCH, map[Mode]string{ModePing: "ping socket", ModeRaw: "raw socket"}[c.Mode()],
		u50, u90, u99, umax, k50, k90, k99, kmax)
	if u99 <= 2*time.Millisecond {
		t.Logf("NOT SATURATED: the read p99 %v stayed at or below 2 ms, so the tail comparison was not checked", u99)
		return
	}
	if k99 >= u99 {
		t.Fatalf("saturated (read p99 %v), but the stamp's p99 %v is not below it", u99, k99)
	}
}

// TestFirstReplyWithoutHolder: a reply the kernel did not stamp on arrival
// (stamping was still being switched on) is never labelled kernel; its RTT is
// the read's. Whatever the kernel does, a reply is either stamped before the
// read or not kernel.
func TestFirstReplyWithoutHolder(t *testing.T) {
	for range 5 {
		c, err := Listen(4, true)
		if err != nil {
			t.Fatalf("no ICMP socket (the tests run as root with NET_RAW, ping sockets allowed): %v", err)
		}
		c.EnableRxStamps()
		d := NewDemux(c, netip.MustParseAddr("127.0.0.1"))
		p, sent, ok := echoStamped(t, d, 1, 2*time.Second)
		d.Close()
		if !ok {
			t.Fatal("no echo reply")
		}
		if p.Kernel && (!p.At.Before(p.UserAt) || p.At.Before(sent)) {
			t.Fatalf("a kernel time not between the send and the read: %+v (sent %v)", p, sent)
		}
		if !p.Kernel && !p.At.Equal(p.UserAt) {
			t.Fatalf("not kernel, but not the read time: %+v", p)
		}
	}
}

// A socket that asked for stamps while the kernel was known to stamp on
// arrival (the holder held, rxstamp.On) takes a stamp at or after the start of
// a read: an answer that arrived while the reader was still reading the one
// before (traceroute's answers come in bursts). Any other socket keeps Use's
// rule and the read time.
func TestStampDuringRead(t *testing.T) {
	pre := time.Now()
	userAt := pre.Add(50 * time.Microsecond)
	during := pre.Round(-1).Add(10 * time.Microsecond)
	s := &linuxSock{}
	if at, kernel := s.receiveTime(pre, userAt, during); kernel || !at.Equal(userAt) {
		t.Fatalf("no arrivals: %v %v", at, kernel)
	}
	s.arrivals.Store(true)
	at, kernel := s.receiveTime(pre, userAt, during)
	if !kernel || at.Before(pre) || !at.Before(userAt) || userAt.Sub(at) != 40*time.Microsecond {
		t.Fatalf("arrivals: %v %v (read %v..%v)", at, kernel, pre, userAt)
	}
	if _, kernel := s.receiveTime(pre, userAt, userAt.Round(-1).Add(time.Millisecond)); kernel {
		t.Fatal("a stamp after the read returned counted")
	}

	release := rxstamp.Hold()
	defer release()
	c, err := Listen(4, true)
	if err != nil {
		t.Fatalf("no ICMP socket (the tests run as root with NET_RAW, ping sockets allowed): %v", err)
	}
	defer c.Close()
	if !c.EnableRxStamps() {
		t.Fatal("the kernel refused receive stamps")
	}
	if !rxstamp.On() || !c.s.(*linuxSock).arrivals.Load() {
		t.Fatalf("held: On %v, arrivals %v", rxstamp.On(), c.s.(*linuxSock).arrivals.Load())
	}
}
