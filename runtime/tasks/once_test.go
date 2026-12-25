package tasks_test

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"go.cloud.me/test-agent/internal/awaketest"
	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/limits"
	"go.cloud.me/test-agent/runtime/platform"
	"go.cloud.me/test-agent/runtime/resultbuf"
	"go.cloud.me/test-agent/runtime/settings"
	"go.cloud.me/test-agent/runtime/tasks"
	"go.cloud.me/test-agent/runtime/tasks/taskstest"
)

const secret = "cmtsecret-7f3a"

// onceTask is a write that the center issued at issued.
func onceTask(id string, issued time.Time) proto.Task {
	t := task(id, proto.KindAPI, fmt.Sprintf(`{"url":"https://api.example.com/?key=%s","method":"POST","http_version":"auto","max_redirects":0,
		"timeout_ms":10000,"headers":[{"name":"Authorization","value":"%s"}],"body":"%s","once":true,"issued_at_ms":%d}`,
		secret, secret, secret, issued.UnixMilli()))
	t.DeadlineUnixMs = issued.Add(25 * time.Second).UnixMilli()
	return t
}

// official is the config of a node that runs every kind: a task that may run only
// once is of a kind that has to be named.
var official = proto.NodeConfig{AllowedKinds: proto.AllKinds()}

func officialEnv(t *testing.T, o envOpts) *env {
	t.Helper()
	e := newEnvOpts(t, settings.Settings{}, o)
	e.m.SetConfig(official)
	e.lim.SetConfig(official)
	return e
}

// settledEnv is an env whose agent has been connected for a while: a task issued
// now is certainly none of an earlier process.
func settledEnv(t *testing.T, clk *fakeClock) *env {
	e := officialEnv(t, envOpts{now: clk.Now})
	clk.Advance(5 * time.Second)
	return e
}

// ended waits for the result of id.
func ended(t *testing.T, s *recSender, id string) proto.Result {
	t.Helper()
	var r proto.Result
	waitFor(t, "the result of "+id, func() (ok bool) { r, ok = s.resultOf(id); return ok })
	return r
}

func wantStale(t *testing.T, e *env, id string) {
	t.Helper()
	if r := ended(t, e.snd, id); r.Status != proto.StatusRejected || r.Code != proto.CodeStaleTask || !e.snd.refused(id) || len(r.Data) != 0 {
		t.Errorf("%s: %s/%s, want rejected/stale_task", id, r.Status, r.Code)
	}
	for _, ran := range e.fake.Ran() {
		if ran.TaskID == id {
			t.Errorf("%s ran", id)
		}
	}
}

// A fresh task runs, once; its copies are ignored.
func TestOnceTaskRunsOnce(t *testing.T) {
	clk := newFakeClock()
	e := settledEnv(t, clk)
	issued := clk.Now()
	clk.Advance(2 * time.Second)
	for range 3 {
		e.m.Handle(onceTask("k1", issued))
	}
	if r := ended(t, e.snd, "k1"); r.Status != proto.StatusOK {
		t.Fatalf("%s/%s %s", r.Status, r.Code, r.Message)
	}
	e.m.Handle(onceTask("k1", issued))
	clk.Advance(time.Minute)
	e.m.Handle(onceTask("k1", issued))
	idle(t, e.m)
	if n := len(e.fake.Ran()); n != 1 || e.snd.count() != 2 {
		t.Errorf("ran %d times, %d frames; want once, an ack and a result", n, e.snd.count())
	}
}

func TestOnceTaskIsRefusedWhenOld(t *testing.T) {
	clk := newFakeClock()
	e := settledEnv(t, clk)
	issued := clk.Now()
	clk.Advance(15 * time.Second)
	e.m.Handle(onceTask("k15", issued))
	if r := ended(t, e.snd, "k15"); r.Status != proto.StatusOK {
		t.Errorf("15 s: %s/%s", r.Status, r.Code)
	}
	clk.Advance(time.Millisecond)
	e.m.Handle(onceTask("k15001", issued))
	wantStale(t, e, "k15001")
	// A time far ahead says nothing about the age: the clocks do not agree.
	e.m.Handle(onceTask("k-ahead", clk.Now().Add(16*time.Second)))
	wantStale(t, e, "k-ahead")
	e.m.Handle(onceTask("k-skewed", clk.Now().Add(2*time.Second)))
	if r := ended(t, e.snd, "k-skewed"); r.Status != proto.StatusOK {
		t.Errorf("2 s ahead: %s/%s", r.Status, r.Code)
	}
	// Every other task is judged by its deadline alone, also one of the kind.
	for i, params := range []string{`{"url":"https://api.example.com/"}`, `{"url":"https://api.example.com/","issued_at_ms":1}`} {
		read := task(fmt.Sprintf("read%d", i), proto.KindAPI, params)
		read.DeadlineUnixMs = clk.Now().Add(time.Minute).UnixMilli()
		e.m.Handle(read)
		if r := ended(t, e.snd, read.TaskID); r.Status != proto.StatusOK {
			t.Errorf("a read: %s/%s", r.Status, r.Code)
		}
	}
}

// The agent has restarted between two copies and forgotten the first. The
// second may be seconds old only.
func TestOnceTaskIsRefusedAfterARestart(t *testing.T) {
	clk := newFakeClock()
	before := officialEnv(t, envOpts{now: clk.Now})
	clk.Advance(time.Minute)
	issued := clk.Now()
	before.m.Handle(onceTask("k1", issued))
	if r := ended(t, before.snd, "k1"); r.Status != proto.StatusOK {
		t.Fatal(r.Status)
	}
	clk.Advance(3 * time.Second)
	after := officialEnv(t, envOpts{now: clk.Now}) // the first session of the new process
	after.m.Handle(onceTask("k1", issued))
	wantStale(t, after, "k1")
	// The clocks of the center's machines differ a little: a copy whose time is
	// a moment after the session began can still be an old one.
	after.m.Handle(onceTask("k1-ahead", clk.Now().Add(1999*time.Millisecond)))
	wantStale(t, after, "k1-ahead")
	clk.Advance(2 * time.Second)
	after.m.Handle(onceTask("k2", clk.Now()))
	if r := ended(t, after.snd, "k2"); r.Status != proto.StatusOK {
		t.Errorf("a new task: %s/%s", r.Status, r.Code)
	}
	// A later session of the same process changes nothing: what was issued
	// while it was away may still run.
	issued = clk.Now()
	clk.Advance(5 * time.Second)
	after.m.SetClock(clk.Now().UnixMilli(), clk.Now())
	after.m.Handle(onceTask("k3", issued))
	if r := ended(t, after.snd, "k3"); r.Status != proto.StatusOK {
		t.Errorf("issued during a reconnect: %s/%s", r.Status, r.Code)
	}
}

// A refusal for another reason would send the center to another node. That a
// copy is stale comes first.
func TestStaleComesBeforeBusy(t *testing.T) {
	clk := newFakeClock()
	e := settledEnv(t, clk)
	old := clk.Now().Add(-6 * time.Second) // before the first session
	e.m.Pause()
	e.m.Handle(onceTask("paused", old))
	wantStale(t, e, "paused")
	e.m.Handle(onceTask("busy", clk.Now()))
	if r := ended(t, e.snd, "busy"); r.Code != proto.CodeNodeBusy {
		t.Errorf("a fresh task while paused: %s/%s", r.Status, r.Code)
	}
	e.m.Resume()
	release := make(chan struct{})
	defer close(release)
	e.fake.Fn = taskstest.Blocking(release)
	e.lim.SetConfig(proto.NodeConfig{MaxConcurrency: 1, AllowedKinds: proto.AllKinds()})
	e.m.Handle(onceTask("runs", clk.Now()))
	waitFor(t, "the task to run", func() bool { return len(e.fake.Ran()) == 1 })
	e.m.Handle(onceTask("full", old))
	wantStale(t, e, "full")
	// So does a check that would refuse it.
	e.fake.CheckFn = func(proto.Task, proto.NodeConfig) (proto.ErrorCode, string) { return proto.CodeUnsupported, "no" }
	e.m.Handle(onceTask("unsupported", old))
	wantStale(t, e, "unsupported")
}

// The check of a task can take seconds (the first one finds out what the host
// can do). What was fresh before it may not be after.
func TestOnceTaskGrowsOldInTheCheck(t *testing.T) {
	clk := newFakeClock()
	e := settledEnv(t, clk)
	e.fake.CheckFn = func(proto.Task, proto.NodeConfig) (proto.ErrorCode, string) {
		clk.Advance(16 * time.Second)
		return "", ""
	}
	e.m.Handle(onceTask("k1", clk.Now()))
	wantStale(t, e, "k1")
}

// The node's own wall clock plays no part.
func TestOnceTaskWithAWrongWallClock(t *testing.T) {
	for _, off := range []time.Duration{-48 * time.Hour, 48 * time.Hour} {
		center := func() time.Time { return time.Now().Add(off) } // two days away from the node's clock
		fake := &taskstest.Fake{}
		m, snd := manager(t, fake, nil, nil)
		e := &env{m: m, snd: snd, fake: fake}
		m.SetClock(center().Add(-5*time.Second).UnixMilli(), time.Now().Add(-5*time.Second))
		m.Handle(onceTask("old", center().Add(-6*time.Second)))
		wantStale(t, e, "old")
		m.Handle(onceTask("nodes-clock", time.Now()))
		wantStale(t, e, "nodes-clock")
		m.Handle(onceTask("fresh", center()))
		if r := ended(t, snd, "fresh"); r.Status != proto.StatusOK {
			t.Errorf("%v: %s/%s", off, r.Status, r.Code)
		}
	}
}

// Without the center's time no age can be told.
func TestOnceTaskWithoutACenterTime(t *testing.T) {
	fake := &taskstest.Fake{}
	m, snd := manager(t, fake, nil, nil)
	e := &env{m: m, snd: snd, fake: fake}
	m.Handle(onceTask("k1", time.Now()))
	wantStale(t, e, "k1")
	m.Handle(task("k2", proto.KindDNS, `{"name":"example.com"}`))
	if r := ended(t, snd, "k2"); r.Status != proto.StatusOK {
		t.Errorf("another kind: %s/%s", r.Status, r.Code)
	}
}

// Time a phone slept counts, though its monotonic clock stood still.
func TestOnceTaskAgesWhileThePhoneSleeps(t *testing.T) {
	phone := awaketest.New()
	fake := &taskstest.Fake{}
	m, snd := manager(t, fake, phone, nil)
	e := &env{m: m, snd: snd, fake: fake}
	issued := time.Now()
	m.SetClock(issued.Add(-5*time.Second).UnixMilli(), issued.Add(-5*time.Second))
	m.Handle(onceTask("awake", issued))
	if r := ended(t, snd, "awake"); r.Status != proto.StatusOK {
		t.Errorf("before it slept: %s/%s", r.Status, r.Code)
	}
	phone.Sleep(16 * time.Second)
	m.Handle(onceTask("k1", issued))
	wantStale(t, e, "k1")
}

// Two readings of the time asleep differ by a moment on a busy machine: that
// makes no task younger or older.
func TestTheTimeAsleepHasNoise(t *testing.T) {
	phone := awaketest.New()
	phone.Sleep(time.Hour)
	clk := newFakeClock()
	e := officialEnv(t, envOpts{now: clk.Now, awake: phone})
	clk.Advance(5 * time.Second)
	issued := clk.Now()
	phone.Sleep(-900 * time.Millisecond)
	clk.Advance(15001 * time.Millisecond)
	e.m.Handle(onceTask("k1", issued))
	wantStale(t, e, "k1")
	phone.Sleep(1800 * time.Millisecond)
	e.m.Handle(onceTask("k2", clk.Now().Add(-14900*time.Millisecond)))
	if r := ended(t, e.snd, "k2"); r.Status != proto.StatusOK {
		t.Errorf("%s/%s", r.Status, r.Code)
	}
}

// Any number of other tasks does not make the agent forget one that may not run
// twice.
func TestOnceTaskIsNotForgotten(t *testing.T) {
	clk := newFakeClock()
	e := settledEnv(t, clk)
	issued := clk.Now()
	e.m.Handle(onceTask("k1", issued))
	ended(t, e.snd, "k1")
	e.m.SetSender(nil)
	e.m.Pause()
	for i := range 5000 { // the window of recent tasks holds 4096
		e.m.Handle(task(fmt.Sprintf("other%d", i), proto.KindDNS, `{"name":"example.com"}`))
	}
	e.m.Resume()
	e.m.Handle(onceTask("k1", issued))
	idle(t, e.m)
	n := 0
	for _, r := range e.fake.Ran() {
		if r.TaskID == "k1" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("ran %d times", n)
	}
}

// Neither a refusal nor a crash puts anything of the request into the log.
func TestOnceTaskIsNotLogged(t *testing.T) {
	log := &syncBuf{}
	fake := &taskstest.Fake{Fn: func(_ context.Context, t proto.Task, _ tasks.Emit) proto.Result {
		panic("bug with " + string(t.Params))
	}}
	m, snd := manager(t, fake, nil, log)
	now := time.Now()
	m.SetClock(now.Add(-5*time.Second).UnixMilli(), now.Add(-5*time.Second))
	for id, tk := range map[string]proto.Task{
		"panics": onceTask("panics", now),
		"stale":  onceTask("stale", now.Add(-time.Minute)),
		"broken": {TaskID: "broken", TestID: "tTest", Kind: proto.KindAPI, Params: json.RawMessage(`{"url":"` + secret + `"}`), DeadlineUnixMs: now.Add(time.Minute).UnixMilli()},
	} {
		m.Handle(tk)
		if r := ended(t, snd, id); strings.Contains(fmt.Sprintf("%+v", r), secret) {
			t.Errorf("%s: the result repeats the request: %+v", id, r)
		}
	}
	fake2 := &taskstest.Fake{CheckFn: func(t proto.Task, _ proto.NodeConfig) (proto.ErrorCode, string) {
		panic("bug with " + string(t.Params))
	}}
	m2, snd2 := manager(t, fake2, nil, log)
	m2.SetClock(now.Add(-5*time.Second).UnixMilli(), now.Add(-5*time.Second))
	m2.Handle(onceTask("check", now))
	if r := ended(t, snd2, "check"); r.Code != proto.CodeInternal || strings.Contains(r.Message, secret) {
		t.Errorf("%s %q", r.Code, r.Message)
	}
	if s := log.String(); strings.Contains(s, secret) || !strings.Contains(s, "panic") {
		t.Errorf("the log:\n%s", s)
	}
}

// manager is a manager on the real clock that has not had a session yet.
func manager(t *testing.T, runner tasks.Runner, phone *awaketest.Phone, log *syncBuf) (*tasks.Manager, *recSender) {
	t.Helper()
	if log == nil {
		log = &syncBuf{}
	}
	prof, _ := platform.For(proto.PlatformLinux)
	o := tasks.Options{Runner: runner, Buffer: resultbuf.New(1<<20, nil), Log: slog.New(slog.NewTextHandler(log, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Limits: limits.New(limits.Options{Profile: prof, StorePath: t.TempDir() + "/t.json"})}
	if phone != nil {
		o.Awake = phone
	}
	o.Limits.SetConfig(official)
	m := tasks.NewManager(o)
	m.SetConfig(official)
	snd := &recSender{t: t}
	m.SetSender(snd)
	return m, snd
}

// Without a config that names the kind the node does not run it.
func TestOnceTaskNeedsAConfigThatNamesItsKind(t *testing.T) {
	for name, cfg := range map[string]proto.NodeConfig{"no list": {}, "the kinds of a community node": {AllowedKinds: proto.DefaultKinds()}} {
		clk := newFakeClock()
		e := settledEnv(t, clk)
		e.m.SetConfig(cfg)
		e.lim.SetConfig(cfg)
		e.m.Handle(onceTask("k1", clk.Now()))
		if r := ended(t, e.snd, "k1"); r.Status != proto.StatusRejected || r.Code != proto.CodeUnsupported || len(e.fake.Ran()) != 0 {
			t.Errorf("%s: %s/%s, %d ran", name, r.Status, r.Code, len(e.fake.Ran()))
		}
	}
}
