package agent_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"go.cloud.me/test-agent/internal/fakegw"
	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/agent"
)

// An agent that wants to restart after an upgrade while something it started does not end: whoever runs it is told, so
// that the process ends and the process manager starts the new version.
func TestAStopThatDoesNotEndIsReported(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	release := make(chan struct{})
	free := sync.OnceFunc(func() { close(release) })
	defer free()
	measuring := make(chan struct{})
	h.cfg.PerfFirst = -1
	h.cfg.MeasurePerf = func(context.Context) (proto.Perf, error) { // deaf to its context
		close(measuring)
		<-release
		return perfOf(1), nil
	}
	stuck := make(chan bool, 1)
	h.cfg.StopTimeout, h.cfg.Stuck = 200*time.Millisecond, func(restart bool) { stuck <- restart }
	h.start()
	<-measuring
	up := h.offer("v2.0.0")
	h.c.SetPushUpgrade(&up)
	h.session().Close()
	select {
	case restart := <-stuck:
		if !restart {
			t.Fatal("reported as a plain stop, not as a restart")
		}
	case err := <-h.done:
		t.Fatalf("Run returned %v although its measurement goes on", err)
	case <-time.After(20 * time.Second):
		t.Fatal("nobody was told")
	}
	free()
	if err := h.wait(10 * time.Second); !errors.Is(err, agent.ErrRestart) {
		t.Fatalf("Run = %v, want ErrRestart", err)
	}
}

// A stop that ends in time is reported to nobody.
func TestAStopInTimeIsNotReported(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	stuck := make(chan bool, 1)
	h.cfg.StopTimeout, h.cfg.Stuck = 300*time.Millisecond, func(restart bool) { stuck <- restart }
	h.start()
	h.session()
	if err := h.stop(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-stuck:
		t.Fatal("a stop that ended was reported")
	case <-time.After(600 * time.Millisecond):
	}
}
