package agent

// Probing the gateways while connected.
//
// A connected agent makes a short signed probe connection (package gwprobe)
// to every gateway of its current list, the one it is connected to included,
// so that each gateway can measure the round trip to this node server-side (the
// center checks the location the node claims against those round trips). The
// gateway of the session is probed too: a probe is an application-level round
// trip that the node cannot shorten and that does not depend on any proxy
// configuration, so every gateway is measured the same way. A session through
// the Cloudflare-fronted fallback (or through a proxy site that does not pass
// X-Tcpinfo-Rtt) gives no session sample at all. The agent measures and reports
// nothing itself, and a probe has no effect on the session, the backoff,
// status.json, last_error or tasks.
//
// The schedule is per gateway and belongs to the agent, not to a session
// (probeNext): a gateway first seen in the list is due one period later, and
// every probe attempt, failed or not, moves it one period past the attempt's
// end, the period drawn from [1, 1.2] × ProbeEvery. So a gateway is never
// probed twice within ProbeEvery, also as the gateway sees it (a probe that
// took long does not bring the next one closer), neither across reconnects (a
// reconnect neither resets nor duplicates the schedule) nor across restarts (a
// new process waits a full period). Probes run only during a session: after each welcome the agent
// waits a random part of ProbeSettle, probes the gateways that are due one
// after the other with a random pause, and sleeps until the next one is due.
// While ProbeIdleBelow or more tasks run, the due gateways are put off by
// ProbeBusyRetry: a busy uplink would only inflate the round trip, and probes
// must not compete with measurements. The fallback is not in the list and is
// never probed. A round ends with the session or the agent; a failed probe is
// a debug log line and nothing else.

import (
	"context"
	"slices"
	"time"

	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/gwprobe"
)

// probePeriod draws one probe period from [1, 1.2] × ProbeEvery: never less
// than ProbeEvery (at most one probe per gateway per window).
func (a *agent) probePeriod() time.Duration {
	return time.Duration((1 + 0.2*a.rand()) * float64(a.c.ProbeEvery))
}

// randUpTo draws a duration from [0, d]; none for d ≤ 0.
func (a *agent) randUpTo(d time.Duration) time.Duration {
	if d <= 0 {
		return 0
	}
	return time.Duration(a.rand() * float64(d))
}

// probeLoop runs for one session, from its welcome until it ends: it probes
// the gateways that are due and sleeps until the next one is. The schedule is
// the agent's, so a reconnect starts a fresh loop on the same schedule.
func (a *agent) probeLoop(l *live) {
	if !sleepOn(l.ctx, a.randUpTo(a.c.ProbeSettle)) {
		return
	}
	for {
		due, wait := a.dueProbes()
		if len(due) == 0 {
			if !sleepOn(l.ctx, wait) {
				return
			}
			continue
		}
		a.probeRound(l, due)
		if l.ctx.Err() != nil {
			return
		}
	}
}

// dueProbes returns the gateways of the current list (each once, in list
// order) whose probe is due now, and otherwise how long until the next one is
// due (at most ProbeEvery). A gateway seen for the first time is due one
// period from now.
func (a *agent) dueProbes() ([]proto.GatewayInfo, time.Duration) {
	a.regMu.Lock()
	gateways := slices.Clone(a.boot.Gateways)
	a.regMu.Unlock()
	now := a.c.Now()
	a.probeMu.Lock()
	defer a.probeMu.Unlock()
	if a.probeNext == nil {
		a.probeNext = map[string]time.Time{}
	}
	var due []proto.GatewayInfo
	wait := a.c.ProbeEvery
	seen := map[string]bool{}
	for _, g := range gateways {
		if seen[g.ID] {
			continue
		}
		seen[g.ID] = true
		next, ok := a.probeNext[g.ID]
		if !ok {
			next = now.Add(a.probePeriod())
			a.probeNext[g.ID] = next
		}
		if d := next.Sub(now); d > 0 {
			wait = min(wait, d)
			continue
		}
		due = append(due, g)
	}
	return due, wait
}

// claimProbe moves gateway id's next probe one period ahead of now and
// reports whether it was due: only the caller that claims a due gateway
// probes it, so two loops (an ending session's and the next one's) never
// probe the same gateway twice.
func (a *agent) claimProbe(id string) bool {
	now := a.c.Now()
	a.probeMu.Lock()
	defer a.probeMu.Unlock()
	next, ok := a.probeNext[id]
	if !ok || next.After(now) {
		return false
	}
	a.probeNext[id] = now.Add(a.probePeriod())
	return true
}

// probeDone moves gateway id's next probe to at least one period after now,
// the end of the attempt just made. claimProbe counted the period from the
// attempt's start; a probe that took long (a slow gateway or a node under load)
// would otherwise be followed at once by the next one, which the gateway would
// then see less than a period after this one.
func (a *agent) probeDone(id string) {
	next := a.c.Now().Add(a.probePeriod())
	a.probeMu.Lock()
	defer a.probeMu.Unlock()
	if next.After(a.probeNext[id]) {
		a.probeNext[id] = next
	}
}

// postponeProbes puts off every gateway of gws that is still due by d.
func (a *agent) postponeProbes(gws []proto.GatewayInfo, d time.Duration) {
	now := a.c.Now()
	a.probeMu.Lock()
	defer a.probeMu.Unlock()
	for _, g := range gws {
		if next, ok := a.probeNext[g.ID]; ok && !next.After(now) {
			a.probeNext[g.ID] = now.Add(d)
		}
	}
}

// probeRound probes the due gateways one after the other, with a random pause
// of up to ProbeSpacing between two probes. It returns when they are done,
// when the node got busy (the rest is put off by ProbeBusyRetry) or when the
// session ended (the rest stays due for the next session).
func (a *agent) probeRound(l *live, due []proto.GatewayInfo) {
	cfg := gwprobe.Config{Identity: a.id, Control: a.gatewayControl, Hello: a.baseHello(), TLS: a.c.TLS, UserAgent: a.userAgent(), Log: a.log}
	probed, ok := 0, 0
	for i, g := range due {
		if probed > 0 && !sleepOn(l.ctx, a.probePause()) {
			break
		}
		if l.ctx.Err() != nil {
			break
		}
		if n := a.mgr.Running(); n >= a.c.ProbeIdleBelow {
			a.postponeProbes(due[i:], a.c.ProbeBusyRetry)
			a.log.Debug("probes put off: tasks are running", "running", n, "gateways", len(due)-i)
			break
		}
		if !a.claimProbe(g.ID) {
			continue
		}
		probed++
		err := gwprobe.Probe(l.ctx, cfg, g)
		a.probeDone(g.ID)
		if err != nil {
			if l.ctx.Err() == nil {
				a.log.Debug("probe failed", "gateway", g.ID, "err", err)
			}
			continue
		}
		ok++
	}
	if probed > 0 && l.ctx.Err() == nil {
		a.log.Info("probed the gateways", "gateways", probed, "ok", ok)
	}
}

// probePause draws the pause before a probe from [0, ProbeSpacing]; a negative
// ProbeSpacing means none.
func (a *agent) probePause() time.Duration { return a.randUpTo(a.c.ProbeSpacing) }

// sleepOn waits d, or until ctx ends; it reports whether ctx is still alive.
func sleepOn(ctx context.Context, d time.Duration) bool {
	if d > 0 {
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-t.C:
		case <-ctx.Done():
		}
	}
	return ctx.Err() == nil
}
