package agent_test

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"go.cloud.me/test-agent/internal/fakegw"
	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/tasks"
	"go.cloud.me/test-agent/runtime/tasks/taskstest"
)

// blockingRunner returns a fake runner whose tasks run until release is
// closed, and a counter of the tasks running.
func blockingRunner(release <-chan struct{}) (*taskstest.Fake, *atomic.Int64) {
	var running atomic.Int64
	return &taskstest.Fake{Fn: func(ctx context.Context, t proto.Task, emit tasks.Emit) proto.Result {
		running.Add(1)
		defer running.Add(-1)
		select {
		case <-release:
		case <-ctx.Done():
		}
		return taskstest.OK(t, emit)
	}}, &running
}

func perfOf(n int64) proto.Perf {
	return proto.Perf{Version: proto.PerfVersion, CPUs: 2, TLSMicros: 1000 * n, ParseMicros: 20, WakeMicros: 50,
		WakeP90Micros: 90, WakeP99Micros: 400, WakeOver1msShare: 0.01, SleepP90Micros: 80, Load1: 0.5}
}

// nextHeartbeat returns the session's next heartbeat.
func nextHeartbeat(t *testing.T, s *fakegw.Session) proto.Heartbeat {
	t.Helper()
	f, err := s.WaitFor(ctx10(t), proto.TypeHeartbeat, "")
	if err != nil {
		t.Fatal(err)
	}
	hb, err := proto.Payload[proto.Heartbeat](f)
	if err != nil {
		t.Fatal(err)
	}
	return hb
}

// heartbeatWithPerf skips heartbeats until one carries a self-measurement.
func heartbeatWithPerf(t *testing.T, s *fakegw.Session) proto.Perf {
	t.Helper()
	var p *proto.Perf
	eventually(t, "a heartbeat with the self-measurement", func() bool {
		p = nextHeartbeat(t, s).Perf
		return p != nil
	})
	return *p
}

// The self-measurement (v1.2) goes into the first heartbeat after it, not into
// the ones that follow, and again into the first heartbeat of the next session.
func TestSelfMeasurementInHeartbeats(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	var n atomic.Int64
	h.cfg.MeasurePerf = func(context.Context) (proto.Perf, error) { return perfOf(n.Add(1)), nil }
	h.cfg.PerfFirst = -1 // at once
	h.cfg.PerfEvery = time.Hour
	h.start()
	s := h.session()
	if p := heartbeatWithPerf(t, s); p != perfOf(1) {
		t.Fatalf("perf = %+v", p)
	}
	for range 2 {
		if hb := nextHeartbeat(t, s); hb.Perf != nil {
			t.Fatalf("the measurement was sent again in the same session: %+v", hb)
		}
	}
	s.Close()
	s2 := h.session()
	if hb := nextHeartbeat(t, s2); hb.Perf == nil || *hb.Perf != perfOf(1) {
		t.Fatalf("first heartbeat of the next session = %+v", hb)
	}
	if n.Load() != 1 {
		t.Fatalf("%d measurements, want 1 (the next is an hour away)", n.Load())
	}
	if len(h.c.Violations()) > 0 {
		t.Fatalf("protocol violations: %v", h.c.Violations())
	}
}

// A measurement waits while a task runs, but not for ever; one that fails or
// is out of bounds is not reported, and the agent measures again after a
// period.
func TestSelfMeasurementWaitsForIdleAndSkipsBadOnes(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	block := make(chan struct{})
	var running *atomic.Int64
	h.fake, running = blockingRunner(block)
	h.cfg.Runner = h.fake
	var calls atomic.Int64
	h.cfg.MeasurePerf = func(context.Context) (proto.Perf, error) {
		switch calls.Add(1) {
		case 1:
			return proto.Perf{}, errors.New("no timerfd")
		case 2:
			bad := perfOf(1)
			bad.Version = 99
			return bad, nil
		}
		return perfOf(3), nil
	}
	h.cfg.PerfFirst = -1
	h.cfg.PerfEvery = 300 * time.Millisecond
	h.cfg.PerfBusyRetry = 100 * time.Millisecond
	h.cfg.PerfMaxPostpone = time.Hour
	h.start()
	s := h.session()
	_ = s.SendTask(newTask("k1", proto.KindDNS, `{"name":"example.com"}`))
	eventually(t, "the task running", func() bool { return running.Load() == 1 })
	before := calls.Load()
	time.Sleep(700 * time.Millisecond)
	if c := calls.Load(); c > before+1 { // one may have been past its idle check when the task started
		t.Fatalf("%d measurements while a task was running", c-before)
	}
	close(block)
	if p := heartbeatWithPerf(t, s); p != perfOf(3) {
		t.Fatalf("perf = %+v, want the third measurement (the failed and the bad one are not reported)", p)
	}
	if !h.logged("self-measurement failed") || !h.logged("self-measurement out of bounds") {
		t.Fatalf("the failed and the bad measurement were not logged")
	}
}

// A node that never idles still measures after PerfMaxPostpone.
func TestSelfMeasurementOnBusyNode(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	block := make(chan struct{})
	t.Cleanup(func() { close(block) })
	var running *atomic.Int64
	h.fake, running = blockingRunner(block)
	h.cfg.Runner = h.fake
	var measuredBusy atomic.Bool
	h.cfg.MeasurePerf = func(context.Context) (proto.Perf, error) {
		measuredBusy.Store(running.Load() == 1)
		return perfOf(1), nil
	}
	h.cfg.PerfFirst = time.Second
	h.cfg.Rand = func() float64 { return 1 } // the first measurement a second after registration, after the task started
	h.cfg.PerfBusyRetry = 50 * time.Millisecond
	h.cfg.PerfMaxPostpone = 200 * time.Millisecond
	h.start()
	s := h.session()
	_ = s.SendTask(newTask("k1", proto.KindDNS, `{"name":"example.com"}`))
	if p := heartbeatWithPerf(t, s); p != perfOf(1) {
		t.Fatalf("perf = %+v", p)
	}
	if !measuredBusy.Load() {
		t.Fatal("the measurement did not run while the task was running")
	}
}

// The counters of the measurement code (Config.LogCounters: icmpx's
// cmt_icmp_sync_capped_total) go into the log line of every
// self-measurement, also of one that failed, with their values at the time.
func TestSelfMeasurementLogsTheCounters(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	var calls atomic.Int64
	h.cfg.MeasurePerf = func(context.Context) (proto.Perf, error) {
		if calls.Add(1) == 1 {
			return proto.Perf{}, errors.New("no timerfd")
		}
		return perfOf(1), nil
	}
	var capped atomic.Int64
	h.cfg.LogCounters = func() []any { return []any{"cmt_icmp_sync_capped_total", capped.Add(1)} }
	h.cfg.PerfFirst = -1
	h.cfg.PerfEvery = 100 * time.Millisecond
	h.start()
	eventually(t, "a failed and a good self-measurement logged with the counter", func() bool {
		return h.logged(`msg="self-measurement failed" err="no timerfd" cmt_icmp_sync_capped_total=1`) &&
			h.logged("cmt_icmp_sync_capped_total=2")
	})
	for _, line := range strings.Split(h.logs.String(), "\n") {
		if strings.Contains(line, "cmt_icmp_sync_capped_total=2") && !strings.Contains(line, `msg=self-measurement `) {
			t.Fatalf("the counter's second value is not on a self-measurement line: %s", line)
		}
	}
}
