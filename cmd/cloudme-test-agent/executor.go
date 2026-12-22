package main

import (
	"context"
	"log/slog"

	"go.cloud.me/test-agent/probe"
	"go.cloud.me/test-agent/probe/caps"
	"go.cloud.me/test-agent/probe/traceprobe"
	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/platform"
	"go.cloud.me/test-agent/runtime/settings"
	"go.cloud.me/test-agent/runtime/tasks"
)

// measurement wires the measurement executor into the runtime: the Runner,
// its traffic estimate and the host capabilities reported in hello.
type measurement struct {
	runner  tasks.Runner
	traffic func(proto.Task, proto.Result) int64
	caps    []proto.Capability
}

// newMeasurement detects the host capabilities once (caps.Detect) and builds
// the probe executor with the same list, so hello and the executor's own
// capability check always agree. Traffic is estimated with
// probe.EstimateBytes.
//
// caps.Detect probes the network (a TCP connect to root servers' port 53 for
// dns_tcp); on a host that filters it, it can take about 12 seconds. ctx cuts
// it short.
//
// droid is the phone's setup on the android platform (nil elsewhere): see
// androidProbeOptions.
func newMeasurement(ctx context.Context, p platform.Profile, s settings.Settings, log *slog.Logger, droid *androidRuntime) measurement {
	c := caps.Detect(ctx, caps.Options{})
	log.Info("capabilities", "caps", c)
	return measurementFor(c, androidProbeOptions(droid))
}

// setupMeasurement returns the agent.Config.Setup of the real program: the
// agent calls it once, after the router clock wait and before registering,
// because a router starts before its network is up and the capabilities must
// be detected when it is. ctx is the agent's: a signal cuts the detection
// short.
func setupMeasurement(p platform.Profile, s settings.Settings, log *slog.Logger, droid *androidRuntime) func(context.Context) (tasks.Runner, func(proto.Task, proto.Result) int64, []proto.Capability) {
	return func(ctx context.Context) (tasks.Runner, func(proto.Task, proto.Result) int64, []proto.Capability) {
		m := newMeasurement(ctx, p, s, log, droid)
		return m.runner, m.traffic, m.caps
	}
}

// measurementFor builds the executor for the capability list c and the
// platform's options o (Caps is set here). The executor gets exactly c, and
// the runtime reports exactly c in hello.
func measurementFor(c []proto.Capability, o probe.Options) measurement {
	o.Caps = c
	return measurement{
		runner:  runnerAdapter{probe.New(o)},
		traffic: probe.EstimateBytes,
		caps:    c,
	}
}

// runnerAdapter turns probe.Runner into tasks.Runner. The methods are the
// same; only the named Emit types differ (both are func(step int, data any)).
type runnerAdapter struct{ r probe.Runner }

func (a runnerAdapter) Check(t proto.Task, cfg proto.NodeConfig) (proto.ErrorCode, string) {
	return a.r.Check(t, cfg)
}

func (a runnerAdapter) Run(ctx context.Context, t proto.Task, cfg proto.NodeConfig, emit tasks.Emit) proto.Result {
	return a.r.Run(ctx, t, cfg, probe.Emit(emit))
}

// probeCounters is the agent.Config.LogCounters of the real program: the
// counters of the measurement code the agent writes with every
// self-measurement (v1.5): the TCP traceroute and MTR probes that took a
// refusal for the target's RST without having seen every ICMP packet, as
// their Sync ran out of time (traceprobe.SyncCapped) or as the raw socket had
// dropped messages (traceprobe.RefusedAfterDrops).
func probeCounters() []any {
	return []any{"cmt_icmp_sync_capped_total", traceprobe.SyncCapped(),
		"cmt_icmp_refused_after_drops_total", traceprobe.RefusedAfterDrops()}
}
