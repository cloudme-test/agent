package tasks

import (
	"context"

	"go.cloud.me/test-agent/proto"
)

// Emit sends one progress payload (a proto.TraceHop, proto.MTRRound or
// proto.Sample). Progress is live-only and best effort.
//
// An Emit is for the duration of Runner.Run: once the manager has taken Run's
// result, a call is dropped, because the task's result may already be on the
// wire and a progress frame behind it is a protocol violation. So a runner need
// not stop its goroutines before it returns, but nothing they emit later is
// delivered. Calls made while Run is running are safe from any goroutine. A call
// that races with the return may still go out, always before the result: the
// result is delivered only after a call that is sending at that moment has
// finished.
type Emit func(step int, data any)

// Runner executes measurements. It has exactly the methods of probe.Runner; the
// agent binary adapts probe.Runner to it.
type Runner interface {
	// Check decides, before the task is acknowledged, whether it can run on
	// this node. A non-empty code means: refuse with ack{accepted:false, code}
	// and a rejected result with the same code. Only Check may refuse a task.
	Check(task proto.Task, cfg proto.NodeConfig) (proto.ErrorCode, string)
	// Run executes an accepted task and returns its single result. It must
	// return soon after ctx is done and never returns status rejected. emit is
	// dropped once Run has returned (see Emit).
	Run(ctx context.Context, task proto.Task, cfg proto.NodeConfig, emit Emit) proto.Result
}

// Unsupported refuses every task; agent.Run uses it when Config.Runner is nil
// (the agent binary passes the executor of package probe, see
// cmd/cloudme-test-agent).
type Unsupported struct{}

func (Unsupported) Check(proto.Task, proto.NodeConfig) (proto.ErrorCode, string) {
	return proto.CodeUnsupported, "measurements are not built into this agent"
}

func (Unsupported) Run(_ context.Context, t proto.Task, _ proto.NodeConfig, _ Emit) proto.Result {
	return proto.Result{TaskID: t.TaskID, TestID: t.TestID, Kind: t.Kind, Ref: t.Ref,
		Status: proto.StatusFailed, Code: proto.CodeInternal, Message: "not checked"}
}
