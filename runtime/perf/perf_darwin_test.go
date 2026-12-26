package perf

import (
	"context"
	"runtime"
	"testing"
	"time"
)

// The CPU part counts the thread's own work, not the time it was kept off a CPU:
// asleep it uses next to nothing.
func TestThreadCPUIsTheThreadsOwn(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	start := threadCPU()
	time.Sleep(200 * time.Millisecond)
	if d := threadCPU() - start; d < 0 || d > 50*time.Millisecond {
		t.Errorf("%v of CPU time in a sleep of 200 ms", d)
	}
	wall, start := time.Now(), threadCPU()
	for time.Since(wall) < 100*time.Millisecond {
		sink++
	}
	if d := threadCPU() - start; d < time.Millisecond || d > 101*time.Millisecond {
		t.Errorf("%v of CPU time in 100 ms of work", d)
	}
}

// The wake-up delay is measured from the write on: that the writing thread is
// woken late, or that the runtime needs the gap, is not in it. It is above 0 and,
// at the median, far below the gap.
func TestMeasureWakeOnAMac(t *testing.T) {
	o := Options{Gap: 20 * time.Millisecond, WakeSamples: 25}.withDefaults()
	w, err := measureWake(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%+v", w)
	if w.wakeP50 < 1 || w.wakeP50 > 10_000 || w.wakeP90 < w.wakeP50 || w.wakeP99 < w.wakeP90 || w.sleepP90 < 1 {
		t.Errorf("%+v", w)
	}
	// Nothing stays behind: each measurement ends its thread and its sockets.
	before := runtime.NumGoroutine()
	for range 20 {
		if _, err := measureWake(context.Background(), Options{Gap: time.Millisecond, WakeSamples: 1}.withDefaults()); err != nil {
			t.Fatal(err)
		}
	}
	for end := time.Now().Add(5 * time.Second); runtime.NumGoroutine() > before; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("%d goroutines, %d before", runtime.NumGoroutine(), before)
		}
	}
}
