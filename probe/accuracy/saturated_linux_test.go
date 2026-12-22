//go:build linux && netlab && !race

package accuracy

import (
	"context"
	"fmt"
	"net"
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

	"go.cloud.me/test-agent/internal/netlab"
	"go.cloud.me/test-agent/netguard/netguardtest"
	"go.cloud.me/test-agent/probe/pingprobe"
	"go.cloud.me/test-agent/probe/traceprobe"
	"go.cloud.me/test-agent/proto"
)

// A saturated node: this process pinned to two CPUs that four busy processes
// each keep busy. A probe that reads its answers through the Go poller then
// wakes up to milliseconds late now and then (a p99 of about 4 ms on the CI
// host); the kernel's own times do not.

// satDelay is added per direction: every round trip grows by 2·satDelay.
const satDelay = 5 * time.Millisecond

// busyEnv makes the test binary a busy loop (TestBusyLoop).
const busyEnv = "CMT_ACCURACY_BUSY_LOOP"

// TestBusyLoop is not a test: started by saturate with busyEnv set, it keeps
// a CPU busy until it is killed, its parent goes away (it gets SIGKILL then,
// Pdeathsig) or ten minutes have passed.
func TestBusyLoop(t *testing.T) {
	if os.Getenv(busyEnv) != "1" {
		t.Skip("helper process of the saturated tests")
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

// saturate pins this process to two CPUs and starts four busy processes per
// CPU on them, until the test ends. It must run on the test's own goroutine,
// which it locks to its thread (the fork happens on it, and its end is what
// Pdeathsig watches). It returns a check that the busy processes still run.
func saturate(t *testing.T) (running func() bool) {
	t.Helper()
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
	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)
	pinTo(t, two)
	t.Cleanup(func() { pinTo(t, allowed) })
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var children []*exec.Cmd
	for range 4 * two.Count() {
		cmd := exec.Command(exe, "-test.run=^TestBusyLoop$")
		cmd.Env = append(os.Environ(), busyEnv+"=1")
		cmd.Dir = filepath.Dir(exe)
		cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
		children = append(children, cmd)
	}
	time.Sleep(200 * time.Millisecond) // let them get going
	return func() bool {
		for _, c := range children {
			b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", c.Process.Pid))
			if err != nil || strings.Contains(string(b), ") Z ") {
				return false
			}
		}
		return true
	}
}

// pct is the nearest-rank q-quantile of xs.
func pct(xs []float64, q float64) float64 {
	s := slices.Clone(xs)
	slices.Sort(s)
	return s[min(len(s)-1, int(q*float64(len(s))))]
}

// withinP99 checks the p99 of xs against the injected round trip want, with
// the tolerance of the accuracy tests (max(2 ms, 5 %)), and logs the spread.
func withinP99(t *testing.T, what string, xs []float64, want float64) {
	t.Helper()
	tol := max(2, 0.05*want)
	p50, p90, p99, worst := pct(xs, 0.5), pct(xs, 0.9), pct(xs, 0.99), pct(xs, 1)
	msg := fmt.Sprintf("%s: %d samples, p50/p90/p99/max %.3f/%.3f/%.3f/%.3f ms, injected %.1f ± %.1f ms", what, len(xs), p50, p90, p99, worst, want, tol)
	if p99 > want+tol || p50 < want-tol {
		t.Error(msg)
	} else {
		t.Log(msg)
	}
}

// TestSaturatedTraceMTR: traceroute and MTR through a chain of two routers
// whose first link adds satDelay each way, on the saturated node. The ICMP
// and UDP probes end their RTTs at the kernel's receive stamps (rx_clock
// kernel), so even the p99 over all hops stays within the tolerance of the
// injected round trip; a TCP trace's last hop is the agent's time (rx_clock
// mixed), and its spread is only logged.
func TestSaturatedTraceMTR(t *testing.T) {
	if testing.Short() {
		t.Skip("takes several seconds")
	}
	c := netlab.NewChain(t, 2, satDelay)
	rtt := rttMs(satDelay)
	running := saturate(t)
	guard := netguardtest.Loopback(t, c.Target)
	// Three TTLs at a time and a pause between traces: the routers' ICMP
	// errors stay well below the kernel's global ICMP rate limit (1000/s).
	env := traceprobe.Env{Guard: guard, Resolver: net.DefaultResolver, ProbeTimeout: time.Second, Window: 3, RoundInterval: 20 * time.Millisecond}
	const traces = 120
	for _, protocol := range []string{"icmp", "udp", "tcp"} {
		port := map[string]int{"icmp": 0, "udp": 33434, "tcp": 80}[protocol]
		var routers, target []float64
		lost, sent := 0, 0
		clocks := map[string]int{}
		for range traces {
			res, err := traceprobe.Trace(context.Background(), env, proto.TraceParams{Host: c.Target.String(), Protocol: protocol, Port: port, MaxHops: 30, Queries: 3},
				func(proto.TraceHop) {})
			if err != nil {
				t.Fatalf("%s: %v", protocol, err)
			}
			clocks[res.RxClock]++
			for _, h := range res.Hops {
				for _, r := range h.RTTs {
					sent++
					switch {
					case r < 0:
						lost++
					case h.TTL == 3:
						target = append(target, r)
					default:
						routers = append(routers, r)
					}
				}
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Logf("%s: rx_clock of %d traces %v, %d of %d probes lost", protocol, traces, clocks, lost, sent)
		if lost > sent/10 || len(routers) == 0 || len(target) == 0 {
			t.Fatalf("%s: %d of %d probes lost (routers %d, target %d answered)", protocol, lost, sent, len(routers), len(target))
		}
		if protocol == "tcp" {
			if clocks[proto.RxClockMixed] != traces {
				t.Errorf("tcp: rx_clock %v, want mixed for every trace", clocks)
			}
			withinP99(t, "tcp routers (kernel)", routers, rtt)
			pctLog(t, "tcp target (agent's time, not checked)", target, rtt)
			continue
		}
		// Every answer carries the kernel's stamp, also one that arrived in a
		// burst while the reader was still reading the one before.
		if clocks[proto.RxClockKernel] != traces {
			t.Errorf("%s: rx_clock %v, want kernel for every trace", protocol, clocks)
		}
		withinP99(t, protocol, append(routers, target...), rtt)
	}

	mres, err := traceprobe.MTR(context.Background(), env, proto.MTRParams{Host: c.Target.String(), Protocol: "icmp", MaxHops: 30, Rounds: 60},
		func(proto.MTRRound) {})
	if err != nil {
		t.Fatal(err)
	}
	if mres.RxClock != proto.RxClockKernel || len(mres.Hops) != 3 {
		t.Fatalf("mtr: %+v", mres)
	}
	for _, h := range mres.Hops {
		within(t, fmt.Sprintf("mtr hop %d avg (worst %.3f ms, %d of %d lost)", h.TTL, h.WorstMs, h.Lost, h.Sent), h.AvgMs, rtt)
	}
	if !running() {
		t.Fatal("a busy process ended early: the node was not saturated throughout")
	}
}

// pctLog logs the spread of xs.
func pctLog(t *testing.T, what string, xs []float64, want float64) {
	t.Helper()
	t.Logf("%s: %d samples, p50/p90/p99/max %.3f/%.3f/%.3f/%.3f ms, injected %.1f ms", what, len(xs),
		pct(xs, 0.5), pct(xs, 0.9), pct(xs, 0.99), pct(xs, 1), want)
}

// TestSaturatedTCPing compares the two times TCPing records for every
// connect on the saturated node, with satDelay added each way on loopback: the
// agent's own (the RTTs, rx_clock user), which carries the poller's wake-up
// tail, and the kernel's (tcp_rtt_us), which must stay within the tolerance of
// the injected round trip at the p99 and never exceed the agent's time. When
// the agent's p99 is more than 2 ms late the node was saturated, and the
// kernel's p99 must be below it.
func TestSaturatedTCPing(t *testing.T) {
	if testing.Short() {
		t.Skip("takes several seconds")
	}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	port := l.Addr().(*net.TCPAddr).Port
	netlab.DelayPorts(t, satDelay, port)
	rtt := rttMs(satDelay)
	running := saturate(t)
	pe := pingprobe.Env{Guard: netguardtest.Loopback(t, lo), Resolver: net.DefaultResolver, Interval: 15 * time.Millisecond}
	var user, kernel []float64
	none := 0
	for range 15 {
		res, err := pingprobe.TCPing(context.Background(), pe, proto.TCPingParams{Host: "127.0.0.1", Port: port, Count: proto.MaxCount, TimeoutMs: 2000})
		if err != nil {
			t.Fatal(err)
		}
		if res.RxClock != proto.RxClockUser || len(res.TCPRTTMicros) != len(res.Stats.RTTs) {
			t.Fatalf("result %+v", res)
		}
		for i, r := range res.Stats.RTTs {
			if r < 0 {
				continue
			}
			us := res.TCPRTTMicros[i]
			if us < 0 {
				none++
				continue
			}
			k := float64(us) / 1000
			if k > r+0.001 {
				t.Fatalf("probe %d: kernel %.3f ms above the agent's %.3f ms", i+1, k, r)
			}
			user, kernel = append(user, r), append(kernel, k)
		}
	}
	if len(user) < 270 || none > len(user)/100 {
		t.Fatalf("%d connects with both times, %d without the kernel's", len(user), none)
	}
	if !running() {
		t.Fatal("a busy process ended early: the node was not saturated throughout")
	}
	pctLog(t, "tcping, agent's time (connect_ms)", user, rtt)
	withinP99(t, "tcping, kernel (tcp_rtt_us)", kernel, rtt)
	if u99 := pct(user, 0.99); u99 <= rtt+2 {
		t.Logf("NOT SATURATED: the agent's p99 %.3f ms stayed within 2 ms of the injected round trip", u99)
	} else if k99 := pct(kernel, 0.99); k99 >= u99 {
		t.Errorf("saturated (agent's p99 %.3f ms), but the kernel's p99 %.3f ms is not below it", u99, k99)
	}
}
