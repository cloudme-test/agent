package agent

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"net"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"

	"go.cloud.me/test-agent/egress"
	"go.cloud.me/test-agent/runtime/awake"
	"go.cloud.me/test-agent/runtime/centerapi"
)

// The option to use a Mac's own line although a VPN is on (package egress). Without
// a line the agent stays offline, says why, and goes on as soon as there is one.

// errLineMoved ends what was made over a line that is another one now, or gone.
var errLineMoved = errors.New("agent: this computer's line has changed")

const (
	unavailable = "unavailable: "
	// noOtherExit: the comparison of the exits found one address for both ways. The
	// option then changes nothing.
	noOtherExit = "No other exit found (the VPN may be in the router)"

	// exitsEvery is how often the exits are compared.
	exitsEvery = time.Hour
	// blockedRetry bounds the waits while the line is blocked: when the block goes,
	// nothing about the line itself changes, and nobody tells. A look that found no
	// block counts as long.
	blockedRetry = time.Minute
	// foundCounts times as long counts a look that found a block (egress.Reach).
	foundCounts = 10
	// lineGrace is how long a new version is excused in all because the line cannot be
	// used (healthWatch). That is mostly the VPN's doing, and the version before would be
	// offline as well; but a version that has lost the way over the line itself looks the
	// same, and would never be taken back.
	lineGrace = 24 * time.Hour
)

// lineWatch is what the agent keeps about the line.
type lineWatch struct {
	mu         sync.Mutex
	out        string    // why the line could not be used last (egress.Reason), until a session has told the center
	wasOut     bool      // there was none since the health watch looked last
	answered   bool      // a gateway or the center has answered in this round
	blocked    bool      // the last look for a block found one, and nobody has answered since
	reachedAt  time.Time // when that was; zero: look again
	comparedAt time.Time // the last comparison of the exits
	compare    bool      // the line is new since then
}

// mayCompare reports whether the exits may be compared now, and takes the turn: at most
// once in Config.ExitsEvery, whatever the reason.
func (a *agent) mayCompare() bool {
	a.line.mu.Lock()
	defer a.line.mu.Unlock()
	if at := a.line.comparedAt; !at.IsZero() && time.Since(at) < a.c.ExitsEvery {
		return false
	}
	a.line.compare, a.line.comparedAt = false, time.Now()
	return true
}

// followLine keeps the line and what the status says of it up to date. A VPN that is
// switched on later changes nothing about the line, so the exits are compared again as
// time goes by.
func (a *agent) followLine(ctx context.Context) {
	a.spawn(func() {
		t := time.NewTicker(a.c.ExitsEvery / 6) // mayCompare decides; a tick just before the hour is over would leave out an hour
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if a.connected() && a.mayCompare() {
					a.compareExits()
				}
			}
		}
	})
	for {
		changed := egress.Changed()
		a.line.mu.Lock()
		a.line.compare, a.line.reachedAt, a.line.blocked = true, time.Time{}, false
		a.line.mu.Unlock()
		a.apiHTTP.CloseIdleConnections()
		a.showLine(egress.Ready())
		select {
		case <-ctx.Done():
			return
		case <-changed:
			a.log.Info("this computer's line has changed")
		}
	}
}

// showLine puts the line, or why it cannot be used, into the status.
func (a *agent) showLine(err error) {
	text := ""
	if err != nil {
		var none *egress.NoLineError
		if errors.As(err, &none) {
			err = none.Err
		}
		text = unavailable + err.Error()
		a.line.mu.Lock()
		a.line.out, a.line.wasOut = egress.Reason(err), true
		a.line.mu.Unlock()
	} else if l, err := egress.Current(); err == nil {
		text = l.Name
	}
	changed, back := false, false
	a.setStatus(func(s *Status) {
		if changed = s.RealLine != text; changed {
			back = strings.HasPrefix(s.RealLine, unavailable)
			s.RealLine, s.RealLineNote = text, ""
		}
	})
	if back { // it was out until now
		a.line.mu.Lock()
		a.line.wasOut = true
		a.line.mu.Unlock()
	}
	if changed {
		a.writeStatus()
		if err != nil {
			a.log.Warn("this computer's own line cannot be used; the node stays offline and does not go by the VPN", "err", err)
		} else {
			a.log.Info("using this computer's own line", "interface", text)
		}
	}
}

// waitLine returns when there is a line to use, true, or when ctx ends. With the
// option off there is nothing to wait for.
func (a *agent) waitLine(ctx context.Context) bool {
	for egress.On() {
		changed := egress.Changed()
		err := egress.Ready()
		if err == nil {
			break
		}
		a.showLine(err)
		a.setStatus(func(s *Status) { s.LastError = err.Error() })
		a.phase(PhaseNoLine)
		select {
		case <-ctx.Done():
			return false
		case <-changed:
		}
	}
	return ctx.Err() == nil
}

// round is the context of one round of the connect loop: it ends when the computer
// has slept, and when its line has changed.
func (a *agent) round(ctx context.Context) (context.Context, func()) {
	r, unwatch := awake.UntilSlept(ctx, a.c.Awake)
	changed := egress.Changed()
	if changed == nil {
		return r, unwatch
	}
	r, end := context.WithCancelCause(r)
	go func() {
		select {
		case <-r.Done():
		case <-changed:
			end(errLineMoved)
		}
	}()
	return r, func() { end(nil); unwatch() }
}

func lineMoved(round context.Context) bool { return context.Cause(round) == errLineMoved }

// cutOff reports whether a round has ended for either of its reasons.
func cutOff(round context.Context) bool { return awake.Slept(round) || lineMoved(round) }

// lineWasOut reports whether the line could not be used at some time since the last
// call, or cannot be now.
func (a *agent) lineWasOut() bool {
	out := egress.Ready() != nil
	a.line.mu.Lock()
	defer a.line.mu.Unlock()
	out = out || a.line.wasOut || a.line.blocked
	a.line.wasOut = false
	return out
}

// lineRound is called when a round of the connect loop begins.
func (a *agent) lineRound() {
	a.line.mu.Lock()
	a.line.answered = false
	a.line.mu.Unlock()
}

// lineAnswers notes that a gateway or the center has answered, whatever it said: there
// is no block, or no more.
func (a *agent) lineAnswers() {
	if !egress.On() {
		return
	}
	a.line.mu.Lock()
	was := a.line.blocked
	a.line.answered, a.line.blocked = true, false
	if was {
		a.line.reachedAt = time.Time{} // the next one is looked for at once
	}
	a.line.mu.Unlock()
	if was {
		a.showLine(egress.Ready())
	}
}

// centerSaid is called with the error of a request to the center. Any answer counts, an
// error page too.
func (a *agent) centerSaid(err error) {
	var refusal *centerapi.Error
	if err == nil || errors.As(err, &refusal) {
		a.lineAnswers()
	}
}

// registerWait is what a node without an ID does after a try to register that has
// failed: its phase, and how long it waits, d unless its line is blocked.
func (a *agent) registerWait(ctx context.Context, d time.Duration) (string, time.Duration) {
	if !egress.On() {
		return phaseRegistering, d
	}
	round, end := a.round(ctx) // what is seen of a line that has changed meanwhile says nothing
	defer end()
	if a.lineBlocked(round) {
		return PhaseNoLine, min(d, a.c.BlockedRetry)
	}
	return phaseRegistering, d
}

// lineBlocked looks, after a round in which nobody answered, whether something
// keeps the agent from its line: our own site is there by the VPN and not by the
// line.
func (a *agent) lineBlocked(ctx context.Context) bool {
	if !egress.On() {
		return false
	}
	a.line.mu.Lock()
	if a.line.answered { // the line works, and what was said counts, a long wait too
		a.line.mu.Unlock()
		return false
	}
	was := a.line.blocked
	keep := a.c.BlockedRetry // a block may have begun since the last look found none
	if was {
		keep = foundCounts * a.c.BlockedRetry
	}
	if at := a.line.reachedAt; !at.IsZero() && time.Since(at) < keep {
		defer a.line.mu.Unlock()
		return a.line.blocked
	}
	a.line.reachedAt = time.Now()
	a.line.mu.Unlock()
	blocked, err := a.c.Reach(ctx, centerAddress(a.c.Settings.CenterURL), a.c.TLS)
	if ctx.Err() != nil {
		return false
	}
	a.log.Debug("looked for a block of this computer's line", "blocked", blocked, "err", err)
	a.line.mu.Lock()
	a.line.blocked = blocked
	a.line.mu.Unlock()
	switch {
	case blocked:
		a.showLine(&egress.NoLineError{Err: egress.ErrBlocked})
	case was: // it has gone, and still nobody answers: that is not the line's any more
		a.showLine(egress.Ready())
	}
	return blocked
}

// lineWorks is called on welcome.
func (a *agent) lineWorks() {
	if !egress.On() {
		return
	}
	a.lineAnswers()
	a.line.mu.Lock()
	a.line.out = ""
	compare := a.line.compare
	a.line.mu.Unlock()
	a.showLine(egress.Ready())
	if compare && a.mayCompare() {
		a.spawn(a.compareExits)
	}
}

// lineOut is why the node was offline for want of a line before this session, for its
// hello; "" when it was not.
func (a *agent) lineOut() string {
	a.line.mu.Lock()
	defer a.line.mu.Unlock()
	return a.line.out
}

// compareExits looks whether the two ways out of this computer end at one address.
// They do when there is no VPN on it, and when the VPN is in the router, which the
// option cannot get past. A page of our own says where a request came from; the two
// addresses are compared here and go nowhere else. Without both answers nothing is
// known, and nothing changes.
//
// The page is that of the fallback gateway's host: the site itself may be served to
// some countries by a server that has no such page.
func (a *agent) compareExits() {
	line, usual, err := egress.Exits(a.ctx, exitPage(a.c.Settings.FallbackURL), a.c.TLS.Clone(), a.userAgent(), addressIn)
	if err != nil {
		a.log.Debug("the exits cannot be compared", "err", err)
		return
	}
	note := ""
	// Two IPv6 addresses of one computer are in one network.
	if line == usual || line.Is6() && usual.Is6() && netip.PrefixFrom(line, 64).Masked() == netip.PrefixFrom(usual, 64).Masked() {
		note = noOtherExit
		a.log.Info("no other exit found; the VPN may be in the router")
	} else {
		a.log.Info("this computer's own line has an exit of its own")
	}
	a.setStatus(func(s *Status) { s.RealLineNote = note })
	a.writeStatus()
}

// exitPage is the page on the host of a gateway's URL.
func exitPage(gateway string) string {
	u, err := url.Parse(gateway)
	if err != nil {
		return ""
	}
	return "https://" + u.Host + "/cdn-cgi/trace"
}

// addressIn finds the line "ip=<address>" of our site's page.
func addressIn(body []byte) (netip.Addr, bool) {
	for lines := bufio.NewScanner(bytes.NewReader(body)); lines.Scan(); {
		if v, ok := strings.CutPrefix(lines.Text(), "ip="); ok {
			a, err := netip.ParseAddr(strings.TrimSpace(v))
			return a, err == nil
		}
	}
	return netip.Addr{}, false
}

// centerAddress is the host and port of the center's URL.
func centerAddress(center string) string {
	u, err := url.Parse(center)
	if err != nil {
		return ""
	}
	port := u.Port()
	if port == "" {
		port = "443"
	}
	return net.JoinHostPort(u.Hostname(), port)
}
