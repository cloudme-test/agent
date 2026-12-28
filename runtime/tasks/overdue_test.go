package tasks_test

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/limits"
	"go.cloud.me/test-agent/runtime/platform"
	"go.cloud.me/test-agent/runtime/resultbuf"
	"go.cloud.me/test-agent/runtime/tasks"
	"go.cloud.me/test-agent/runtime/tasks/taskstest"
)

// overdueEnv is a manager with places for n tasks and a runner that takes no
// notice of its context until release is closed.
func overdueEnv(t *testing.T, n int) (e *env, release chan struct{}) {
	t.Helper()
	release = make(chan struct{})
	prof, _ := platform.For(proto.PlatformLinux)
	e = &env{snd: &recSender{t: t}, buf: resultbuf.New(1<<20, nil), log: &syncBuf{}}
	e.fake = &taskstest.Fake{Fn: func(_ context.Context, tk proto.Task, emit tasks.Emit) proto.Result {
		if tk.Kind != proto.KindTrace {
			return taskstest.OK(tk, emit)
		}
		<-release
		return taskstest.OK(tk, emit)
	}}
	e.lim = limits.New(limits.Options{Profile: prof, StorePath: t.TempDir() + "/t.json"})
	e.lim.SetConfig(proto.NodeConfig{MaxConcurrency: n})
	e.m = tasks.NewManager(tasks.Options{Runner: e.fake, Limits: e.lim, Buffer: e.buf, OverdueGrace: 50 * time.Millisecond,
		Log: slog.New(slog.NewTextHandler(e.log, nil))})
	e.m.SetClock(time.Now().UnixMilli(), time.Now())
	e.m.SetSender(e.snd)
	return e, release
}

func overdue(id string, d time.Duration) proto.Task {
	tk := task(id, proto.KindTrace, `{"host":"example.com"}`)
	tk.DeadlineUnixMs = time.Now().Add(d).UnixMilli()
	return tk
}

func resultOf(t *testing.T, s *recSender, id string) proto.Result {
	t.Helper()
	var r proto.Result
	waitFor(t, "the result of "+id, func() (ok bool) { r, ok = s.resultOf(id); return ok })
	return r
}

// The place of a probe that does not return is free again a moment after its
// time was up, or after it was cancelled; what it does later goes nowhere.
func TestAProbeThatDoesNotReturnGivesItsPlaceBack(t *testing.T) {
	e, release := overdueEnv(t, 1)
	e.m.Handle(overdue("k1", 100*time.Millisecond))
	if r := resultOf(t, e.snd, "k1"); r.Status != proto.StatusTimeout || r.Code != proto.CodeTimeout || r.Message == "" || len(r.Data) != 0 {
		t.Errorf("time up: %+v", r)
	}
	idle(t, e.m)
	e.m.Handle(overdue("k2", time.Minute))
	waitFor(t, "k2 to run", func() bool { return len(e.fake.Ran()) == 2 })
	e.m.Cancel("k2")
	if r := resultOf(t, e.snd, "k2"); r.Status != proto.StatusCancelled || r.Code != "" {
		t.Errorf("cancelled: %+v", r)
	}
	idle(t, e.m)
	e.m.Handle(task("k3", proto.KindDNS, `{"name":"example.com"}`))
	if r := resultOf(t, e.snd, "k3"); r.Status != proto.StatusOK {
		t.Errorf("the next task: %+v", r)
	}
	n := e.snd.count()
	close(release) // both return now, with progress and a result
	waitFor(t, "their return", func() bool { return strings.Contains(e.log.String(), "left_behind=0") })
	time.Sleep(50 * time.Millisecond)
	if got := e.snd.count(); got != n {
		t.Errorf("%d frames after the end", got-n)
	}
}

// The time of a test is what its parameters say. A probe that goes on after that gives
// its place back a moment later, long before the task's deadline.
func TestAPlaceIsFreeWhenTheTestsOwnTimeIsOver(t *testing.T) {
	e, release := overdueEnv(t, 1)
	defer close(release)
	hangs := e.fake.Fn
	e.fake.Fn = func(ctx context.Context, tk proto.Task, emit tasks.Emit) proto.Result {
		if tk.TaskID == "k1" {
			<-release
		}
		return hangs(ctx, tk, emit)
	}
	tk := task("k1", proto.KindHTTP, `{"url":"https://example.com/","timeout_ms":100}`)
	tk.DeadlineUnixMs = time.Now().Add(time.Minute).UnixMilli()
	begin := time.Now()
	e.m.Handle(tk)
	if r := resultOf(t, e.snd, "k1"); r.Status != proto.StatusTimeout || r.Code != proto.CodeTimeout || r.Message == "" || len(r.Data) != 0 {
		t.Errorf("%+v", r)
	}
	if d := time.Since(begin); d < 150*time.Millisecond || d > 4*time.Second {
		t.Errorf("after %v, want 100 ms and the 50 ms of grace", d)
	}
	idle(t, e.m)
	e.m.Handle(task("k2", proto.KindDNS, `{"name":"example.com"}`))
	if r := resultOf(t, e.snd, "k2"); r.Status != proto.StatusOK {
		t.Errorf("the next task: %+v", r)
	}
}

// Only so many are left behind: then a task keeps its place until its probe
// returns.
func TestProbesLeftBehindAreBounded(t *testing.T) {
	e, release := overdueEnv(t, 1)
	for i := range 4 {
		e.m.Handle(overdue(fmt.Sprintf("k%d", i), 50*time.Millisecond))
		resultOf(t, e.snd, fmt.Sprintf("k%d", i))
		idle(t, e.m)
	}
	e.m.Handle(overdue("k4", 50*time.Millisecond))
	time.Sleep(300 * time.Millisecond)
	if _, ended := e.snd.resultOf("k4"); ended || e.m.Running() != 1 {
		t.Errorf("ended %v, %d running: the fifth must keep its place", ended, e.m.Running())
	}
	e.m.Handle(task("busy", proto.KindDNS, `{"name":"example.com"}`))
	if r := resultOf(t, e.snd, "busy"); r.Code != proto.CodeNodeBusy {
		t.Errorf("%+v", r)
	}
	close(release)
	if r := resultOf(t, e.snd, "k4"); r.Status == "" {
		t.Errorf("%+v", r)
	}
	idle(t, e.m)
}

// A restart does not wait for them longer than for any task.
func TestDrainWithAProbeThatDoesNotReturn(t *testing.T) {
	e, release := overdueEnv(t, 2)
	defer close(release)
	e.m.Handle(overdue("k1", time.Minute))
	waitFor(t, "k1 to run", func() bool { return len(e.fake.Ran()) == 1 })
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	begin := time.Now()
	e.m.Drain(ctx)
	if d := time.Since(begin); d > 3*time.Second {
		t.Errorf("the drain took %v", d)
	}
	if r := resultOf(t, e.snd, "k1"); r.Status != proto.StatusCancelled {
		t.Errorf("%+v", r)
	}
}
