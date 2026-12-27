package agent

// Following the center's gateway registry while connected.
//
// The center's bootstrap lists the active gateways; NodeConfig.GatewaysRev (in
// welcome and in config frames) names the revision of that list. The agent
// keeps knownRev, the revision it last acted on. A new revision, or the
// periodic refresh (every RefreshEvery with jitter, the safety net for a lost
// config push), makes it fetch bootstrap in the background. The new list
// becomes the one the next reconnect starts from, and decide() says whether to
// leave the current gateway: soon (at a random time within MigrateMaxDelay)
// when it left the list or cannot be reached, or at a random time within
// SwitchMaxDelay when another gateway is much faster. The random delays spread
// the reconnects of all nodes. A newer decision replaces a scheduled one; when
// it has the same reason the earlier time is kept, so a series of list changes
// cannot keep postponing a move.
//
// One measurement is one moment, and a bad moment must not count until the next
// periodic refresh, hours later. So a move that rests on a measurement is
// measured again right before it, and dropped when the reason is gone; and
// after a new list the agent looks once more, LookAgain to twice that later,
// when it found no reason to move. Neither asks the center: they measure the
// list the agent has. A new list costs at most four measurements that way.
//
// A session that ends for any other reason
// drops its scheduled move. A migration stops taking tasks, lets the running
// ones finish (at most DrainTimeout), ends the session and reconnects without
// backing off; the next welcome takes tasks again.

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/awake"
	"go.cloud.me/test-agent/runtime/gwselect"
	"go.cloud.me/test-agent/runtime/session"
)

// errMigrating ends a session on purpose: the agent moves to another gateway.
var errMigrating = errors.New("agent: moving to another gateway")

// maxRevFetchSpread bounds the random wait before the first fetch of a refresh
// asked for by a new revision (see revFetchSpread).
const maxRevFetchSpread = 30 * time.Second

const (
	// A gateway counts as much faster than the current one when it is at least
	// 30 % faster (RTT ≤ 7/10 of the current) and at least 20 ms.
	switchNum, switchDen = 7, 10
	minSwitchGain        = 20 * time.Millisecond
)

// moveReason is what a refresh concluded for the current session.
type moveReason int

const (
	stay              moveReason = iota
	reasonLeft                   // the gateway is no longer in the active list (or the agent is on the fallback and gateways are listed)
	reasonUnreachable            // listed, but the new measurement could not reach it over the session's path
	reasonFaster                 // another gateway is much faster
	reasonOffFallback            // on the fallback, and a listed gateway answers
	reasonCaps                   // the node can do other things than its hello said (capsLoop)
)

func (r moveReason) String() string {
	switch r {
	case reasonLeft:
		return "gateway left the active list"
	case reasonUnreachable:
		return "gateway unreachable in the new measurement"
	case reasonFaster:
		return "a much faster gateway is listed"
	case reasonOffFallback:
		return "on the fallback and a gateway answers"
	case reasonCaps:
		return "what this node can do has changed"
	}
	return "stay"
}

// soon reports whether r is a reason to move within MigrateMaxDelay (the
// gateway left, cannot be reached, or the agent is on the fallback while a
// gateway answers); a much faster gateway waits up to SwitchMaxDelay.
func (r moveReason) soon() bool {
	return r == reasonLeft || r == reasonUnreachable || r == reasonOffFallback
}

// measured reports whether r rests on what the agent measured, so that a second
// look can find it gone. The list alone says that a gateway was left.
func (r moveReason) measured() bool {
	return r == reasonUnreachable || r == reasonFaster || r == reasonOffFallback
}

// plan is what a refresh tells the follower of the session.
type plan struct {
	reason  moveReason
	newList bool // the list came because of a new revision, not of the periodic timer, and has gateways
}

// keepScheduled reports whether a move already scheduled at `at` for reason
// `scheduled` stays as it is when a newer decision r would move at newAt: the
// newer decision is of the same class (see soon) and not earlier. Otherwise the
// newer decision replaces the scheduled one.
func keepScheduled(scheduled moveReason, at time.Time, r moveReason, newAt time.Time) bool {
	return r != stay && r.soon() == scheduled.soon() && !newAt.Before(at)
}

// sessionMigrated reports whether the session of l, run under the agent's
// context ctx, ended because a migration ended it; err is what session.Run
// returned. An error frame of the gateway (duplicate_session, node_disabled, …)
// that raced with the migration's cancel wins: it keeps its long wait and its
// last_error.
func sessionMigrated(ctx context.Context, l *live, err error) bool {
	var remote *session.RemoteError
	return ctx.Err() == nil && errors.Is(context.Cause(l.ctx), errMigrating) && !errors.As(err, &remote)
}

// maxDelay is the upper bound of the random delay before acting on r.
func (a *agent) maxDelay(r moveReason) time.Duration {
	if r.soon() {
		return a.c.MigrateMaxDelay
	}
	return a.c.SwitchMaxDelay
}

// revFetchSpread bounds the random wait before the first fetch of a refresh
// asked for by a new revision, so that the nodes that got the same config push
// do not all ask the center at the same moment: a twentieth of
// MigrateMaxDelay, at most 30 seconds.
func (a *agent) revFetchSpread() time.Duration {
	return min(maxRevFetchSpread, a.c.MigrateMaxDelay/20)
}

// decide says whether the fresh gateway list b is a reason to leave the gateway
// of the session connected over cur. rank measures b (gwselect.Rank order); it
// is only called when there is something to measure.
//
//   - A list without gateways moves nobody (all gateways disabled, or a mistake
//     of the center: it is not trusted, like it never replaces the disk cache).
//   - On the fallback, the agent moves only when a listed gateway answers;
//     otherwise every push and every refresh would pause and drain for nothing.
//   - A gateway no longer listed, or not reachable over the session's path in
//     the new measurement while another one answers, is left soon. When none
//     answers at all, the node's own line is down, not its gateway: there is
//     nowhere to go, and the session may outlive it.
//   - Otherwise the agent moves only to a much faster gateway. The current
//     gateway's latency is that of the candidate with its ID and its path kind
//     (domain or IP-direct), the session's own address when it is listed; the
//     best is the first reachable non-fallback candidate in Rank order.
func decide(cur gwselect.Candidate, b proto.Bootstrap, rank func() []gwselect.Candidate) moveReason {
	if len(b.Gateways) == 0 {
		return stay
	}
	if cur.Fallback {
		if slices.ContainsFunc(rank(), func(c gwselect.Candidate) bool { return !c.Fallback && c.Err == nil }) {
			return reasonOffFallback
		}
		return stay
	}
	if !slices.ContainsFunc(b.Gateways, func(g proto.GatewayInfo) bool { return g.ID == cur.ID }) {
		return reasonLeft
	}
	ranked := rank()
	mine := -1
	for i, c := range ranked {
		if c.Fallback || c.ID != cur.ID || (c.Pin == "") != (cur.Pin == "") {
			continue
		}
		if mine < 0 || c.URL == cur.URL && ranked[mine].URL != cur.URL {
			mine = i
		}
	}
	first := slices.IndexFunc(ranked, func(c gwselect.Candidate) bool { return !c.Fallback && c.Err == nil })
	if first < 0 {
		return stay
	}
	if mine < 0 || ranked[mine].Err != nil {
		return reasonUnreachable
	}
	best, now := ranked[first], ranked[mine]
	if best.ID != cur.ID && best.RTT*switchDen <= now.RTT*switchNum && now.RTT-best.RTT >= minSwitchGain {
		return reasonFaster
	}
	return stay
}

// live is one session from welcome to its end, as the registry follower sees
// it. It is created before the dial; it becomes a.cur at welcome.
type live struct {
	cand   gwselect.Candidate
	ctx    context.Context         // the session's context: done when the session ends
	cancel context.CancelCauseFunc // ends the session (cause errMigrating for a migration)
	// plan carries the latest decision of a refresh to the follower; refreshed
	// tells it that a refresh finished (restart the periodic timer). Both have
	// capacity 1 and are written without blocking.
	plan      chan plan
	refreshed chan struct{}
	caps      []proto.Capability // what the session's hello said the node can do (set before the dial)
}

func newLive(ctx context.Context, cand gwselect.Candidate) *live {
	sctx, cancel := context.WithCancelCause(ctx)
	return &live{cand: cand, ctx: sctx, cancel: cancel, plan: make(chan plan, 1), refreshed: make(chan struct{}, 1)}
}

func (l *live) refreshDone() {
	if l == nil {
		return
	}
	select {
	case l.refreshed <- struct{}{}:
	default:
	}
}

// rand returns a.c.Rand() clamped to [0, 1].
func (a *agent) rand() float64 { return min(max(a.c.Rand(), 0), 1) }

// refreshPeriod draws the next periodic refresh delay from [0.9, 1.1] × RefreshEvery.
func (a *agent) refreshPeriod() time.Duration {
	return time.Duration((0.9 + 0.2*a.rand()) * float64(a.c.RefreshEvery))
}

// nextBootstrap returns the gateway list for the next round of connection
// attempts and makes it the agent's current list.
//
// freshMin is the min_agent_version of the center's answer to this round's
// request ("" when the center could not be asked or set none): a cached or
// kept list carries no upgrade offer, so only a fresh answer's minimum can
// keep the agent from connecting.
func (a *agent) nextBootstrap(ctx context.Context) (b proto.Bootstrap, freshMin string) {
	a.regMu.Lock()
	prev, gen := a.boot, a.bootGen
	a.regMu.Unlock()
	b, src := a.bootstrap(ctx, prev)
	if src == fromCenter || src == fromEmptyAnswer {
		freshMin = b.MinAgentVersion
	}
	a.regMu.Lock()
	defer a.regMu.Unlock()
	if src != fromCenter && a.bootGen != gen {
		// A refresh replaced the list while this round's request failed or came
		// back without gateways: that list is newer than prev and the disk cache.
		// An offer of the empty answer still applies to this round.
		a.bootFresh = false
		cur := a.boot
		cur.Upgrade = b.Upgrade
		return cur, freshMin
	}
	a.boot, a.bootFresh = b, src == fromCenter
	a.bootGen++
	if src != fromPrev {
		// A fresh answer is matched against the welcome's revision; a list from the
		// disk cache or the settings, or kept because the answer had no gateways, is
		// not known to match any revision. prev keeps what was known about it.
		a.bootSynced = false
	}
	return b, freshMin
}

// startFollowing makes l the current session at its welcome and starts its
// follower. It runs on the session's read goroutine and does not block.
func (a *agent) startFollowing(l *live, rev string) {
	a.regMu.Lock()
	a.cur = l
	// A migration paused the manager before the previous session ended: this
	// session takes tasks again. A no-op when not paused; a manager drained for
	// a restart stays closed.
	a.mgr.Resume()
	a.regMu.Unlock()
	a.spawn(func() { a.follow(l) })
	a.spawn(func() { a.probeLoop(l) }) // probe.go: every listed gateway, on the agent's schedule
	a.welcomeRev(rev)
}

// stopFollowing forgets l once its session has ended.
func (a *agent) stopFollowing(l *live) {
	a.regMu.Lock()
	defer a.regMu.Unlock()
	if a.cur == l {
		a.cur = nil
	}
}

// welcomeRev applies the gateways_rev of a welcome. An empty revision means the
// center sent no information and changes nothing.
//
// When nothing was acted on yet and this round's list came from the center,
// the list is taken to be of this revision. That accepts a race: a change of
// the list between the bootstrap request and the welcome is only noticed by the
// periodic refresh, because bootstrap itself carries no revision. Otherwise the
// list is refreshed when the revision differs from the one last acted on, or
// when the list in use is not known to be of that revision (it came from the
// disk cache).
func (a *agent) welcomeRev(rev string) {
	if rev == "" {
		return
	}
	a.regMu.Lock()
	a.lastRev = rev
	known := a.knownRev
	if known == "" && a.bootFresh || rev == known && (a.bootFresh || a.bootSynced) {
		a.knownRev, a.bootSynced = rev, true
		a.regMu.Unlock()
		return
	}
	a.regMu.Unlock()
	if known != "" && rev != known {
		a.log.Info("gateway list changed", "rev", rev, "known", known)
	} else {
		a.log.Info("checking the gateway list: the list in use may be out of date", "rev", rev)
	}
	a.requestRefresh(true)
}

// configRev applies the gateways_rev of a config frame: a non-empty revision
// other than the one last acted on refreshes the list. It runs on the session's
// read goroutine and does not block.
func (a *agent) configRev(rev string) {
	if rev == "" {
		return
	}
	a.regMu.Lock()
	a.lastRev = rev
	known := a.knownRev
	a.regMu.Unlock()
	if rev != known {
		a.log.Info("gateway list changed", "rev", rev, "known", known)
		a.requestRefresh(true)
	}
}

// requestRefresh refreshes the gateway list in the background; byRev says a
// new revision asked for it (the periodic refresh passes false). At most one
// refresh runs at a time: a request while one runs, or while it waits to retry,
// makes it run once more at once. It does not block.
func (a *agent) requestRefresh(byRev bool) {
	a.regMu.Lock()
	if a.refreshing {
		a.refreshAgain = true
		a.againByRev = a.againByRev || byRev
		// Sent under regMu together with refreshAgain, and drained under regMu
		// when refreshAgain is consumed: a kick is never stale.
		select {
		case a.refreshKick <- struct{}{}:
		default:
		}
		a.regMu.Unlock()
		return
	}
	a.refreshing = true
	a.regMu.Unlock()
	if !a.spawn(func() { a.refreshLoop(byRev) }) {
		a.regMu.Lock()
		a.refreshing = false
		a.regMu.Unlock()
	}
}

// refreshLoop runs refreshes until nothing more is asked for.
//
// A refresh asked for by a new revision first waits a random part of
// revFetchSpread, and when it cannot fetch the list it is tried once more
// after a random delay within MigrateMaxDelay; a new request supersedes that
// wait. Requests that arrive before a fetch starts are covered by that fetch;
// a request during a fetch makes the loop run once more.
func (a *agent) refreshLoop(byRev bool) {
	retry := false // this run is the one retry of a failed revision-triggered refresh
	for {
		if byRev && !retry && !a.waitAwake(a.ctx, time.Duration(a.rand()*float64(a.revFetchSpread()))) {
			a.endRefreshing()
			return
		}
		a.regMu.Lock()
		byRev = byRev || a.againByRev
		a.refreshAgain, a.againByRev = false, false
		select {
		case <-a.refreshKick:
		default:
		}
		l, rev := a.cur, a.lastRev
		a.regMu.Unlock()
		ok := a.refresh(l, rev, byRev)

		retryIn := time.Duration(-1)
		if !ok && byRev && !retry {
			retryIn = time.Duration(a.rand() * float64(a.c.MigrateMaxDelay))
		}
		a.regMu.Lock()
		again, againByRev := a.refreshAgain, a.againByRev
		if a.ctx.Err() != nil || !again && retryIn < 0 {
			a.refreshing, a.refreshAgain, a.againByRev = false, false, false
			a.regMu.Unlock()
			return
		}
		a.regMu.Unlock()
		// A revision that is still not acted on keeps the next run revision-triggered.
		byRev, retry = retryIn >= 0 || againByRev, false
		if again {
			continue
		}
		a.log.Info("retrying the gateway list refresh", "in", retryIn.Round(time.Millisecond))
		passed, stop := a.after(a.ctx, retryIn)
		select {
		case <-passed:
			retry = true
		case <-a.refreshKick: // a new request supersedes the retry
		case <-a.ctx.Done():
		}
		stop()
		if a.ctx.Err() != nil {
			a.endRefreshing()
			return
		}
	}
}

func (a *agent) endRefreshing() {
	a.regMu.Lock()
	defer a.regMu.Unlock()
	a.refreshing, a.refreshAgain, a.againByRev = false, false, false
}

// sleep waits d, or until the agent's context ends; it reports whether the
// context is still alive.
func (a *agent) sleep(d time.Duration) bool {
	if d > 0 {
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-t.C:
		case <-a.ctx.Done():
		}
	}
	return a.ctx.Err() == nil
}

// refresh fetches bootstrap for the session l (nil between sessions) and the
// revision rev, makes the list the one of the next reconnect and hands the
// decision for l to its follower, with whether a new revision asked for it
// (byRev). It reports whether the list was fetched; a failed fetch changes
// nothing.
func (a *agent) refresh(l *live, rev string, byRev bool) bool {
	defer l.refreshDone()
	// The frame that asked for it wakes a phone for a moment only.
	defer awake.Hold(a.c.Awake, roundAwake)()
	b, err := a.fetchBootstrap(a.ctx) // caches a list with gateways, like the connect loop
	if err != nil {
		if a.ctx.Err() == nil {
			a.log.Warn("cannot refresh the gateway list, keeping the current one", "err", err)
		}
		return false
	}
	// Upgrades come from the connect loop's bootstrap and from the gateway's
	// push after welcome, not from a refresh.
	b.Upgrade = nil
	a.regMu.Lock()
	if rev != "" {
		a.knownRev = rev
	}
	if len(b.Gateways) > 0 {
		a.boot, a.bootSynced = b, true
		a.bootGen++
	} else {
		// An empty list does not replace the agent's list (nor the disk cache):
		// a reconnect without the center still finds the gateways. The list kept
		// is not the one of knownRev.
		a.bootSynced = false
	}
	a.regMu.Unlock()
	if l == nil || l.ctx.Err() != nil {
		return true
	}
	if len(b.Gateways) == 0 && !l.cand.Fallback {
		a.log.Warn("gateway list from the center is empty; staying", "gateway", l.cand.ID, "rev", rev)
	}
	why := "periodic"
	if byRev {
		why = "new gateway list"
	}
	r := a.look(l, b, why)
	a.regMu.Lock()
	defer a.regMu.Unlock()
	if a.cur != l || l.ctx.Err() != nil {
		return true // the session ended meanwhile; the reconnect ranks the new list anyway
	}
	select { // the newest decision replaces one the follower has not taken yet
	case <-l.plan:
	default:
	}
	// An empty answer is no new list: the agent keeps its old one, whose gateways
	// may be the disabled ones.
	l.plan <- plan{reason: r, newList: byRev && len(b.Gateways) > 0}
	return true
}

// look measures the gateways of b for the session l and decides (decide). It
// logs what it measured and the decision, "stay" included: afterwards nothing
// else tells why a node is on the gateway it is on.
func (a *agent) look(l *live, b proto.Bootstrap, why string) moveReason {
	defer awake.Hold(a.c.Awake, roundAwake)()
	var ranked []gwselect.Candidate
	r := decide(l.cand, b, func() []gwselect.Candidate {
		ranked = a.candidates(l.ctx, b)
		return ranked
	})
	if ranked != nil && l.ctx.Err() == nil {
		a.log.Info("gateways measured", "why", why, "gateway", l.cand.ID, "decision", r.String(), "rtt", rttList(ranked))
	}
	return r
}

// maxRTTList bounds the gateways named in one log line.
const maxRTTList = 16

// rttList writes a ranking for the log: the gateways' IDs and round trips in the
// ranking's order, "id/ip" for one reached by its address. No address and no
// error text, which would hold one: the log of a node is read by others too.
func rttList(ranked []gwselect.Candidate) string {
	var s []string
	for _, c := range ranked {
		if c.Fallback {
			continue
		}
		if len(s) == maxRTTList {
			s = append(s, "...")
			break
		}
		id := c.ID
		if c.Pin != "" {
			id += "/ip"
		}
		if c.Err != nil {
			s = append(s, id+"=none")
			continue
		}
		s = append(s, id+"="+c.RTT.Round(time.Millisecond).String())
	}
	return strings.Join(s, " ")
}

// list is the agent's current gateway list.
func (a *agent) list() proto.Bootstrap {
	a.regMu.Lock()
	defer a.regMu.Unlock()
	return a.boot
}

// follow runs for one session from its welcome until it ends: the periodic
// refresh, the second look at a new list and the scheduled migration. Every
// wait ends with it. A phone is woken for them.
func (a *agent) follow(l *live) {
	refreshC, stopRefresh := a.after(l.ctx, a.refreshPeriod())
	defer func() { stopRefresh() }()
	var stopMoveWait, stopAgainWait func() // nil: none is scheduled
	var moveC, againC <-chan struct{}
	var moveAt time.Time // by clock
	var moving moveReason
	mayLook := false // the last new list has its second look left
	stopMove := func() {
		if stopMoveWait != nil {
			stopMoveWait()
		}
		stopMoveWait, moveC = nil, nil
	}
	stopAgain := func() {
		if stopAgainWait != nil {
			stopAgainWait()
		}
		stopAgainWait, againC = nil, nil
	}
	defer stopMove()
	defer stopAgain()
	// act takes a decision: it schedules the move, or drops the scheduled one and
	// looks again later if the new list has its second look left.
	act := func(r moveReason) {
		stopAgain()
		if r == stay {
			if stopMoveWait != nil {
				stopMove()
				a.log.Info("scheduled migration cancelled: the new measurement gives no reason to move", "gateway", l.cand.ID)
			}
			if mayLook {
				mayLook = false
				againC, stopAgainWait = a.after(l.ctx, time.Duration((1+a.rand())*float64(a.c.LookAgain)))
			}
			return
		}
		in := time.Duration(a.rand() * float64(a.maxDelay(r)))
		at := a.clock().Add(in)
		if stopMoveWait != nil {
			if keepScheduled(moving, moveAt, r, at) {
				return
			}
			stopMove()
		}
		moveAt, moving = at, r
		moveC, stopMoveWait = a.after(l.ctx, in)
		a.log.Info("migration scheduled", "in", in.Round(time.Millisecond), "reason", r.String(),
			"gateway", l.cand.ID)
	}
	for {
		select {
		case <-l.ctx.Done():
			return
		case <-refreshC:
			a.log.Debug("periodic gateway list refresh")
			a.requestRefresh(false) // the wait begins anew when the refresh has finished
		case <-l.refreshed:
			stopRefresh()
			refreshC, stopRefresh = a.after(l.ctx, a.refreshPeriod())
		case p := <-l.plan:
			if p.newList {
				mayLook = true
			}
			act(p.reason)
		case <-againC:
			stopAgain()
			r := a.look(l, a.list(), "second look at the new gateway list")
			if l.ctx.Err() != nil {
				return
			}
			if len(l.plan) > 0 {
				continue // a refresh decided meanwhile, on a newer list
			}
			act(r)
		case <-moveC:
			if moving.measured() {
				r := a.look(l, a.list(), "right before the move")
				if l.ctx.Err() != nil {
					return
				}
				if len(l.plan) > 0 {
					stopMove()
					continue // a refresh decided meanwhile, on a newer list
				}
				if r == stay {
					act(stay) // drops the move
					continue
				}
				moving = r
			}
			a.migrate(l, moving)
			return
		}
	}
}

// after returns a channel that gets a value when d has passed, unless stop was called
// or ctx has ended before. A phone that sleeps is woken for it, for a moment.
func (a *agent) after(ctx context.Context, d time.Duration) (c <-chan struct{}, stop func()) {
	ctx, stop = context.WithCancel(ctx)
	passed := make(chan struct{}, 1)
	a.spawn(func() {
		if a.waitAwake(ctx, d) {
			passed <- struct{}{}
		}
	})
	return passed, stop
}

// capsLoop looks every CapsEvery whether the node can do other things than before
// (Config.Recheck: a route that came up after the start, another network) and
// tells the center: only a hello says it, so the session ends as for a move, its
// tasks finished first, and the node connects again at once. At most every
// capsHello: a network that changes its mind all the time is not worth a new
// session each time, and the executor refuses in the meantime what it cannot do.
func (a *agent) capsLoop(ctx context.Context) {
	t := time.NewTicker(a.c.CapsEvery)
	defer t.Stop()
	var told time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		list := a.c.Recheck(ctx)
		if ctx.Err() != nil {
			return
		}
		if !slices.Equal(list, *a.caps.Load()) {
			a.log.Info("what this node can do has changed", "caps", list)
			a.caps.Store(&list)
		}
		a.regMu.Lock()
		l := a.cur
		a.regMu.Unlock()
		if l == nil || slices.Equal(l.caps, helloCaps(list, a.c.Settings.AllowedKinds)) || !told.IsZero() && time.Since(told) < a.c.CapsHello {
			continue
		}
		told = time.Now()
		a.migrate(l, reasonCaps)
	}
}

// migrate moves the agent off l's gateway: the manager refuses new tasks
// (node_busy), the running ones finish and deliver their results (at most
// DrainTimeout), then the session ends with errMigrating and the connect loop
// connects again at once, to the fastest gateway of the new list. A session
// that ended meanwhile, or a restart under way, stops it.
func (a *agent) migrate(l *live, r moveReason) {
	if a.restarting.Load() {
		return
	}
	a.regMu.Lock()
	if a.cur != l || l.ctx.Err() != nil {
		a.regMu.Unlock()
		return
	}
	a.mgr.Pause()
	a.regMu.Unlock()
	a.log.Info("migrating to another gateway", "gateway", l.cand.ID, "reason", r.String(),
		"running_tasks", a.mgr.Running())
	wctx, cancel := context.WithTimeout(l.ctx, a.c.DrainTimeout)
	idle := a.mgr.WaitIdle(wctx)
	cancel()
	if l.ctx.Err() != nil || a.restarting.Load() {
		return
	}
	if !idle {
		a.log.Warn("tasks still running after the drain timeout; their results are sent after the reconnect")
	}
	l.cancel(errMigrating)
}
