//go:build linux

package perf

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// onWorkerThread runs f on a locked thread that is not the main thread (the
// runtime never ends the main thread, so a test must not leave it at another
// nice value) and waits for it. The thread is unlocked when f returns true
// (its nice value is back), else it ends with the goroutine.
func onWorkerThread(f func() (unlock bool)) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		runtime.LockOSThread()
		if unix.Gettid() == unix.Getpid() {
			onWorkerThread(f) // this lock keeps the next goroutine off the main thread
			runtime.UnlockOSThread()
			return
		}
		if f() {
			runtime.UnlockOSThread()
		}
	}()
	<-done
}

// TestLowerPriority: the measuring thread goes to nice 10 and back, and a
// thread the owner set lower already stays where it is.
func TestLowerPriority(t *testing.T) {
	type nices struct {
		before, lowered, restored, kept int
		restoredOK, keptOK              bool
	}
	done := make(chan nices, 1)
	onWorkerThread(func() bool {
		tid := unix.Gettid()
		nice := func() int {
			raw, err := unix.Getpriority(unix.PRIO_PROCESS, tid)
			if err != nil {
				return -100
			}
			return 20 - raw
		}
		var n nices
		n.before = nice()
		restore := lowerPriority()
		n.lowered = nice()
		n.restoredOK = restore()
		n.restored = nice()
		_ = unix.Setpriority(unix.PRIO_PROCESS, tid, 15)
		restore = lowerPriority()
		n.kept = nice()
		n.keptOK = restore()
		done <- n
		return unix.Setpriority(unix.PRIO_PROCESS, tid, n.before) == nil && nice() == n.before
	})
	n := <-done
	if n.before < cpuNice && n.lowered != cpuNice {
		t.Fatalf("nice %d, then %d after lowerPriority; want %d", n.before, n.lowered, cpuNice)
	}
	// Raising the priority again needs CAP_SYS_NICE (a router's root has it, a
	// container's root usually not): restore says whether it worked.
	if n.restoredOK != (n.restored == n.before) {
		t.Fatalf("restore reported %v with nice %d, before %d", n.restoredOK, n.restored, n.before)
	}
	if n.kept != 15 || !n.keptOK {
		t.Fatalf("a thread at nice 15 went to %d (restore %v)", n.kept, n.keptOK)
	}
}

// freshProcessEnv makes TestMeasureLeavesNoLowThread do its check: set by the
// test itself when it runs the test binary again for it.
const freshProcessEnv = "CMT_PERF_FRESH_PROCESS"

// TestMeasureLeavesNoLowThread: the thread that measured at nice 10 gets its
// priority back or ends with the measurement, so no goroutine of the agent
// can run at nice 10 later (the main thread included, which never ends).
//
// Earlier tests of this package lower threads too, and the runtime ends such a
// thread asynchronously after its goroutine, so in the test process a thread at
// nice 10 may still be there when this test starts (it used to wait 2 s for
// them and skip when one remained). The check therefore runs in a process of
// its own: the test binary again, with only this test and freshProcessEnv set,
// where nothing ran before it.
func TestMeasureLeavesNoLowThread(t *testing.T) {
	lowThreads := func() int {
		low := 0
		for _, n := range threadNices(t) {
			if n >= cpuNice {
				low++
			}
		}
		return low
	}
	if os.Getenv(freshProcessEnv) != "1" {
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(exe, "-test.run=^TestMeasureLeavesNoLowThread$", "-test.count=1", "-test.v")
		cmd.Env = append(os.Environ(), freshProcessEnv+"=1")
		out, err := cmd.CombinedOutput()
		if err != nil || !strings.Contains(string(out), "--- PASS: TestMeasureLeavesNoLowThread") {
			t.Fatalf("the check in a fresh process: %v\n%s", err, out)
		}
		return
	}
	if low := lowThreads(); low > 0 {
		t.Fatalf("a fresh test process has %d threads at nice %d or more before the self-test", low, cpuNice)
	}
	if _, err := Measure(context.Background(), Options{WakeSamples: 2}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		low := lowThreads()
		if low == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d threads still at nice %d or more after the self-test", low, cpuNice)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// threadNices reads the nice value of every thread of this process.
func threadNices(t *testing.T) map[int]int {
	t.Helper()
	dirs, err := os.ReadDir("/proc/self/task")
	if err != nil {
		t.Fatalf("no /proc/self/task (every Linux has it): %v", err)
	}
	out := map[int]int{}
	for _, d := range dirs {
		b, err := os.ReadFile(filepath.Join("/proc/self/task", d.Name(), "stat"))
		if err != nil {
			continue // the thread ended meanwhile
		}
		s := string(b)
		i := strings.LastIndexByte(s, ')')
		if i < 0 {
			t.Fatalf("unexpected stat line %q", s)
		}
		f := strings.Fields(s[i+1:]) // f[0] is field 3 (state); nice is field 19
		if len(f) < 17 {
			t.Fatalf("unexpected stat line %q", s)
		}
		n, err := strconv.Atoi(f[16])
		if err != nil {
			t.Fatalf("nice of %s: %v", d.Name(), err)
		}
		tid, _ := strconv.Atoi(d.Name())
		out[tid] = n
	}
	return out
}

// TestCPUWorkerSparesTheMainThread: a worker that finds itself on the main
// thread does not lower it but measures from a second worker on another
// thread.
func TestCPUWorkerSparesTheMainThread(t *testing.T) {
	var calls atomic.Int32
	var outerTid, innerTid, outerNice atomic.Int64
	saved := onMainThread
	onMainThread = func() bool {
		if calls.Add(1) == 1 {
			outerTid.Store(int64(unix.Gettid()))
			raw, _ := unix.Getpriority(unix.PRIO_PROCESS, unix.Gettid())
			outerNice.Store(int64(20 - raw))
			return true // the first worker plays the main thread
		}
		m := saved() // a later worker may land on the real main thread
		if !m {
			innerTid.Store(int64(unix.Gettid()))
		}
		return m
	}
	t.Cleanup(func() { onMainThread = saved })
	fx, err := loadFixture()
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan cpuResult, 1)
	go cpuWorker(context.Background(), Options{CPURuns: 1}.withDefaults(), fx, done)
	r := <-done
	if r.err != nil || r.tls < 1 || r.parse < 1 {
		t.Fatalf("%+v", r)
	}
	if calls.Load() < 2 || innerTid.Load() == 0 || outerTid.Load() == innerTid.Load() {
		t.Fatalf("%d workers, outer thread %d, inner thread %d", calls.Load(), outerTid.Load(), innerTid.Load())
	}
	if n, ok := threadNices(t)[int(outerTid.Load())]; ok && int64(n) != outerNice.Load() {
		t.Fatalf("the main-thread stand-in went from nice %d to %d", outerNice.Load(), n)
	}
}
