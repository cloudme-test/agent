// Package tasks receives tasks from the session, asks the Runner (probe.Runner)
// whether it can run them, enforces the owner's limits, runs the accepted ones
// and delivers exactly one result per task. Every result is kept in the result
// buffer until the gateway confirms it with result_ack (stored or permanently
// refused), until the task deadline plus 10 minutes has passed, or until it is
// the oldest result in a full buffer; protocol rules are in proto/frame.go.
package tasks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"math/rand/v2"
	"runtime/debug"
	"sync"
	"time"
	"unicode/utf8"

	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/awake"
	"go.cloud.me/test-agent/runtime/limits"
	"go.cloud.me/test-agent/runtime/resultbuf"
)

// ErrNotConnected is returned by a Sender without a live session.
var ErrNotConnected = errors.New("tasks: not connected")

// Sender sends one frame on the current session.
type Sender interface {
	Send(t proto.FrameType, payload any) error
}

// Options wires the manager. Runner, Limits and Buffer are required.
type Options struct {
	Runner  Runner
	Traffic func(task proto.Task, r proto.Result) int64 // probe.EstimateBytes; nil = not counted
	Limits  *limits.Limits
	Buffer  *resultbuf.Buffer
	Load1   func() float64
	Now     func() time.Time
	Log     *slog.Logger
	// Awake is the phone the agent runs on (package awake), nil elsewhere: it is
	// held awake while a task runs.
	Awake awake.Keeper
	// OverdueGrace is how long a probe may go on after its time was up or it was
	// cancelled before it is left behind (Manager.await); 0 = 5 s.
	OverdueGrace time.Duration
}

const (
	maxMessage = 512
	recentMax  = 4096
	// againAfter is how long after it was sent a result without a confirmation is sent
	// again on the same session, a little more for each node (Manager.repeat). The
	// time doubles with every try, up to againMost. A gateway that could not take a
	// result does not say so.
	againAfter = 5 * time.Second
	againMost  = time.Minute
	// resultGrace is how long after its deadline the center still accepts a
	// result. An unconfirmed result is dropped after that.
	resultGrace = 10 * time.Minute
	// drainGrace is how long Drain waits for cancelled tasks to deliver their
	// results.
	drainGrace = 10 * time.Second
	// maxDeadlineAhead bounds how far ahead of the center's now a task deadline
	// counts. The center sets at most 35 minutes; the rest is room for the
	// gateway's clock. A later deadline is treated as this far ahead: the task
	// runs at most that long, and its result is not kept past now +
	// maxDeadlineAhead + resultGrace.
	maxDeadlineAhead = time.Hour
	// firstSessionMargin is how far a task that may run only once must have been
	// issued after the first session of this process began (staleLocked).
	firstSessionMargin = 2 * time.Second
	// sleptNoise is what the time asleep has to reach to count: it is the
	// difference of two clocks read one after the other, which a busy machine
	// can do a moment apart.
	sleptNoise = time.Second
)

// sleptMessage is Result.Message of a test the computer slept through.
const sleptMessage = "the computer slept during the test"

var errCancelled = errors.New("tasks: cancelled by the center")

// Manager is safe for concurrent use.
type Manager struct {
	o        Options
	mu       sync.Mutex
	sender   Sender
	gen      uint64 // session generation, +1 per SetSender(non-nil)
	cfg      proto.NodeConfig
	srvMs    int64         // Challenge.ServerTimeMs of the current session
	srvAt    time.Time     // local time (with monotonic reading) it arrived
	srvSlept time.Duration // awake.Asleep at that time
	firstMs  int64         // Challenge.ServerTimeMs of the first session of this process
	running  map[string]context.CancelCauseFunc
	recent   map[string]struct{}
	recentQ  []string
	once     map[string]int64 // tasks that may run only once: task_id → issued_at_ms, until a copy would be stale
	paused   bool             // Pause/Resume: a gateway migration is under way
	closed   bool             // Drain: the agent is shutting down; never reset
	// active counts accepted tasks whose goroutine has not finished, result
	// delivery included (running only covers the execution). idle is closed when
	// active drops to zero; it is replaced when the next task starts.
	active int
	idle   chan struct{}
	// behind counts the probes left behind that have not returned (await).
	behind int
}

// behindPerPlace bounds the probes left behind: this many for every task the
// node may run at a time.
const behindPerPlace = 4

// NewManager returns a manager; Traffic, Load1, Now and Log may be nil.
func NewManager(o Options) *Manager {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Load1 == nil {
		o.Load1 = func() float64 { return 0 }
	}
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	if o.OverdueGrace <= 0 {
		o.OverdueGrace = 5 * time.Second
	}
	return &Manager{o: o, running: map[string]context.CancelCauseFunc{}, recent: map[string]struct{}{},
		once: map[string]int64{}}
}

// SetSender sets the current session; nil means disconnected. Every new
// session starts a new generation, in which every unconfirmed result is sent
// once more (FlushBuffered).
func (m *Manager) SetSender(s Sender) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sender = s
	if s != nil {
		m.gen++
	}
}

// SetConfig stores the NodeConfig passed to the Runner. The owner's and the
// center's limits come from limits.Limits, which the caller updates as well.
func (m *Manager) SetConfig(c proto.NodeConfig) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cfg = c
}

// SetClock records the session's Challenge.ServerTimeMs and the local instant
// it arrived (time.Now(), which carries a monotonic reading). Center time is
// then derived from the monotonic clock, so wall clock steps on the node do not
// move deadlines. That clock stands still while a phone sleeps; the time slept
// is added.
func (m *Manager) SetClock(serverTimeMs int64, at time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.srvAt.IsZero() {
		m.firstMs = serverTimeMs
	}
	m.srvMs, m.srvAt, m.srvSlept = serverTimeMs, at, awake.Asleep(m.o.Awake)
}

// Running returns the number of running tasks.
func (m *Manager) Running() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.running)
}

// centerAtLocked converts the local instant now into center time.
func (m *Manager) centerAtLocked(now time.Time) time.Time {
	if m.srvAt.IsZero() {
		return now
	}
	slept := awake.Asleep(m.o.Awake) - m.srvSlept
	if slept < sleptNoise {
		slept = 0
	}
	return time.UnixMilli(m.srvMs).Add(now.Sub(m.srvAt) + slept)
}

func (m *Manager) centerNow() time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.centerAtLocked(m.o.Now())
}

func (m *Manager) current() (Sender, uint64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sender, m.gen
}

func (m *Manager) send(t proto.FrameType, payload any) error {
	s, _ := m.current()
	if s == nil {
		return ErrNotConnected
	}
	return s.Send(t, payload)
}

func (m *Manager) rememberLocked(id string) {
	m.recent[id] = struct{}{}
	m.recentQ = append(m.recentQ, id)
	if len(m.recentQ) > recentMax {
		delete(m.recent, m.recentQ[0])
		m.recentQ = m.recentQ[1:]
	}
}

// staleLocked returns why a task that may run only once (proto.Task.OnceIssued)
// is not fresh, "" when it is. The agent knows by its task_id every task it has
// been given since it started, so what is left is a copy of one that an earlier
// process ran. Such a task was issued before this process had its first session.
// Both times are the center's, so the node's clock plays no part; but they come
// from two of its machines, and an agent can be back within a second, so a
// moment after the first session (firstSessionMargin) counts as before it.
//
// A time well in the future shows that the clocks do not agree, and says
// nothing about the age: refused too.
func (m *Manager) staleLocked(issuedAtMs int64) string {
	if m.srvAt.IsZero() {
		return "the center's time is not known yet"
	}
	age := m.centerAtLocked(m.o.Now()).UnixMilli() - issuedAtMs
	switch {
	case issuedAtMs < m.firstMs+firstSessionMargin.Milliseconds():
		return "issued before this agent was connected for the first time"
	case age > proto.MaxOnceAgeMs:
		return "issued too long ago"
	case age < -proto.MaxOnceAgeMs:
		return "issued in the future"
	}
	return ""
}

// rememberOnceLocked keeps the task_id of a fresh task until every copy of it is
// stale: the window of recent tasks may be too short for that when many arrive.
func (m *Manager) rememberOnceLocked(id string, issuedAtMs int64) {
	over := m.centerAtLocked(m.o.Now()).UnixMilli() - 2*proto.MaxOnceAgeMs
	for old, at := range m.once {
		if at < over {
			delete(m.once, old)
		}
	}
	m.once[id] = issuedAtMs
}

// trunc cuts s to maxMessage bytes without splitting a UTF-8 sequence.
func trunc(s string) string {
	if len(s) <= maxMessage {
		return s
	}
	n := maxMessage
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// refusalLocked returns why the manager takes no new tasks ("" = it does).
func (m *Manager) refusalLocked() string {
	switch {
	case m.closed:
		return "agent is restarting"
	case m.paused:
		return "agent is switching gateways"
	}
	return ""
}

// Pause makes the manager refuse new tasks with node_busy while the running
// ones continue (before the agent moves to another gateway). It is undone by
// Resume.
func (m *Manager) Pause() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.paused = true
}

// Resume takes new tasks again after Pause. It does not undo Drain: a
// manager that was drained for shutdown stays closed.
func (m *Manager) Resume() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.paused = false
}

// WaitIdle waits until every accepted task has finished and delivered its
// result, or ctx is done, and reports whether the manager is idle. An idle
// manager reports true even if ctx is already done. It does not stop new tasks;
// call Pause first.
func (m *Manager) WaitIdle(ctx context.Context) bool {
	for {
		m.mu.Lock()
		if m.active == 0 {
			m.mu.Unlock()
			return true
		}
		ch := m.idle
		m.mu.Unlock()
		select {
		case <-ch:
		case <-ctx.Done():
			m.mu.Lock()
			defer m.mu.Unlock()
			return m.active == 0
		}
	}
}

// Handle checks a task, acknowledges or refuses it and runs accepted tasks
// asynchronously. Every task ends with exactly one result.
//
// That a task which may run only once is not fresh is said before anything else
// (proto.CodeStaleTask), and asked again right before it starts: the center may
// give a task that was refused as busy to another node, and this one may have
// run here already.
func (m *Manager) Handle(t proto.Task) {
	if t.TaskID == "" {
		m.o.Log.Warn("task without task_id ignored")
		return
	}
	issued, once := t.OnceIssued()
	m.mu.Lock()
	if _, dup := m.running[t.TaskID]; dup {
		m.mu.Unlock()
		return
	}
	if _, dup := m.recent[t.TaskID]; dup {
		m.mu.Unlock()
		return
	}
	if _, dup := m.once[t.TaskID]; dup {
		m.mu.Unlock()
		return
	}
	m.rememberLocked(t.TaskID)
	stale := ""
	if once {
		if stale = m.staleLocked(issued); stale == "" {
			m.rememberOnceLocked(t.TaskID, issued)
		}
	}
	why, cfg := m.refusalLocked(), m.cfg
	m.mu.Unlock()
	if stale != "" {
		m.reject(t, proto.CodeStaleTask, stale)
		return
	}
	if why != "" {
		m.reject(t, proto.CodeNodeBusy, why)
		return
	}
	// The executor decides first: envelope, kind, ip_version, params,
	// capabilities and literal targets. Called without the lock.
	if code, why := m.check(t, cfg); code != "" {
		m.reject(t, code, why)
		return
	}

	m.mu.Lock()
	var code proto.ErrorCode
	var left time.Duration
	if once {
		if why = m.staleLocked(issued); why != "" {
			code = proto.CodeStaleTask
		}
	}
	if code == "" {
		code, why, left = m.admitLocked(t)
	}
	if code != "" {
		m.mu.Unlock()
		m.reject(t, code, why)
		return
	}
	ctx, cancel := context.WithCancelCause(context.Background())
	m.running[t.TaskID] = cancel
	if m.active == 0 {
		m.idle = make(chan struct{})
	}
	m.active++
	cfg = m.cfg
	m.mu.Unlock()

	_ = m.send(proto.TypeAck, proto.Ack{TaskID: t.TaskID, TestID: t.TestID, Kind: t.Kind, Ref: t.Ref, Accepted: true})
	go m.run(ctx, cancel, left, t, cfg)
}

// check calls Runner.Check; a panic in it refuses the task with internal.
func (m *Manager) check(t proto.Task, cfg proto.NodeConfig) (code proto.ErrorCode, msg string) {
	defer func() {
		if p := recover(); p != nil {
			why := panicText(t.Kind, p)
			m.o.Log.Error("runner check panic", "task", t.TaskID, "panic", why, "stack", string(debug.Stack()))
			code, msg = proto.CodeInternal, "panic: "+why
		}
	}()
	return m.o.Runner.Check(t, cfg)
}

// panicText is the value of a panic for the log and the result, which for a
// confidential kind is left out: it may be part of a request.
func panicText(k proto.Kind, v any) string {
	if k.Confidential() {
		return "(kind " + string(k) + ": not shown)"
	}
	return fmt.Sprint(v)
}

// admitLocked applies the checks that belong to the runtime: pause or restart,
// the deadline in center time, the owner's and the center's limits, concurrency.
func (m *Manager) admitLocked(t proto.Task) (proto.ErrorCode, string, time.Duration) {
	if why := m.refusalLocked(); why != "" {
		return proto.CodeNodeBusy, why, 0
	}
	left := time.UnixMilli(t.DeadlineUnixMs).Sub(m.centerAtLocked(m.o.Now()))
	if left <= 0 {
		return proto.CodeTimeout, "deadline already passed", 0
	}
	left = min(left, maxDeadlineAhead)
	if code, why := m.o.Limits.Check(t.Kind); code != "" {
		return code, why, 0
	}
	if len(m.running) >= m.o.Limits.MaxConcurrency() {
		return proto.CodeNodeBusy, "concurrency limit reached", 0
	}
	return "", "", left
}

func (m *Manager) reject(t proto.Task, code proto.ErrorCode, why string) {
	_ = m.send(proto.TypeAck, proto.Ack{TaskID: t.TaskID, TestID: t.TestID, Kind: t.Kind, Ref: t.Ref, Code: code})
	now := m.centerNow().UnixMilli()
	m.deliver(proto.Result{TaskID: t.TaskID, TestID: t.TestID, Kind: t.Kind, Ref: t.Ref,
		Status: proto.StatusRejected, Code: code, Message: trunc(why),
		StartedUnixMs: now, FinishedUnixMs: now, Load1: m.o.Load1()}, t.DeadlineUnixMs)
}

func (m *Manager) run(parent context.Context, cancel context.CancelCauseFunc, left time.Duration, t proto.Task, cfg proto.NodeConfig) {
	if m.o.Awake != nil {
		release := m.o.Awake.Hold(left + time.Minute)
		// A moment longer than the task: its result is on its way.
		defer func() { time.AfterFunc(2*time.Second, release) }()
	}
	defer m.taskDone() // last: after the result is delivered
	defer cancel(nil)
	ctx, stop := context.WithTimeout(parent, left) // monotonic from here on
	defer stop()
	since := awake.MarkNow(m.o.Awake)
	ctx, unwatch := awake.UntilSlept(ctx, m.o.Awake)
	defer unwatch()
	started := m.centerNow()
	gate := &emitGate{since: since, onLate: func() {
		m.o.Log.Warn("runner emitted after Run returned; such progress is dropped", "task", t.TaskID)
	}}
	r := m.await(ctx, t, cfg, gate)
	spoiled := since.CutOff()
	// From here on a progress frame of this task would follow its result, which
	// is a protocol violation. close waits for an emit that is sending right
	// now, so every progress frame goes out before the result is delivered.
	gate.close()
	finished := m.centerNow()

	r.TaskID, r.TestID, r.Kind, r.Ref = t.TaskID, t.TestID, t.Kind, t.Ref
	r.StartedUnixMs, r.FinishedUnixMs, r.Load1 = started.UnixMilli(), finished.UnixMilli(), m.o.Load1()
	r.Message = trunc(r.Message)
	if len(r.Data) == 0 || string(r.Data) == "null" {
		r.Data = nil // no data means no "data" key
	}
	if spoiled {
		m.addTraffic(t, r) // what was sent was sent
		// Whatever it says is wrong: the times leave the sleep out, and what came
		// meanwhile was lost. The sleep broke the test off, so it is cancelled:
		// neither the target failed nor this program, which "internal" would say.
		r.Status, r.Code, r.Reason, r.Message, r.Data = proto.StatusCancelled, "", "", sleptMessage, nil
		m.o.Log.Info("the computer slept during a test; its result is not used", "task", t.TaskID, "kind", t.Kind)
	}
	switch {
	case errors.Is(context.Cause(parent), errCancelled):
		r.Status, r.Code, r.Reason = proto.StatusCancelled, "", ""
	case r.Status == "" && errors.Is(ctx.Err(), context.DeadlineExceeded):
		r.Status, r.Code, r.Reason = proto.StatusTimeout, proto.CodeTimeout, ""
	case r.Status == "":
		r.Status, r.Code, r.Reason = proto.StatusFailed, proto.CodeInternal, ""
	case r.Status == proto.StatusRejected:
		m.o.Log.Error("executor returned rejected for an accepted task", "task", t.TaskID, "code", r.Code)
	}
	if r.Status != proto.StatusFailed && r.Status != proto.StatusTimeout {
		r.Reason = "" // a reason explains a failure only (proto.Result)
	}
	if !spoiled {
		m.addTraffic(t, r)
	}
	// Encode with the largest possible Seq so that the frame the session sends
	// later cannot grow past the limit.
	if _, err := proto.Encode(proto.TypeResult, math.MaxUint64, r); err != nil {
		msg := "result not encodable"
		if errors.Is(err, proto.ErrFrameTooLarge) {
			msg = "result too large"
		}
		m.o.Log.Error("result replaced", "task", t.TaskID, "reason", msg, "err", err)
		r.Data, r.Status, r.Code, r.Reason, r.Message = nil, proto.StatusFailed, proto.CodeInternal, "", msg
	}
	m.mu.Lock()
	delete(m.running, t.TaskID)
	m.mu.Unlock()
	m.deliver(r, t.DeadlineUnixMs)
}

// emitGate lets a task's progress frames through until its Run has returned.
// A runner may leak a goroutine that keeps calling emit; such a frame would
// arrive behind the task's result, which the protocol forbids (the center
// treats it as a violation). An atomic flag would not be enough: an emit could
// pass the check, lose the processor, and send after the result. So an emit
// holds the read lock from the check until its frame is sent, and close takes
// the write lock to set done.
//
// Nor is anything let through once the computer has slept since the task began:
// the result will say that nothing of it counts.
type emitGate struct {
	mu     sync.RWMutex
	done   bool // guarded by mu
	late   sync.Once
	onLate func() // called once, for the first emit that finds the gate closed
	since  awake.Mark
}

// send runs f unless the gate is closed.
func (g *emitGate) send(f func()) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	if g.done {
		g.late.Do(g.onLate)
		return
	}
	if g.since.CutOff() {
		return
	}
	f()
}

// close shuts the gate for good, after any emit in flight has finished.
func (g *emitGate) close() {
	g.mu.Lock()
	g.done = true
	g.mu.Unlock()
}

// await runs the task and returns its result. A runner must return soon after
// ctx is done, or the time of the test's own is over (ownLimit). One that does not
// is left behind after Options.OverdueGrace: the task ends as its context says, or
// as a timeout, without data, and its place is free again. What
// the runner still does goes nowhere (emitGate, and nobody reads its result).
// Only so many are left behind (behindPerPlace); beyond that a task keeps its
// place until its runner returns.
func (m *Manager) await(ctx context.Context, t proto.Task, cfg proto.NodeConfig, gate *emitGate) proto.Result {
	done := make(chan proto.Result, 1)
	go func() { done <- m.execute(ctx, t, cfg, gate) }()
	own := time.NewTimer(ownLimit(t))
	defer own.Stop()
	select {
	case r := <-done:
		return r
	case <-ctx.Done():
	case <-own.C:
	}
	grace := time.NewTimer(m.o.OverdueGrace)
	defer grace.Stop()
	select {
	case r := <-done:
		return r
	case <-grace.C:
	}
	limit := behindPerPlace * m.o.Limits.MaxConcurrency()
	m.mu.Lock()
	leave := m.behind < limit
	if leave {
		m.behind++
	}
	n := m.behind
	m.mu.Unlock()
	m.o.Log.Error("a probe goes on although its time is up", "task", t.TaskID, "kind", t.Kind, "left_behind", n, "gives_place_back", leave)
	if !leave {
		return <-done
	}
	go func() {
		<-done
		m.mu.Lock()
		m.behind--
		n := m.behind
		m.mu.Unlock()
		m.o.Log.Info("a probe that was left behind has returned", "task", t.TaskID, "kind", t.Kind, "left_behind", n)
	}()
	r := proto.Result{Message: "the test did not end in time"}
	if ctx.Err() == nil { // else the context says how it ended
		r.Status, r.Code = proto.StatusTimeout, proto.CodeTimeout
	}
	return r
}

// ownLimit is how long the probe of t may take by its parameters, which is what the
// runner stops it after. The task's deadline is later: it leaves time for the way of
// the task and of its result.
func ownLimit(t proto.Task) time.Duration {
	p, err := proto.ParamsFor(t.Kind, "", t.Params)
	if err != nil {
		return maxDeadlineAhead // the runner refused it, or will
	}
	return proto.TaskTimeout(p)
}

// execute calls Runner.Run; a panic in it becomes failed/internal.
func (m *Manager) execute(ctx context.Context, t proto.Task, cfg proto.NodeConfig, gate *emitGate) (r proto.Result) {
	defer func() {
		if p := recover(); p != nil {
			why := panicText(t.Kind, p)
			m.o.Log.Error("executor panic", "task", t.TaskID, "panic", why, "stack", string(debug.Stack()))
			r = proto.Result{Status: proto.StatusFailed, Code: proto.CodeInternal, Message: "panic: " + why}
		}
	}()
	return m.o.Runner.Run(ctx, t, cfg, func(step int, data any) {
		if data == nil {
			return
		}
		raw, err := json.Marshal(data)
		if err != nil {
			return
		}
		gate.send(func() {
			_ = m.send(proto.TypeProgress, proto.Progress{TaskID: t.TaskID, TestID: t.TestID, Kind: t.Kind,
				Ref: t.Ref, Step: step, Data: raw})
		})
	})
}

// addTraffic counts the task's traffic; a panic in the estimator is logged and
// must not take the agent down.
func (m *Manager) addTraffic(t proto.Task, r proto.Result) {
	if m.o.Traffic == nil {
		return
	}
	defer func() {
		if p := recover(); p != nil {
			m.o.Log.Error("traffic estimate panic", "task", t.TaskID, "panic", panicText(t.Kind, p), "stack", string(debug.Stack()))
		}
	}()
	m.o.Limits.AddTraffic(m.o.Traffic(t, r))
}

func (m *Manager) taskDone() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.active--
	if m.active == 0 {
		close(m.idle)
	}
}

// deliver keeps r until result_ack, until the task deadline plus 10 minutes, or
// until the buffer pushes it out as the oldest entry, and sends it once on the
// current session. deadlineUnixMs is center time; a refusal of a task that
// never had a usable deadline (0) gets 10 minutes from now, and a deadline more
// than maxDeadlineAhead away counts as that far. A result the buffer does not
// take (larger than the whole buffer, or already past its expiry) is sent once,
// best effort, and cannot be resent.
func (m *Manager) deliver(r proto.Result, deadlineUnixMs int64) {
	payload, err := json.Marshal(r)
	if err != nil {
		m.o.Log.Error("encode result", "task", r.TaskID, "err", err)
		return
	}
	// One clock sample: the local expiry keeps the monotonic reading of now.
	m.mu.Lock()
	now := m.o.Now()
	center := m.centerAtLocked(now)
	base := time.UnixMilli(deadlineUnixMs)
	if deadlineUnixMs <= 0 {
		base = center
	}
	if latest := center.Add(maxDeadlineAhead); base.After(latest) {
		base = latest // a bogus deadline must not keep the entry for years
	}
	bufNow := m.o.Buffer.Now()
	expires := bufNow.Add(base.Add(resultGrace).Sub(center))
	m.mu.Unlock()

	stored, dropped := m.o.Buffer.Add(r.TaskID, payload, expires)
	if dropped > 0 {
		m.o.Log.Warn("result buffer full, dropped the oldest unconfirmed results", "dropped", dropped)
	}
	// The sender is read after Add: a session that starts in between then lists
	// the result in its own FlushBuffered, and the generation claimed below is
	// never older than that session's.
	s, gen := m.current()
	if !stored {
		if s == nil {
			reason := "larger than the result buffer"
			if !expires.After(bufNow) {
				reason = "expired (past the task deadline plus 10 minutes)"
			}
			m.o.Log.Warn("result lost while disconnected", "task", r.TaskID, "reason", reason)
			return
		}
		_ = s.Send(proto.TypeResult, json.RawMessage(payload)) // best effort, cannot be resent
		return
	}
	m.repeat(r.TaskID, againAfter)
	if s == nil {
		return
	}
	if p, ok := m.o.Buffer.Claim(r.TaskID, gen); ok {
		_ = s.Send(proto.TypeResult, json.RawMessage(p))
	}
}

// repeat looks after the time d, and then ever less often, whether the result of taskID
// has been confirmed, and sends it once more if not. It ends with the confirmation, or
// when the result has expired. A new session sends what is unconfirmed by itself
// (FlushBuffered).
func (m *Manager) repeat(taskID string, d time.Duration) {
	time.AfterFunc(d+rand.N(d/2), func() {
		s, gen := m.current()
		p, waits := m.o.Buffer.Again(taskID, gen, d)
		if !waits {
			return
		}
		if p != nil && s != nil {
			_ = s.Send(proto.TypeResult, json.RawMessage(p))
		}
		m.repeat(taskID, min(2*d, againMost))
	})
}

// Ack handles result_ack: the gateway stored the result durably or refused it
// permanently.
func (m *Manager) Ack(taskID string) { m.o.Buffer.Ack(taskID) }

// Cancel stops a running task; unknown or finished tasks are ignored.
func (m *Manager) Cancel(taskID string) {
	m.mu.Lock()
	c := m.running[taskID]
	m.mu.Unlock()
	if c != nil {
		c(errCancelled)
	}
}

// FlushBuffered sends every unconfirmed result not yet sent in the current
// session (call it right after welcome). It stops at the first failed send;
// the next session sends the rest.
func (m *Manager) FlushBuffered() {
	s, gen := m.current()
	if s == nil {
		return
	}
	for _, id := range m.o.Buffer.Pending(gen) {
		p, ok := m.o.Buffer.Claim(id, gen)
		if !ok {
			continue
		}
		if err := s.Send(proto.TypeResult, json.RawMessage(p)); err != nil {
			return
		}
	}
}

// Drain refuses new tasks for good and waits for the running ones until ctx is
// done, then cancels them and waits up to 10 s for their results (used before a
// restart for an upgrade). Unlike Pause it cannot be undone.
func (m *Manager) Drain(ctx context.Context) {
	m.mu.Lock()
	m.closed = true
	m.mu.Unlock()
	if m.WaitIdle(ctx) {
		return
	}
	m.mu.Lock()
	for _, c := range m.running {
		c(errCancelled)
	}
	m.mu.Unlock()
	grace, stop := context.WithTimeout(context.Background(), drainGrace)
	defer stop()
	if !m.WaitIdle(grace) {
		m.o.Log.Warn("tasks did not stop after cancel")
	}
}
