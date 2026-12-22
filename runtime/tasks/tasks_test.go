package tasks_test

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"go.cloud.me/test-agent/internal/awaketest"
	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/proto/schemacheck"
	"go.cloud.me/test-agent/runtime/awake"
	"go.cloud.me/test-agent/runtime/limits"
	"go.cloud.me/test-agent/runtime/platform"
	"go.cloud.me/test-agent/runtime/resultbuf"
	"go.cloud.me/test-agent/runtime/settings"
	"go.cloud.me/test-agent/runtime/tasks"
	"go.cloud.me/test-agent/runtime/tasks/taskstest"
)

// recSender records frames and validates each against the agent frame schemas.
type recSender struct {
	t      *testing.T
	mu     sync.Mutex
	seq    uint64
	fail   bool
	frames []proto.Frame
	raw    [][]byte
}

func (r *recSender) Send(ft proto.FrameType, payload any) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.fail {
		return tasks.ErrNotConnected
	}
	r.seq++
	b, err := proto.Encode(ft, r.seq, payload)
	if err != nil {
		return err
	}
	f, err := schemacheck.ValidateAgentFrame(b)
	if err != nil {
		r.t.Errorf("contract: %v: %s", err, b)
	}
	r.frames = append(r.frames, f)
	r.raw = append(r.raw, b)
	return nil
}

func (r *recSender) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.frames)
}

func (r *recSender) wait(n int) []proto.Frame {
	r.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		r.mu.Lock()
		if len(r.frames) >= n {
			out := append([]proto.Frame(nil), r.frames...)
			r.mu.Unlock()
			return out
		}
		r.mu.Unlock()
		time.Sleep(5 * time.Millisecond)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.t.Fatalf("got %d frames, want %d: %+v", len(r.frames), n, r.frames)
	return nil
}

// refused reports whether an ack{accepted:false} for id was sent.
func (r *recSender) refused(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, f := range r.frames {
		if f.Type != proto.TypeAck {
			continue
		}
		if a, err := proto.Payload[proto.Ack](f); err == nil && a.TaskID == id && !a.Accepted {
			return true
		}
	}
	return false
}

// resultOf returns the result frame sent for id.
func (r *recSender) resultOf(id string) (proto.Result, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, f := range r.frames {
		if f.Type != proto.TypeResult {
			continue
		}
		if res, err := proto.Payload[proto.Result](f); err == nil && res.TaskID == id {
			return res, true
		}
	}
	return proto.Result{}, false
}

// gateSender blocks result frames until gate is closed; entered is signalled
// when a result frame reaches it.
type gateSender struct {
	*recSender
	gate    chan struct{}
	entered chan struct{}
}

func (g *gateSender) Send(ft proto.FrameType, payload any) error {
	if ft == proto.TypeResult {
		select {
		case g.entered <- struct{}{}:
		default:
		}
		<-g.gate
	}
	return g.recSender.Send(ft, payload)
}

// syncBuf is a goroutine-safe log sink.
type syncBuf struct {
	mu sync.Mutex
	b  strings.Builder
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// fakeClock is a goroutine-safe, manually advanced clock.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func newFakeClock() *fakeClock {
	return &fakeClock{t: time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

type env struct {
	m    *tasks.Manager
	snd  *recSender
	buf  *resultbuf.Buffer
	lim  *limits.Limits
	fake *taskstest.Fake
	log  *syncBuf
}

type envOpts struct {
	now      func() time.Time                     // nil = time.Now
	bufBytes int                                  // 0 = 1 MiB
	runner   tasks.Runner                         // nil = the env's Fake
	traffic  func(proto.Task, proto.Result) int64 // nil = 1000 bytes per task
	awake    awake.Keeper
}

func newEnv(t *testing.T, s settings.Settings) *env { return newEnvOpts(t, s, envOpts{}) }

func newEnvOpts(t *testing.T, s settings.Settings, o envOpts) *env {
	prof, _ := platform.For(proto.PlatformLinux)
	if o.bufBytes == 0 {
		o.bufBytes = 1 << 20
	}
	now := o.now
	if now == nil {
		now = time.Now
	}
	e := &env{snd: &recSender{t: t}, buf: resultbuf.New(o.bufBytes, now), fake: &taskstest.Fake{}, log: &syncBuf{}}
	e.lim = limits.New(limits.Options{Profile: prof, Settings: s, StorePath: filepath.Join(t.TempDir(), "t.json")})
	var runner tasks.Runner = e.fake
	if o.runner != nil {
		runner = o.runner
	}
	traffic := o.traffic
	if traffic == nil {
		traffic = func(proto.Task, proto.Result) int64 { return 1000 }
	}
	e.m = tasks.NewManager(tasks.Options{Runner: runner, Limits: e.lim, Buffer: e.buf,
		Traffic: traffic, Load1: func() float64 { return 0.5 },
		Now: o.now, Log: slog.New(slog.NewTextHandler(e.log, nil)), Awake: o.awake})
	e.m.SetClock(now().UnixMilli(), now())
	e.m.SetSender(e.snd)
	return e
}

func task(id string, k proto.Kind, params string) proto.Task {
	return proto.Task{TaskID: id, TestID: "tTest", Kind: k, Ref: "r1", Params: json.RawMessage(params),
		DeadlineUnixMs: time.Now().Add(30 * time.Second).UnixMilli()}
}

func payload[T any](t *testing.T, f proto.Frame) T {
	t.Helper()
	v, err := proto.Payload[T](f)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func idle(t *testing.T, m *tasks.Manager) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if !m.WaitIdle(ctx) {
		t.Fatal("manager did not become idle")
	}
}

func TestAcceptedTask(t *testing.T) {
	e := newEnv(t, settings.Settings{})
	e.m.Handle(task("k1", proto.KindTrace, `{"host":"example.com"}`))
	fs := e.snd.wait(3)
	ack := payload[proto.Ack](t, fs[0])
	prog := payload[proto.Progress](t, fs[1])
	res := payload[proto.Result](t, fs[2])
	if len(e.fake.Checked()) != 1 {
		t.Fatal("Check must run once before the ack")
	}
	if fs[0].Type != proto.TypeAck || !ack.Accepted || ack.TestID != "tTest" || ack.Kind != proto.KindTrace || ack.Ref != "r1" {
		t.Fatalf("ack = %+v", ack)
	}
	if fs[1].Type != proto.TypeProgress || prog.Ref != "r1" {
		t.Fatalf("progress = %+v", prog)
	}
	if err := schemacheck.ValidateProgressData(proto.KindTrace, prog.Data); err != nil {
		t.Fatal(err)
	}
	if res.Status != proto.StatusOK || res.Ref != "r1" || res.Load1 != 0.5 || res.StartedUnixMs > res.FinishedUnixMs {
		t.Fatalf("result = %+v", res)
	}
	if err := schemacheck.ValidateResultData(proto.KindTrace, res.Data); err != nil {
		t.Fatal(err)
	}
	if day, _ := e.lim.Traffic(); day != 1000 {
		t.Fatalf("traffic = %d", day)
	}
	if e.buf.Len() != 1 {
		t.Fatal("the result must stay buffered until result_ack")
	}
	e.m.Ack("k1")
	if e.buf.Len() != 0 {
		t.Fatal("result_ack did not drop the result")
	}
}

func TestRefusals(t *testing.T) {
	expired := task("kExp", proto.KindPing, `{"host":"example.com"}`)
	expired.DeadlineUnixMs = time.Now().Add(-time.Second).UnixMilli()
	cases := []struct {
		name  string
		s     settings.Settings
		setup func(*env)
		task  proto.Task
		code  proto.ErrorCode
	}{
		{"invalid envelope", settings.Settings{}, nil, task("k1", "bogus", `{}`), proto.CodeInvalidParams},
		{"runner refuses", settings.Settings{}, func(e *env) {
			e.fake.Refuse = map[proto.Kind]proto.ErrorCode{proto.KindMTR: proto.CodeBlockedByPolicy}
		}, task("k1", proto.KindMTR, `{"host":"10.0.0.1"}`), proto.CodeBlockedByPolicy},
		{"runner check panics", settings.Settings{}, func(e *env) {
			e.fake.CheckFn = func(proto.Task, proto.NodeConfig) (proto.ErrorCode, string) { panic("boom") }
		}, task("k1", proto.KindPing, `{"host":"example.com"}`), proto.CodeInternal},
		// The runner is handed the center's config: its own allowed-kinds check refuses.
		{"runner sees the center config", settings.Settings{}, func(e *env) {
			e.m.SetConfig(proto.NodeConfig{AllowedKinds: []proto.Kind{proto.KindHTTP}})
		}, task("k1", proto.KindPing, `{"host":"example.com"}`), proto.CodeUnsupported},
		// The fake accepts everything here (Manager.SetConfig is not called), so the
		// refusal comes from the limits package.
		{"center disallows kind (limits)", settings.Settings{}, func(e *env) {
			e.lim.SetConfig(proto.NodeConfig{AllowedKinds: []proto.Kind{proto.KindHTTP}})
		}, task("k1", proto.KindPing, `{"host":"example.com"}`), proto.CodeUnsupported},
		{"expired", settings.Settings{}, nil, expired, proto.CodeTimeout},
		{"owner disabled", settings.Settings{AllowedKinds: []proto.Kind{proto.KindHTTP}}, nil,
			task("k1", proto.KindPing, `{"host":"example.com"}`), proto.CodeUnsupported},
		{"traffic cap", settings.Settings{TrafficDayMB: 1}, func(e *env) { e.lim.AddTraffic(2 << 20) },
			task("k1", proto.KindPing, `{"host":"example.com"}`), proto.CodeNodeLimit},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t, c.s)
			if c.setup != nil {
				c.setup(e)
			}
			e.m.Handle(c.task)
			fs := e.snd.wait(2)
			ack := payload[proto.Ack](t, fs[0])
			res := payload[proto.Result](t, fs[1])
			if ack.Accepted || ack.Code != c.code || res.Status != proto.StatusRejected || res.Code != c.code {
				t.Fatalf("ack=%+v result=%+v, want code %s", ack, res, c.code)
			}
			if res.TestID != c.task.TestID || res.Kind != c.task.Kind || res.Ref != c.task.Ref || len(res.Data) != 0 {
				t.Fatalf("refusal does not echo the task or carries data: %+v", res)
			}
			if len(e.fake.Ran()) != 0 {
				t.Fatal("refused task was executed")
			}
			if day, _ := e.lim.Traffic(); c.name != "traffic cap" && day != 0 {
				t.Fatalf("a refusal counted traffic: %d", day)
			}
			if e.buf.Len() != 1 {
				t.Fatal("a refusal is a result too and must wait for result_ack")
			}
			if c.name == "runner check panics" && !strings.Contains(e.log.String(), "level=ERROR") {
				t.Fatalf("a panic in Check must be logged as an error: %q", e.log.String())
			}
		})
	}
}

func TestCheckPanicDoesNotBreakTheManager(t *testing.T) {
	e := newEnv(t, settings.Settings{})
	e.fake.CheckFn = func(tk proto.Task, _ proto.NodeConfig) (proto.ErrorCode, string) {
		if tk.TaskID == "kBad" {
			panic("boom")
		}
		return "", ""
	}
	e.m.Handle(task("kBad", proto.KindPing, `{"host":"example.com"}`))
	e.m.Handle(task("kGood", proto.KindPing, `{"host":"example.com"}`))
	fs := e.snd.wait(4)
	var good proto.Result
	for _, f := range fs {
		if f.Type == proto.TypeResult {
			if r := payload[proto.Result](t, f); r.TaskID == "kGood" {
				good = r
			}
		}
	}
	if good.Status != proto.StatusOK {
		t.Fatalf("task after a Check panic: %+v", good)
	}
}

func TestConcurrencyAndCancel(t *testing.T) {
	e := newEnv(t, settings.Settings{MaxConcurrency: 1})
	release := make(chan struct{})
	e.fake.Fn = taskstest.Blocking(release)
	e.m.Handle(task("k1", proto.KindPing, `{"host":"example.com"}`))
	e.snd.wait(1)
	e.m.Handle(task("k2", proto.KindPing, `{"host":"example.com"}`))
	fs := e.snd.wait(3)
	if a := payload[proto.Ack](t, fs[1]); a.Accepted || a.Code != proto.CodeNodeBusy {
		t.Fatalf("second task: %+v", a)
	}
	e.m.Cancel("unknown") // ignored silently
	e.m.Cancel("k1")
	fs = e.snd.wait(4)
	res := payload[proto.Result](t, fs[3])
	if res.TaskID != "k1" || res.Status != proto.StatusCancelled {
		t.Fatalf("cancelled result = %+v", res)
	}
	// The result frame is the last thing a task does, and Cancel("unknown") sent nothing.
	if e.snd.count() != 4 || e.m.Running() != 0 {
		t.Fatalf("extra frames (%d) or a task still running (%d)", e.snd.count(), e.m.Running())
	}
	close(release)
}

func TestCancelKeepsPartialData(t *testing.T) {
	e := newEnv(t, settings.Settings{})
	partial, _ := json.Marshal(taskstest.SampleResult(proto.KindHTTP))
	e.fake.Fn = func(ctx context.Context, _ proto.Task, _ tasks.Emit) proto.Result {
		<-ctx.Done()
		return proto.Result{Status: proto.StatusFailed, Code: proto.CodeHTTPFailed, Data: partial}
	}
	e.m.Handle(task("k1", proto.KindHTTP, `{"url":"https://example.com/"}`))
	e.snd.wait(1)
	e.m.Cancel("k1")
	res := payload[proto.Result](t, e.snd.wait(2)[1])
	if res.Status != proto.StatusCancelled || res.Code != "" || string(res.Data) != string(partial) {
		t.Fatalf("result = %+v", res)
	}
}

func TestRunTimesOutAtDeadline(t *testing.T) {
	e := newEnv(t, settings.Settings{})
	e.fake.Fn = taskstest.Blocking(make(chan struct{})) // returns an empty result when ctx ends
	tk := task("k1", proto.KindPing, `{"host":"example.com"}`)
	tk.DeadlineUnixMs = time.Now().Add(time.Second).UnixMilli() // wide enough to be admitted on a loaded host
	e.m.Handle(tk)
	res := payload[proto.Result](t, e.snd.wait(2)[1])
	if res.Status != proto.StatusTimeout || res.Code != proto.CodeTimeout {
		t.Fatalf("result = %+v", res)
	}
}

func TestDuplicateTaskIgnored(t *testing.T) {
	e := newEnv(t, settings.Settings{})
	e.m.Handle(task("k1", proto.KindDNS, `{"name":"example.com"}`))
	e.snd.wait(2)
	e.m.Handle(task("k1", proto.KindDNS, `{"name":"example.com"}`)) // synchronous: nothing can follow
	if n := e.snd.count(); n != 2 {
		t.Fatalf("duplicate produced frames: %d", n)
	}
	if n := len(e.fake.Checked()); n != 1 {
		t.Fatalf("a duplicate reached Check (%d calls)", n)
	}

	// A task that is still running is a duplicate too.
	release := make(chan struct{})
	e.fake.Fn = taskstest.Blocking(release)
	e.m.Handle(task("k2", proto.KindPing, `{"host":"example.com"}`))
	e.snd.wait(3)
	e.m.Handle(task("k2", proto.KindPing, `{"host":"example.com"}`))
	if n, c := e.snd.count(), len(e.fake.Checked()); n != 3 || c != 2 {
		t.Fatalf("duplicate of a running task: %d frames, %d checks", n, c)
	}
	close(release)
	e.snd.wait(4)
	if n := len(e.fake.Ran()); n != 2 {
		t.Fatalf("ran %d tasks, want 2", n)
	}
}

type nullSender struct{}

func (nullSender) Send(proto.FrameType, any) error { return nil }

func TestRecentWindowIs4096(t *testing.T) {
	prof, _ := platform.For(proto.PlatformLinux)
	fake := &taskstest.Fake{}
	m := tasks.NewManager(tasks.Options{Runner: fake, Buffer: resultbuf.New(16<<20, nil),
		Limits: limits.New(limits.Options{Profile: prof, StorePath: filepath.Join(t.TempDir(), "t.json")})})
	m.SetSender(nullSender{})
	bad := func(i int) proto.Task { return proto.Task{TaskID: fmt.Sprint("w", i), TestID: "t", Kind: "bogus"} }
	for i := 0; i <= 4096; i++ { // 4097 distinct tasks: w0 falls out of the window
		m.Handle(bad(i))
	}
	if n := len(fake.Checked()); n != 4097 {
		t.Fatalf("checked %d, want 4097", n)
	}
	m.Handle(bad(1)) // still remembered
	if n := len(fake.Checked()); n != 4097 {
		t.Fatalf("w1 was handled again (%d checks)", n)
	}
	m.Handle(bad(0)) // forgotten
	if n := len(fake.Checked()); n != 4098 {
		t.Fatalf("w0 was not handled again (%d checks)", n)
	}
}

func TestResultKeptUntilAckAndResentPerSession(t *testing.T) {
	e := newEnv(t, settings.Settings{})
	e.m.Handle(task("k1", proto.KindDNS, `{"name":"example.com"}`))
	e.snd.wait(2)
	e.m.FlushBuffered() // same session: k1 was already sent here; FlushBuffered is synchronous
	if n := e.snd.count(); n != 2 {
		t.Fatalf("result resent within one session: %d frames", n)
	}

	s2 := &recSender{t: t} // the session dropped before result_ack arrived
	e.m.SetSender(s2)
	e.m.FlushBuffered()
	if r := payload[proto.Result](t, s2.wait(1)[0]); r.TaskID != "k1" {
		t.Fatalf("resent = %+v", r)
	}
	e.m.Ack("k1")
	s3 := &recSender{t: t}
	e.m.SetSender(s3)
	e.m.FlushBuffered()
	if s3.count() != 0 || e.buf.Len() != 0 {
		t.Fatalf("acknowledged result sent again (%d frames, %d buffered)", s3.count(), e.buf.Len())
	}

	// A result produced while disconnected waits for the next session.
	release := make(chan struct{})
	e.fake.Fn = taskstest.Blocking(release)
	e.m.Handle(task("k2", proto.KindPing, `{"host":"example.com"}`))
	s3.wait(1)
	e.m.SetSender(nil)
	close(release)
	waitFor(t, "the result of k2 to be buffered", func() bool { return e.buf.Len() == 1 })
	failing := &recSender{t: t, fail: true}
	e.m.SetSender(failing)
	e.m.FlushBuffered()
	if e.buf.Len() != 1 {
		t.Fatal("a failed send lost the result")
	}
	s4 := &recSender{t: t}
	e.m.SetSender(s4)
	e.m.FlushBuffered()
	if r := payload[proto.Result](t, s4.wait(1)[0]); r.TaskID != "k2" || r.Status != proto.StatusOK {
		t.Fatalf("flushed = %+v", r)
	}
}

func TestResultFixups(t *testing.T) {
	e := newEnv(t, settings.Settings{})
	e.fake.Fn = func(ctx context.Context, tk proto.Task, emit tasks.Emit) proto.Result {
		switch tk.TaskID {
		case "kPanic":
			panic("boom")
		case "kBig":
			big := taskstest.SampleResult(proto.KindHTTP).(*proto.HTTPResult)
			big.Title = strings.Repeat("x", proto.MaxFrameBytes)
			data, _ := json.Marshal(big)
			return proto.Result{Status: proto.StatusOK, Data: data}
		case "kBad":
			return proto.Result{Status: proto.StatusOK, Data: json.RawMessage("{bad")}
		case "kEmpty":
			return proto.Result{}
		}
		// Wrong echo fields and a JSON null must be fixed by the runtime.
		return proto.Result{TaskID: "other", TestID: "other", Kind: proto.KindPing, Status: proto.StatusFailed,
			Code: proto.CodeDNSFailed, Data: json.RawMessage("null")}
	}
	e.m.Handle(task("kPanic", proto.KindHTTP, `{"url":"https://example.com/"}`))
	e.m.Handle(task("kBig", proto.KindHTTP, `{"url":"https://example.com/"}`))
	e.m.Handle(task("kBad", proto.KindHTTP, `{"url":"https://example.com/"}`))
	e.m.Handle(task("kEmpty", proto.KindHTTP, `{"url":"https://example.com/"}`))
	e.m.Handle(task("kNull", proto.KindDNS, `{"name":"example.com"}`))
	fs := e.snd.wait(10)
	seen := map[string]bool{}
	for i, f := range fs {
		if f.Type != proto.TypeResult {
			continue
		}
		r := payload[proto.Result](t, f)
		seen[r.TaskID] = true
		switch r.TaskID {
		case "kPanic", "kBig", "kBad", "kEmpty":
			if r.Status != proto.StatusFailed || r.Code != proto.CodeInternal || len(r.Data) != 0 {
				t.Fatalf("result = %+v", r)
			}
			switch r.TaskID {
			case "kBig":
				if r.Message != "result too large" {
					t.Fatalf("oversized message = %q", r.Message)
				}
			case "kBad":
				if r.Message != "result not encodable" {
					t.Fatalf("undecodable data message = %q", r.Message)
				}
			}
		case "kNull":
			if r.TestID != "tTest" || r.Kind != proto.KindDNS || r.Ref != "r1" || r.Code != proto.CodeDNSFailed {
				t.Fatalf("echo not fixed: %+v", r)
			}
			e.snd.mu.Lock()
			raw := string(e.snd.raw[i])
			e.snd.mu.Unlock()
			if strings.Contains(raw, `"data"`) {
				t.Fatalf("empty data must be omitted, got %s", raw)
			}
		default:
			t.Fatalf("unexpected result %+v", r)
		}
	}
	for _, id := range []string{"kPanic", "kBig", "kBad", "kEmpty", "kNull"} {
		if !seen[id] {
			t.Fatalf("no result for %s", id)
		}
	}
	idle(t, e.m)
	if e.buf.Len() != 5 {
		t.Fatalf("buffered results = %d, want 5", e.buf.Len())
	}
}

func TestLongMessageIsCutOnARuneBoundary(t *testing.T) {
	e := newEnv(t, settings.Settings{})
	// "a" + 400 two-byte runes: byte 512 is the second half of a rune.
	long := "a" + strings.Repeat("é", 400)
	e.fake.CheckFn = func(proto.Task, proto.NodeConfig) (proto.ErrorCode, string) { return proto.CodeBlockedByPolicy, long }
	e.m.Handle(task("k1", proto.KindPing, `{"host":"example.com"}`))
	res := payload[proto.Result](t, e.snd.wait(2)[1])
	if len(res.Message) == 0 || len(res.Message) > 512 || !utf8.ValidString(res.Message) || !strings.HasPrefix(long, res.Message) {
		t.Fatalf("message of %d bytes, valid UTF-8 %v", len(res.Message), utf8.ValidString(res.Message))
	}
}

func TestTrafficEstimatorPanicKeepsTheResult(t *testing.T) {
	e := newEnvOpts(t, settings.Settings{}, envOpts{traffic: func(proto.Task, proto.Result) int64 { panic("estimator") }})
	e.m.Handle(task("k1", proto.KindDNS, `{"name":"example.com"}`))
	res := payload[proto.Result](t, e.snd.wait(2)[1])
	if res.Status != proto.StatusOK {
		t.Fatalf("result = %+v", res)
	}
	if !strings.Contains(e.log.String(), "level=ERROR") {
		t.Fatalf("estimator panic not logged: %q", e.log.String())
	}
}

func TestRunnerRejectedIsForwardedAndLogged(t *testing.T) {
	e := newEnv(t, settings.Settings{})
	e.fake.Fn = func(context.Context, proto.Task, tasks.Emit) proto.Result {
		return proto.Result{Status: proto.StatusRejected, Code: proto.CodeBlockedByPolicy, Message: "late refusal"}
	}
	e.m.Handle(task("k1", proto.KindPing, `{"host":"example.com"}`))
	fs := e.snd.wait(2)
	ack := payload[proto.Ack](t, fs[0])
	res := payload[proto.Result](t, fs[1])
	if !ack.Accepted || res.Status != proto.StatusRejected || res.Code != proto.CodeBlockedByPolicy || res.Message != "late refusal" {
		t.Fatalf("ack=%+v result=%+v: a rejected result of an accepted task must be forwarded unchanged", ack, res)
	}
	if !strings.Contains(e.log.String(), "level=ERROR") {
		t.Fatalf("a rejected result of an accepted task must be logged as an error: %q", e.log.String())
	}
}

// holdRunner notes how many holds are open while a task runs.
type holdRunner struct {
	*taskstest.Fake
	phone *awaketest.Phone
	held  atomic.Int32
}

func (h *holdRunner) Run(ctx context.Context, t proto.Task, c proto.NodeConfig, emit tasks.Emit) proto.Result {
	h.held.Store(int32(h.phone.Held()))
	return h.Fake.Run(ctx, t, c, emit)
}

// A phone stays awake while a task runs and until its result is on its way. The time it slept since the session began counts
// in center time, which the agent's own clock does not see.
func TestAPhoneStaysAwakeForATask(t *testing.T) {
	phone := awaketest.New()
	run := &holdRunner{Fake: &taskstest.Fake{}, phone: phone}
	e := newEnvOpts(t, settings.Settings{}, envOpts{awake: phone, runner: run})
	phone.Sleep(time.Hour)
	tk := task("k1", proto.KindDNS, `{"name":"example.com"}`)
	tk.DeadlineUnixMs = time.Now().Add(time.Hour + 30*time.Second).UnixMilli()
	e.m.Handle(tk)
	r := payload[proto.Result](t, e.snd.wait(2)[1])
	if off := time.UnixMilli(r.StartedUnixMs).Sub(time.Now()); r.Status != proto.StatusOK || off < 59*time.Minute || off > 61*time.Minute {
		t.Fatalf("result %+v started %v from now, want the hour the phone slept", r, off)
	}
	if run.held.Load() != 1 {
		t.Fatalf("%d holds while the task ran", run.held.Load())
	}
	for end := time.Now().Add(10 * time.Second); phone.Held() != 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the phone is still held awake")
		}
	}
	// A deadline that passed while the phone slept is over.
	e.m.Handle(task("k2", proto.KindDNS, `{"name":"example.com"}`))
	if a := payload[proto.Ack](t, e.snd.wait(3)[2]); a.Accepted || a.Code != proto.CodeTimeout {
		t.Fatalf("ack = %+v", a)
	}
}

func TestDeadlineUsesCenterClock(t *testing.T) {
	e := newEnv(t, settings.Settings{})
	e.m.SetClock(time.Now().Add(time.Hour).UnixMilli(), time.Now()) // the center is an hour ahead
	e.m.Handle(task("k1", proto.KindDNS, `{"name":"example.com"}`)) // deadline local+30 s = center-59.5 min
	fs := e.snd.wait(2)
	if a := payload[proto.Ack](t, fs[0]); a.Accepted || a.Code != proto.CodeTimeout {
		t.Fatalf("ack = %+v", a)
	}
	// 59.5 minutes past its deadline the center no longer accepts a result: it is
	// not buffered, but the refusal is still sent once.
	if e.buf.Len() != 0 {
		t.Fatalf("a result past deadline+10min was buffered")
	}
	e.m.SetClock(time.Now().Add(-time.Hour).UnixMilli(), time.Now()) // the center is an hour behind
	e.m.Handle(task("k2", proto.KindDNS, `{"name":"example.com"}`))
	fs = e.snd.wait(4)
	r := payload[proto.Result](t, fs[3])
	if r.Status != proto.StatusOK || r.StartedUnixMs > time.Now().Add(-59*time.Minute).UnixMilli() {
		t.Fatalf("result must use center time: %+v", r)
	}
}

func TestUnackedResultExpires(t *testing.T) {
	clk := newFakeClock()
	e := newEnvOpts(t, settings.Settings{}, envOpts{now: clk.Now})
	e.m.SetSender(nil)
	tk := task("k1", proto.KindDNS, `{"name":"example.com"}`)
	tk.DeadlineUnixMs = clk.Now().Add(30 * time.Second).UnixMilli() // center time = the fake clock
	e.m.Handle(tk)
	waitFor(t, "the result of k1 to be buffered", func() bool { return e.buf.Len() == 1 })

	clk.Advance(30*time.Second + 9*time.Minute) // deadline + 9 min: still held
	s2 := &recSender{t: t}
	e.m.SetSender(s2)
	e.m.FlushBuffered()
	if r := payload[proto.Result](t, s2.wait(1)[0]); r.TaskID != "k1" {
		t.Fatalf("resent = %+v", r)
	}

	clk.Advance(time.Minute + time.Second) // past deadline + 10 min, still unacknowledged
	s3 := &recSender{t: t}
	e.m.SetSender(s3)
	e.m.FlushBuffered()
	if s3.count() != 0 || e.buf.Len() != 0 {
		t.Fatalf("expired result: %d frames sent, %d buffered", s3.count(), e.buf.Len())
	}

	// A refusal of a task without a usable deadline (it failed to decode or validate)
	// is still buffered: it gets ten minutes from now.
	zero := task("kZero", proto.KindDNS, `{"name":"example.com"}`)
	zero.DeadlineUnixMs = 0
	e.m.Handle(zero)
	if e.buf.Len() != 1 {
		t.Fatalf("refusal of a task with deadline 0 not buffered: %d", e.buf.Len())
	}
	clk.Advance(9 * time.Minute)
	if e.buf.Len() != 1 {
		t.Fatal("refusal of a task with deadline 0 expired too early")
	}
	clk.Advance(2 * time.Minute)
	if e.buf.Len() != 0 {
		t.Fatal("refusal of a task with deadline 0 outlived its ten minutes")
	}
}

func TestResultThatCannotBeBufferedIsSentOnce(t *testing.T) {
	e := newEnvOpts(t, settings.Settings{}, envOpts{bufBytes: 50}) // smaller than any result
	e.m.Handle(task("k1", proto.KindDNS, `{"name":"example.com"}`))
	fs := e.snd.wait(2)
	if r := payload[proto.Result](t, fs[1]); r.TaskID != "k1" || r.Status != proto.StatusOK {
		t.Fatalf("result = %+v", r)
	}
	if e.buf.Len() != 0 {
		t.Fatal("a result larger than the buffer was stored")
	}
	again := &recSender{t: t}
	e.m.SetSender(again)
	e.m.FlushBuffered() // nothing to resend: best effort only
	if n := again.count(); n != 0 || e.snd.count() != 2 {
		t.Fatalf("frames after the flush = %d (first sender %d), want 0 (2)", n, e.snd.count())
	}

	// Disconnected: the result is lost, and the log names the real reason.
	e.m.SetSender(nil)
	e.m.Handle(task("k2", proto.KindDNS, `{"name":"example.com"}`))
	idle(t, e.m)
	if !strings.Contains(e.log.String(), "larger than the result buffer") {
		t.Fatalf("log = %q", e.log.String())
	}

	// An expired result (the task ended more than 10 minutes after its deadline)
	// is reported as expired, not as too large.
	late := newEnv(t, settings.Settings{})
	late.m.SetSender(nil)
	old := task("k3", proto.KindDNS, `{"name":"example.com"}`)
	old.DeadlineUnixMs = time.Now().Add(-11 * time.Minute).UnixMilli()
	late.m.Handle(old)
	if late.buf.Len() != 0 || !strings.Contains(late.log.String(), "expired") {
		t.Fatalf("buffered %d, log = %q", late.buf.Len(), late.log.String())
	}
}

func TestDrain(t *testing.T) {
	e := newEnv(t, settings.Settings{})
	e.fake.Fn = taskstest.Blocking(make(chan struct{}))
	e.m.Handle(task("k1", proto.KindPing, `{"host":"example.com"}`))
	e.snd.wait(1)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	e.m.Drain(ctx) // returns after k1 was cancelled and its result sent
	if e.m.Running() != 0 {
		t.Fatal("task still running after Drain")
	}
	e.m.Handle(task("k2", proto.KindPing, `{"host":"example.com"}`)) // draining is never reset
	var gotBusy, gotCancelled bool
	for _, f := range e.snd.wait(4) {
		switch f.Type {
		case proto.TypeAck:
			if a := payload[proto.Ack](t, f); a.TaskID == "k2" && a.Code == proto.CodeNodeBusy {
				gotBusy = true
			}
		case proto.TypeResult:
			if r := payload[proto.Result](t, f); r.TaskID == "k1" && r.Status == proto.StatusCancelled {
				gotCancelled = true
			}
		}
	}
	if !gotBusy || !gotCancelled {
		t.Fatalf("busy=%v cancelled=%v", gotBusy, gotCancelled)
	}
}

func TestDrainRefusesNewTasksWhileWaiting(t *testing.T) {
	e := newEnv(t, settings.Settings{})
	blocking := taskstest.Blocking(make(chan struct{}))
	e.fake.Fn = func(ctx context.Context, tk proto.Task, emit tasks.Emit) proto.Result {
		if tk.TaskID == "k1" {
			return blocking(ctx, tk, emit)
		}
		return taskstest.OK(tk, emit) // the probes finish at once: the concurrency limit is never what refuses
	}
	e.m.Handle(task("k1", proto.KindPing, `{"host":"example.com"}`))
	e.snd.wait(1)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { e.m.Drain(ctx); close(done) }()
	// Drain refuses from the moment it is called, not only after ctx is done. The
	// goroutine may not have started yet, so Handle is retried until the first
	// refusal shows up (a task accepted before that just runs to its result).
	refused, lastLate := false, ""
	for i, deadline := 0, time.Now().Add(3*time.Second); !refused && time.Now().Before(deadline); i++ {
		id := fmt.Sprint("late", i)
		lastLate = id
		e.m.Handle(task(id, proto.KindPing, `{"host":"example.com"}`))
		if refused = e.snd.refused(id); !refused {
			time.Sleep(time.Millisecond)
		}
	}
	if !refused {
		t.Fatal("Drain never refused a new task")
	}
	// The refusal is the drain's, not the concurrency limit's.
	if r, ok := e.snd.resultOf(lastLate); !ok || r.Status != proto.StatusRejected || r.Code != proto.CodeNodeBusy ||
		r.Message != "agent is restarting" {
		t.Fatalf("refusal = %+v (found %v), want rejected node_busy \"agent is restarting\"", r, ok)
	}
	cancel()
	<-done
	if e.m.Running() != 0 {
		t.Fatal("task still running after Drain")
	}
}

func TestDrainWaitsForRunningTasks(t *testing.T) {
	e := newEnv(t, settings.Settings{})
	release := make(chan struct{})
	e.fake.Fn = taskstest.Blocking(release)
	e.m.Handle(task("k1", proto.KindPing, `{"host":"example.com"}`))
	e.snd.wait(1)
	done := make(chan struct{})
	go func() { e.m.Drain(context.Background()); close(done) }() // never gives up
	close(release)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Drain did not return after the task finished")
	}
	if r := payload[proto.Result](t, e.snd.wait(2)[1]); r.Status != proto.StatusOK {
		t.Fatalf("a task that finishes during Drain must not be cancelled: %+v", r)
	}
}

func TestWaitIdleCoversResultDelivery(t *testing.T) {
	e := newEnv(t, settings.Settings{})
	g := &gateSender{recSender: e.snd, gate: make(chan struct{}), entered: make(chan struct{}, 1)}
	var once sync.Once
	release := func() { once.Do(func() { close(g.gate) }) }
	t.Cleanup(release) // never leave the sending goroutine blocked, even when the test fails
	e.m.SetSender(g)
	e.m.Handle(task("k1", proto.KindDNS, `{"name":"example.com"}`))
	<-g.entered // the task has finished running and is sending its result
	if e.m.Running() != 0 {
		t.Fatalf("running = %d: the task already returned", e.m.Running())
	}
	short, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if e.m.WaitIdle(short) {
		t.Fatal("WaitIdle returned while the result was still being sent")
	}
	release()
	idle(t, e.m)
	if n := e.snd.count(); n != 2 {
		t.Fatalf("frames after WaitIdle = %d, want ack and result", n)
	}
}

func TestPauseWaitIdleResume(t *testing.T) {
	e := newEnv(t, settings.Settings{})
	release := make(chan struct{})
	e.fake.Fn = taskstest.Blocking(release)
	e.m.Handle(task("k1", proto.KindPing, `{"host":"example.com"}`))
	e.snd.wait(1)

	e.m.Pause()
	e.m.Handle(task("k2", proto.KindPing, `{"host":"example.com"}`))
	fs := e.snd.wait(3)
	ack := payload[proto.Ack](t, fs[1])
	res := payload[proto.Result](t, fs[2])
	if ack.Accepted || ack.Code != proto.CodeNodeBusy || res.TaskID != "k2" || res.Status != proto.StatusRejected || res.Code != proto.CodeNodeBusy {
		t.Fatalf("task during a pause: ack=%+v result=%+v", ack, res)
	}
	if e.m.Running() != 1 {
		t.Fatalf("running = %d: Pause must not stop the running task", e.m.Running())
	}

	short, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if e.m.WaitIdle(short) {
		t.Fatal("WaitIdle reported idle while k1 runs")
	}
	close(release)
	idle(t, e.m)
	if n := e.snd.count(); n != 4 { // WaitIdle returns only after the result of k1 is sent
		t.Fatalf("frames after WaitIdle = %d, want 4", n)
	}
	if r := payload[proto.Result](t, e.snd.wait(4)[3]); r.TaskID != "k1" || r.Status != proto.StatusOK {
		t.Fatalf("k1 = %+v", r)
	}

	e.m.Resume()
	e.m.Handle(task("k3", proto.KindPing, `{"host":"example.com"}`))
	fs = e.snd.wait(6)
	if a := payload[proto.Ack](t, fs[4]); !a.Accepted || a.TaskID != "k3" {
		t.Fatalf("task after Resume: %+v", a)
	}
	idle(t, e.m)
}

func TestWaitIdleWhenIdleIgnoresContext(t *testing.T) {
	e := newEnv(t, settings.Settings{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if !e.m.WaitIdle(ctx) {
		t.Fatal("an idle manager must report idle even with a finished context")
	}
}

func TestResumeDoesNotReopenAfterDrain(t *testing.T) {
	e := newEnv(t, settings.Settings{})
	e.m.Drain(context.Background()) // nothing running: returns at once
	e.m.Resume()
	e.m.Handle(task("k1", proto.KindPing, `{"host":"example.com"}`))
	fs := e.snd.wait(2)
	if a := payload[proto.Ack](t, fs[0]); a.Accepted || a.Code != proto.CodeNodeBusy {
		t.Fatalf("Resume re-opened a drained manager: %+v", a)
	}
}

func TestUnsupportedRunner(t *testing.T) {
	e := newEnvOpts(t, settings.Settings{}, envOpts{runner: tasks.Unsupported{}})
	e.m.Handle(task("k1", proto.KindPing, `{"host":"example.com"}`))
	fs := e.snd.wait(2)
	ack := payload[proto.Ack](t, fs[0])
	res := payload[proto.Result](t, fs[1])
	if ack.Accepted || ack.Code != proto.CodeUnsupported || res.Status != proto.StatusRejected || res.Code != proto.CodeUnsupported {
		t.Fatalf("ack=%+v result=%+v", ack, res)
	}
	r := tasks.Unsupported{}.Run(context.Background(), task("k2", proto.KindPing, `{}`), proto.NodeConfig{}, nil)
	if r.Status != proto.StatusFailed || r.Code != proto.CodeInternal || r.TaskID != "k2" {
		t.Fatalf("Run = %+v", r)
	}
}

// progressBehindResult reports the index of the first progress frame that
// follows a result frame (-1 = none): the center treats a progress frame after
// its task's result as a protocol violation.
func (r *recSender) progressBehindResult() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	seen := false
	for i, f := range r.frames {
		switch f.Type {
		case proto.TypeResult:
			seen = true
		case proto.TypeProgress:
			if seen {
				return i
			}
		}
	}
	return -1
}

// A runner that goes on emitting after Run returned (a leaked goroutine) must
// not put a progress frame behind the result: emits after the return are
// dropped, emits before it are delivered.
func TestEmitAfterRunReturnedIsDropped(t *testing.T) {
	hop := taskstest.SampleProgress(proto.KindTrace)
	t.Run("emit after the result was sent", func(t *testing.T) {
		e := newEnv(t, settings.Settings{})
		late := make(chan struct{})
		var wg sync.WaitGroup
		e.fake.Fn = func(_ context.Context, tk proto.Task, emit tasks.Emit) proto.Result {
			emit(1, hop) // on time
			wg.Add(1)
			go func() { defer wg.Done(); <-late; emit(2, hop) }()
			return taskstest.OK(tk, nil)
		}
		e.m.Handle(task("k1", proto.KindTrace, `{"host":"example.com"}`))
		e.snd.wait(3) // ack, the on-time progress, result
		close(late)
		wg.Wait()
		idle(t, e.m)
		if n := e.snd.count(); n != 3 {
			t.Fatalf("%d frames, want 3 (ack, progress, result): the late emit was sent", n)
		}
		if i := e.snd.progressBehindResult(); i >= 0 {
			t.Fatalf("frame %d is a progress frame behind the result", i)
		}
	})

	t.Run("emit racing with the return", func(t *testing.T) {
		e := newEnv(t, settings.Settings{})
		stop := make(chan struct{})
		var wg sync.WaitGroup
		e.fake.Fn = func(_ context.Context, tk proto.Task, emit tasks.Emit) proto.Result {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for step := 1; ; step++ {
					select {
					case <-stop:
						return
					default:
					}
					emit(step, hop)
				}
			}()
			time.Sleep(5 * time.Millisecond) // let some progress through before returning
			return taskstest.OK(tk, nil)
		}
		e.m.Handle(task("k1", proto.KindTrace, `{"host":"example.com"}`))
		waitFor(t, "the result", func() bool {
			e.snd.mu.Lock()
			defer e.snd.mu.Unlock()
			for _, f := range e.snd.frames {
				if f.Type == proto.TypeResult {
					return true
				}
			}
			return false
		})
		time.Sleep(30 * time.Millisecond) // the leaked emitter keeps trying
		close(stop)
		wg.Wait()
		idle(t, e.m)
		if i := e.snd.progressBehindResult(); i >= 0 {
			t.Fatalf("frame %d is a progress frame behind the result", i)
		}
	})
}

// A deadline is center time and the center never sets one more than 35 minutes
// ahead. A deadline far beyond that counts as one hour ahead, so its result is
// not kept in the buffer for years: unacknowledged, it is gone an hour plus the
// 10-minute grace later.
func TestFarDeadlineDoesNotPinTheBuffer(t *testing.T) {
	clk := newFakeClock()
	e := newEnvOpts(t, settings.Settings{}, envOpts{now: clk.Now})
	far := task("kFar", proto.KindDNS, `{"name":"example.com"}`)
	far.DeadlineUnixMs = clk.Now().AddDate(100, 0, 0).UnixMilli()
	e.m.Handle(far)
	fs := e.snd.wait(2)
	if r := payload[proto.Result](t, fs[1]); r.TaskID != "kFar" || r.Status != proto.StatusOK {
		t.Fatalf("result = %+v", r)
	}
	if e.buf.Len() != 1 {
		t.Fatalf("the result is not buffered: %d", e.buf.Len())
	}
	clk.Advance(time.Hour + 9*time.Minute)
	if e.buf.Len() != 1 {
		t.Fatal("the result expired too early")
	}
	clk.Advance(2 * time.Minute)
	if e.buf.Len() != 0 {
		t.Fatal("the result of a task with a deadline a century ahead outlived an hour plus the grace")
	}
}

// The task itself runs at most an hour (the deadline counts as at most
// maxDeadlineAhead away), whatever deadline it has.
func TestFarDeadlineRunsAtMostAnHour(t *testing.T) {
	e := newEnv(t, settings.Settings{})
	got := make(chan time.Duration, 1)
	e.fake.Fn = func(ctx context.Context, tk proto.Task, emit tasks.Emit) proto.Result {
		d, _ := ctx.Deadline()
		got <- time.Until(d)
		return taskstest.OK(tk, emit)
	}
	far := task("kFar", proto.KindDNS, `{"name":"example.com"}`)
	far.DeadlineUnixMs = time.Now().AddDate(100, 0, 0).UnixMilli()
	e.m.Handle(far)
	select {
	case d := <-got:
		if d > time.Hour || d < 59*time.Minute {
			t.Fatalf("the task may run %v, want an hour", d)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the task did not run")
	}
}

// A reason explains a failure only: the runtime keeps it on failed and
// timeout results and drops it everywhere else, also when it replaces an
// unsendable result with failed/internal.
func TestReasonOnlyOnFailures(t *testing.T) {
	e := newEnv(t, settings.Settings{})
	e.fake.Fn = func(ctx context.Context, tk proto.Task, emit tasks.Emit) proto.Result {
		switch tk.TaskID {
		case "kOK":
			r := taskstest.OK(tk, emit)
			r.Reason = proto.ReasonTLSReset
			return r
		case "kBig":
			big := taskstest.SampleResult(proto.KindHTTP).(*proto.HTTPResult)
			big.Title = strings.Repeat("x", proto.MaxFrameBytes)
			data, _ := json.Marshal(big)
			return proto.Result{Status: proto.StatusFailed, Code: proto.CodeHTTPFailed, Reason: proto.ReasonConnReset, Data: data}
		case "kTimeout":
			return proto.Result{Status: proto.StatusTimeout, Code: proto.CodeTimeout, Reason: proto.ReasonTLSTimeout}
		}
		return proto.Result{Status: proto.StatusFailed, Code: proto.CodeHTTPFailed, Reason: proto.ReasonTLSReset}
	}
	want := map[string]proto.FailReason{"kOK": "", "kBig": "", "kTimeout": proto.ReasonTLSTimeout, "kFailed": proto.ReasonTLSReset}
	for id := range want {
		e.m.Handle(task(id, proto.KindHTTP, `{"url":"https://example.com/"}`))
	}
	seen := map[string]bool{}
	for _, f := range e.snd.wait(2 * len(want)) {
		if f.Type != proto.TypeResult {
			continue
		}
		r := payload[proto.Result](t, f)
		seen[r.TaskID] = true
		if r.Reason != want[r.TaskID] {
			t.Errorf("%s: %s/%s reason %q, want %q", r.TaskID, r.Status, r.Code, r.Reason, want[r.TaskID])
		}
	}
	for id := range want {
		if !seen[id] {
			t.Fatalf("no result for %s", id)
		}
	}
	idle(t, e.m)
}
