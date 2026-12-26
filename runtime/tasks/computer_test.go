//go:build darwin || cmt_android

package tasks_test

import (
	"context"
	"testing"
	"time"

	"go.cloud.me/test-agent/internal/awaketest"
	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/settings"
	"go.cloud.me/test-agent/runtime/tasks"
	"go.cloud.me/test-agent/runtime/tasks/taskstest"
)

// What was measured while the computer slept is not reported: neither the result
// nor progress from after the sleep. The task ends as cancelled, which says nothing
// about the target nor about the program, and what it sent counts as traffic.
func TestATestTheComputerSleptThroughIsNotReported(t *testing.T) {
	for _, c := range []struct {
		name string
		run  func(ctx context.Context, tk proto.Task, emit tasks.Emit) proto.Result
	}{
		{"it goes on and ends", func(_ context.Context, tk proto.Task, emit tasks.Emit) proto.Result {
			return taskstest.OK(tk, emit) // progress and an ok result
		}},
		{"it waits for an answer that was lost", func(ctx context.Context, _ proto.Task, _ tasks.Emit) proto.Result {
			<-ctx.Done()
			return proto.Result{Status: proto.StatusTimeout, Code: proto.CodeTimeout, Reason: proto.ReasonConnectTimeout}
		}},
	} {
		pc := awaketest.NewComputer()
		var counted proto.Result
		fake := &taskstest.Fake{Fn: func(ctx context.Context, tk proto.Task, emit tasks.Emit) proto.Result {
			pc.Sleep(time.Minute)
			return c.run(ctx, tk, emit)
		}}
		e := newEnvOpts(t, settings.Settings{}, envOpts{awake: pc, runner: fake,
			traffic: func(_ proto.Task, r proto.Result) int64 { counted = r; return 1000 }})
		tk := task("k1", proto.KindTrace, `{"host":"example.com"}`)
		tk.DeadlineUnixMs = time.Now().Add(10 * time.Minute).UnixMilli()
		start := time.Now()
		e.m.Handle(tk)
		fs := e.snd.wait(2)
		if d := time.Since(start); d > 4*time.Second {
			t.Errorf("%s: the task ended %v after the sleep", c.name, d)
		}
		r := payload[proto.Result](t, fs[1])
		if fs[1].Type != proto.TypeResult || r.Status != proto.StatusCancelled || r.Code != "" || r.Reason != "" ||
			len(r.Data) != 0 || r.Message != "the computer slept during the test" {
			t.Errorf("%s: %s %+v", c.name, fs[1].Type, r)
		}
		idle(t, e.m)
		if day, _ := e.lim.Traffic(); day != 1000 || counted.Status == "" {
			t.Errorf("%s: traffic %d from %+v", c.name, day, counted)
		}
	}
	// The next test, awake, is as good as any.
	pc := awaketest.NewComputer()
	pc.Sleep(time.Minute)
	e := newEnvOpts(t, settings.Settings{}, envOpts{awake: pc})
	e.m.Handle(task("k2", proto.KindDNS, `{"name":"example.com"}`))
	if r := payload[proto.Result](t, e.snd.wait(2)[1]); r.Status != proto.StatusOK || len(r.Data) == 0 {
		t.Errorf("after the sleep: %+v", r)
	}
}

// A continuous test the user stops ends as cancelled, also when the computer slept.
func TestAStoppedTestStaysStopped(t *testing.T) {
	pc := awaketest.NewComputer()
	running := make(chan struct{})
	fake := &taskstest.Fake{Fn: func(ctx context.Context, tk proto.Task, emit tasks.Emit) proto.Result {
		close(running)
		<-ctx.Done()
		pc.Sleep(time.Minute)
		return taskstest.OK(tk, nil)
	}}
	e := newEnvOpts(t, settings.Settings{}, envOpts{awake: pc, runner: fake})
	e.m.Handle(task("k1", proto.KindDNS, `{"name":"example.com"}`))
	<-running
	e.m.Cancel("k1")
	if r := payload[proto.Result](t, e.snd.wait(2)[1]); r.Status != proto.StatusCancelled || r.Code != "" || len(r.Data) != 0 {
		t.Errorf("%+v", r)
	}
}
