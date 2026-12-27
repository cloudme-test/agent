package main

import (
	"context"
	"log/slog"
	"slices"

	"go.cloud.me/test-agent/egress"
	"go.cloud.me/test-agent/nameservers"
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
	watch   *caps.Watch
}

// newMeasurement detects the host capabilities (caps.Watch) and builds the probe
// executor with the same list, so hello and the executor's own capability check
// always agree; recheck keeps them so. Traffic is estimated with
// probe.EstimateBytes.
//
// caps.Detect probes the network (a TCP connect to root servers' port 53 for
// dns_tcp); on a host that filters it, it can take about 12 seconds. ctx cuts
// it short.
//
// droid is the phone's setup on the android platform (nil elsewhere): see
// androidProbeOptions.
func newMeasurement(ctx context.Context, p platform.Profile, s settings.Settings, log *slog.Logger, droid *androidRuntime,
	servers *nameservers.Keeper) measurement {
	netID := androidNetID(droid)
	if onMac {
		netID = egress.NetworkID
	}
	w := caps.NewWatch(ctx, caps.Options{NoAPI: !runsAPI(p.Platform)}, netID)
	log.Info("capabilities", "caps", w.List())
	o := androidProbeOptions(droid)
	o.Resolver, o.SystemServers = servers, servers.ForTests
	m := measurementFor(w.List(), o)
	m.watch = w
	return m
}

// runsAPI reports whether the API check may run here at all. It sends requests of
// any kind to an address the center names and is for the center's own nodes, which
// are servers. What only people run at home, a Mac, a phone or a router, refuses
// it whoever asks: without the capability neither hello nor the executor knows it.
func runsAPI(p proto.Platform) bool {
	return p == proto.PlatformLinux || p == proto.PlatformDocker
}

// setupMeasurement returns the agent.Config.Setup and Recheck of the real
// program. The agent calls setup once, after the router clock wait and before
// registering, because a router starts before its network is up and the
// capabilities must be detected when it is. ctx is the agent's: a signal cuts the
// detection short. It calls recheck every little while after that: the network may
// come up later, or change.
func setupMeasurement(p platform.Profile, s settings.Settings, log *slog.Logger, droid *androidRuntime, servers *nameservers.Keeper) (setup func(context.Context) (tasks.Runner, func(proto.Task, proto.Result) int64, []proto.Capability),
	recheck func(context.Context) []proto.Capability) {
	var m measurement
	setup = func(ctx context.Context) (tasks.Runner, func(proto.Task, proto.Result) int64, []proto.Capability) {
		m = newMeasurement(ctx, p, s, log, droid, servers)
		return m.runner, m.traffic, m.caps
	}
	return setup, func(ctx context.Context) []proto.Capability { return m.recheck(ctx) }
}

// recheck looks again at what the host can do, tells the executor and returns the
// list for the next hello.
func (m *measurement) recheck(ctx context.Context) []proto.Capability {
	list := m.watch.Look(ctx)
	if !slices.Equal(list, m.caps) {
		m.runner.(runnerAdapter).r.(*probe.Executor).SetCaps(list)
		m.caps = list
	}
	return list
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
