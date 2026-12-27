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
// (probeNext): a gateway first seen in the list is due at once, and every probe
// attempt moves it one period past the attempt's end, the period drawn from
// [1, 1.2] × ProbeEvery. So each gateway hears of a new process soon, which may be
// the only way to learn the node's address of the family its session does not use,
// and is never probed twice within ProbeEvery after that, also as the gateway sees
// it (a probe that took long does not bring the next one closer), nor does a
// reconnect reset or duplicate the schedule. Until a gateway has accepted a probe of
// this process, a failed one is repeated after ProbeRetry, then after twice as long
// each time, until that reaches the period: a gateway that is down, or that has had
// enough probes of this node for the hour, does not cost a whole period. The time
// the computer or the phone is asleep counts (clock).
//
// Probes run only during a session: after each welcome the agent waits a random part
// of ProbeSettle, never less than a fifth of it, probes the gateways that are due one
// after the other with a random pause, and sleeps until the next one is due. A
// process that ends or loses its session within that fifth, again and again, so
// probes nobody. While ProbeIdleBelow or more tasks run, the due gateways are put
// off by ProbeBusyRetry: a busy uplink would only inflate the round trip, and probes
// must not compete with measurements. The fallback is not in the list and is
// never probed. A round ends with the session or the agent; a failed probe is
// a debug log line and nothing else.

import (
	"context"
	"slices"
	"time"

	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/awake"
	"go.cloud.me/test-agent/runtime/gwprobe"
)

// probeTurn is the place of one gateway in the schedule.
type probeTurn struct {
	at time.Time // when it is due, by clock
	// retry is how long after a failed probe the next one follows, while the gateway
	// has accepted none of this process. 0: one period, as after an accepted one.
	retry time.Duration
}

// probeWait draws how long after a probe, or after its start, the gateway is due again,
// from [1, 1.2] × the period or × retry: never less than ProbeEvery once the gateway
// has accepted a probe (at most one per window).
func (a *agent) probeWait(t probeTurn) time.Duration {
	d := a.c.ProbeEvery
	if t.retry > 0 {
		d = min(t.retry, d)
	}
	return time.Duration((1 + 0.2*a.rand()) * float64(d))
}

// probeSettle draws the wait after a welcome from [0.2, 1] × ProbeSettle; none when
// that is not positive.
func (a *agent) probeSettle() time.Duration {
	return time.Duration((0.2 + 0.8*a.rand()) * float64(max(a.c.ProbeSettle, 0)))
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
	if !a.waitAwake(l.ctx, a.probeSettle()) {
		return
	}
	for {
		due, wait := a.dueProbes()
		if len(due) == 0 {
			if !a.waitAwake(l.ctx, wait) {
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
// due (at most ProbeEvery). A gateway seen for the first time is due now.
func (a *agent) dueProbes() ([]proto.GatewayInfo, time.Duration) {
	a.regMu.Lock()
	gateways := slices.Clone(a.boot.Gateways)
	a.regMu.Unlock()
	now := a.clock()
	a.probeMu.Lock()
	defer a.probeMu.Unlock()
	if a.probeNext == nil {
		a.probeNext = map[string]probeTurn{}
	}
	var due []proto.GatewayInfo
	wait := a.c.ProbeEvery
	seen := map[string]bool{}
	for _, g := range gateways {
		if seen[g.ID] {
			continue
		}
		seen[g.ID] = true
		turn, ok := a.probeNext[g.ID]
		if !ok {
			turn = probeTurn{at: now, retry: a.c.ProbeRetry}
			a.probeNext[g.ID] = turn
		}
		if d := turn.at.Sub(now); d > 0 {
			wait = min(wait, d)
			continue
		}
		due = append(due, g)
	}
	return due, wait
}

// claimProbe moves gateway id's next probe ahead of now, as far as after a failed
// one, and reports whether it was due: only the caller that claims a due gateway
// probes it, so two loops (an ending session's and the next one's) never
// probe the same gateway twice.
func (a *agent) claimProbe(id string) bool {
	now := a.clock()
	a.probeMu.Lock()
	defer a.probeMu.Unlock()
	turn, ok := a.probeNext[id]
	if !ok || turn.at.After(now) {
		return false
	}
	turn.at = now.Add(a.probeWait(turn))
	a.probeNext[id] = turn
	return true
}

// probeDone moves gateway id's next probe past now, the end of the attempt just
// made: by a period, or after a failure by less as long as the gateway has accepted
// none (probeTurn.retry). claimProbe counted from the attempt's start; a probe that
// took long (a slow gateway or a node under load) would otherwise be followed at
// once by the next one, which the gateway would then see less than a period after
// this one.
func (a *agent) probeDone(id string, accepted bool) {
	now := a.clock()
	a.probeMu.Lock()
	defer a.probeMu.Unlock()
	turn := a.probeNext[id]
	if accepted {
		turn.retry = 0
	}
	if next := now.Add(a.probeWait(turn)); next.After(turn.at) {
		turn.at = next
	}
	if turn.retry *= 2; turn.retry >= a.c.ProbeEvery {
		turn.retry = 0
	}
	a.probeNext[id] = turn
}

// postponeProbes puts off every gateway of gws that is still due by d.
func (a *agent) postponeProbes(gws []proto.GatewayInfo, d time.Duration) {
	now := a.clock()
	a.probeMu.Lock()
	defer a.probeMu.Unlock()
	for _, g := range gws {
		if turn, ok := a.probeNext[g.ID]; ok && !turn.at.After(now) {
			turn.at = now.Add(d)
			a.probeNext[g.ID] = turn
		}
	}
}

// probeRound probes the due gateways one after the other, with a random pause
// of up to ProbeSpacing between two probes. It returns when they are done,
// when the node got busy (the rest is put off by ProbeBusyRetry) or when the
// session ended (the rest stays due for the next session).
func (a *agent) probeRound(l *live, due []proto.GatewayInfo) {
	// A phone that an alarm has woken for this would sleep again in the middle of it.
	defer awake.Hold(a.c.Awake, time.Duration(len(due))*(gwprobe.DefaultTimeout+max(a.c.ProbeSpacing, 0)))()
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
		a.probeDone(g.ID, err == nil)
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

// waitAwake waits d, also while a phone sleeps, or until ctx ends; it reports whether
// ctx is still alive. A computer is not woken: it loses its session by a sleep, and what
// waits for the end of d waits in a session.
func (a *agent) waitAwake(ctx context.Context, d time.Duration) bool {
	if d > 0 {
		t, alarm := time.NewTimer(d), awake.NewAlarm(a.c.Awake)
		defer t.Stop()
		defer alarm.Stop()
		alarm.Reset(d)
		select {
		case <-t.C:
		case <-alarm.C():
		case <-ctx.Done():
		}
	}
	return ctx.Err() == nil
}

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
