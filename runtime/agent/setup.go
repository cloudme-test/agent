package agent

import (
	"context"
	"sync"

	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/tasks"
)

// liveRunner is the tasks.Runner of the agent's manager. The manager is built
// before Run knows the executor (Config.Setup runs after the router clock
// wait), so the manager talks to this indirection, which starts out with the
// Config's runner and traffic estimate and is switched once, before the first
// session exists and so before the first task can arrive.
type liveRunner struct {
	mu      sync.RWMutex
	r       tasks.Runner
	traffic func(proto.Task, proto.Result) int64
}

func (l *liveRunner) set(r tasks.Runner, traffic func(proto.Task, proto.Result) int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.r, l.traffic = r, traffic
}

func (l *liveRunner) get() (tasks.Runner, func(proto.Task, proto.Result) int64) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.r, l.traffic
}

func (l *liveRunner) Check(t proto.Task, cfg proto.NodeConfig) (proto.ErrorCode, string) {
	r, _ := l.get()
	return r.Check(t, cfg)
}

func (l *liveRunner) Run(ctx context.Context, t proto.Task, cfg proto.NodeConfig, emit tasks.Emit) proto.Result {
	r, _ := l.get()
	return r.Run(ctx, t, cfg, emit)
}

// estimate is the manager's Traffic: the current estimate, 0 when there is none.
func (l *liveRunner) estimate(t proto.Task, r proto.Result) int64 {
	if _, f := l.get(); f != nil {
		return f(t, r)
	}
	return 0
}

// setup calls Config.Setup once and installs what it returns: the runner and
// the traffic estimate for the manager, and the capability list for hello (the
// very list the executor was built with). It reports false when ctx ended
// during the detection.
func (a *agent) setup(ctx context.Context) bool {
	r, traffic, caps := a.c.Setup(ctx)
	if ctx.Err() != nil {
		return false
	}
	if r == nil {
		r = tasks.Unsupported{}
	}
	if caps == nil {
		caps = []proto.Capability{}
	}
	a.live.set(r, traffic)
	a.caps.Store(&caps)
	return true
}
