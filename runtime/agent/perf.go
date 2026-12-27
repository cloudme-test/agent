package agent

// The self-measurement (v1.2, node-perf; package perf): how much the agent's
// own processing adds to the times it reports. The agent measures soon after
// registration and then about hourly, preferably while no task runs, and puts
// the latest measurement into the next heartbeat of every session
// (sessionHeartbeat). The center keeps it with the node and estimates from it,
// per result, how much the node itself may have added.

import (
	"context"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"go.cloud.me/test-agent/proto"
)

// perfLoop measures until ctx ends: once after a random part of PerfFirst,
// then every [0.9, 1.1] × PerfEvery. A failed measurement is logged and waits
// for the next period; the last good one stays.
func (a *agent) perfLoop(ctx context.Context) {
	wait := a.randUpTo(a.c.PerfFirst)
	for {
		if !sleepOn(ctx, wait) || !a.perfIdle(ctx) {
			return
		}
		start := time.Now()
		p, err := a.c.MeasurePerf(ctx)
		var counters []any // Config.LogCounters, with every outcome's line
		if a.c.LogCounters != nil {
			counters = a.c.LogCounters()
		}
		switch {
		case ctx.Err() != nil:
			return
		case err != nil:
			a.log.Warn("self-measurement failed", append([]any{"err", err}, counters...)...)
		case !p.WellFormed():
			a.log.Warn("self-measurement out of bounds, not reported", append([]any{"perf", p}, counters...)...)
		default:
			a.perfLast.Store(&p)
			a.perfGen.Add(1)
			a.log.Info("self-measurement", append([]any{"took", time.Since(start).Round(time.Millisecond), "tls_us", p.TLSMicros,
				"parse_us", p.ParseMicros, "wake_us", p.WakeMicros, "wake_p90_us", p.WakeP90Micros,
				"wake_p99_us", p.WakeP99Micros, "wake_over_1ms_share", p.WakeOver1msShare,
				"sleep_p90_us", p.SleepP90Micros, "cpus", p.CPUs, "load1", p.Load1}, counters...)...)
		}
		wait = time.Duration((0.9 + 0.2*a.rand()) * float64(a.c.PerfEvery))
	}
}

// perfIdle waits while tasks run, PerfBusyRetry at a time and PerfMaxPostpone
// at most: a measurement must neither slow tasks down nor be slowed down by
// them, but a node that never idles still measures. It reports false when ctx
// ended.
func (a *agent) perfIdle(ctx context.Context) bool {
	for waited := time.Duration(0); a.mgr.Running() > 0 && waited < a.c.PerfMaxPostpone; waited += a.c.PerfBusyRetry {
		if !sleepOn(ctx, a.c.PerfBusyRetry) {
			return false
		}
	}
	return ctx.Err() == nil
}

// sessionHeartbeat returns the heartbeat function of one session: it adds
// the latest self-measurement to the session's first heartbeat after each new
// one, so a session that starts after a measurement sends it at once too. A
// heartbeat that is lost with its session is sent again by the next session.
func (a *agent) sessionHeartbeat() func() proto.Heartbeat {
	var sent atomic.Uint64 // the measurements up to this one went out in this session
	servers := a.nameServerNews()
	return func() proto.Heartbeat {
		hb := a.heartbeat()
		hb.DNS = servers()
		// perfLast is stored before perfGen moves: a heartbeat that reads the
		// count just before a new measurement lands may send the new values
		// under the old count, and the next heartbeat sends them again (the
		// center stores the same values twice). A measurement is never skipped.
		if gen := a.perfGen.Load(); gen != sent.Load() {
			if p := a.perfLast.Load(); p != nil {
				cp := *p
				hb.Perf = &cp
			}
			sent.Store(gen)
		}
		return hb
	}
}

// dnsEvery is how often the state of the name servers is told again when nothing about
// it has changed.
const dnsEvery = time.Hour

// nameServerNews returns what the heartbeats of one session say about the node's own
// name servers: their state in the first one, after each change and once an hour, nil
// in between and until the program's first check of them is over. A change is one of what
// is told: the counts and times move all the while and are none, and what stays on the node
// does not show by a heartbeat that says the same again.
func (a *agent) nameServerNews() func() *proto.DNSState {
	var mu sync.Mutex
	var told []proto.DNSServer
	var at time.Time
	return func() *proto.DNSState {
		if a.c.NameServers == nil {
			return nil
		}
		d, known := a.c.NameServers.State()
		if !known || len(d.Servers) == 0 { // an empty list would say something else: that a Mac asks its servers encrypted, say
			return nil
		}
		mu.Lock()
		defer mu.Unlock()
		same := slices.EqualFunc(d.Servers, told, func(x, y proto.DNSServer) bool { return x.N == y.N && x.Net == y.Net && x.State == y.State })
		if !at.IsZero() && same && a.c.Now().Sub(at) < dnsEvery {
			return nil
		}
		told, at = d.Servers, a.c.Now()
		return &d
	}
}
