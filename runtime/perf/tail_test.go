package perf

import (
	"context"
	"testing"
	"time"

	"go.cloud.me/test-agent/proto"
)

// The self-measurement is version 2 (since v1.3), with the tail of the wake-up
// delay: its 99th percentile (not below the p90) and the share of the samples
// later than 1 ms. Where the wake-up delay cannot be measured both are 0, like
// the median.
func TestMeasureTail(t *testing.T) {
	p, err := Measure(context.Background(), Options{Load1: func() float64 { return 0.25 }})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%+v", p)
	if !p.WellFormed() || p.Version != proto.PerfV2 {
		t.Fatalf("not a well-formed version 2 measurement: %+v", p)
	}
	if p.WakeOver1msShare < 0 || p.WakeOver1msShare > 1 || p.WakeP99Micros < p.WakeP90Micros {
		t.Fatalf("tail: p99 %d µs (p90 %d µs), share over 1 ms %v", p.WakeP99Micros, p.WakeP90Micros, p.WakeOver1msShare)
	}
	if hasWake() && p.WakeP99Micros < 1 {
		t.Fatalf("wake-up delay measured, but no p99: %+v", p)
	}
	if !hasWake() && (p.WakeP99Micros != 0 || p.WakeOver1msShare != 0) {
		t.Fatalf("no wake-up delay here, but a tail: %+v", p)
	}
}

// The tail of the wake-up samples: the p99 (nearest rank, rounded up to whole
// microseconds) and the share later than 1 ms (exactly 1 ms is not late).
func TestWakeTail(t *testing.T) {
	ds := make([]time.Duration, 0, 100)
	for i := range 100 {
		ds = append(ds, time.Duration(i+1)*20*time.Microsecond) // 20 µs .. 2 ms
	}
	var w wakeResult
	w.wakeTail(ds)
	if w.wakeP99 != 1980 || w.over1ms != 0.5 {
		t.Fatalf("p99 %d µs, share over 1 ms %v; want 1980, 0.5", w.wakeP99, w.over1ms)
	}
	w = wakeResult{}
	w.wakeTail(nil)
	if w.wakeP99 != 0 || w.over1ms != 0 {
		t.Fatalf("no samples: %+v", w)
	}
	w.wakeTail([]time.Duration{time.Millisecond, 3 * time.Millisecond, 0})
	if w.wakeP99 != 3000 || w.over1ms != 0.3333 {
		t.Fatalf("three samples: %+v", w)
	}
}
