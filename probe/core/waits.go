package core

import (
	"context"
	"sync"
	"time"

	"go.cloud.me/test-agent/proto"
)

// Waits are how long a test waits at one step for the other side, inside the whole
// limit of the test. A path that drops packets without a word would else hold the test
// until that limit, and everybody who waits for its result with it.
//
// They are far beyond what a working path takes: a connection attempt and a ClientHello
// have gone out three times and more by then. A step without one, such as the wait for a
// response's header, has only the test's whole limit: a slow answer is what a test is
// there to find.
type Waits struct {
	Connect   time.Duration // for the TCP connection
	Answer    time.Duration // for the first byte of the server after the ClientHello
	Handshake time.Duration // for the TLS handshake, from the ClientHello on
	Body      time.Duration // for the next bytes of a body
}

// usualLimit is the whole limit of a test nobody has asked more time for.
const usualLimit = 12 * time.Second

// WaitsWithin are the waits of a test with the limit whole. All the time that somebody
// gives a test beyond the usual limit goes to every step as well: who asks for 30 s wants
// a slow answer rather than none. With a limit that is shorter than a wait the test ends
// at the limit.
func WaitsWithin(whole time.Duration) Waits {
	more := max(whole-usualLimit, 0)
	return Waits{Connect: 5*time.Second + more, Answer: 6*time.Second + more, Handshake: 10*time.Second + more, Body: 8*time.Second + more}
}

// WaitsOf are the waits of a test that ends with ctx.
func WaitsOf(ctx context.Context) Waits {
	end, ok := ctx.Deadline()
	if !ok {
		return WaitsWithin(usualLimit)
	}
	return WaitsWithin(time.Until(end).Round(100 * time.Millisecond))
}

// TimedOut is the failure of a test that waited for d at a step: a timeout, as the end of
// the test's whole limit is one, with the reason of the step.
func TimedOut(why proto.FailReason, what string, d time.Duration) *Failure {
	return Failf(proto.StatusTimeout, proto.CodeTimeout, "%s within %v", what, d).Because(why)
}

// Pace ends a test at a step that takes too long. It waits for one step at a time.
type Pace struct {
	end context.CancelCauseFunc

	mu    sync.Mutex
	timer *time.Timer // nil: none runs
	until time.Time
	over  *Failure // of the step that is waited for; nil: none is
}

// NewPace returns a Pace that calls end, with the *Failure of the step, when one takes
// too long.
func NewPace(end context.CancelCauseFunc) *Pace { return &Pace{end: end} }

// Wait gives the step that begins now the time d, in place of the one before. If neither
// Wait nor Done is called until then, the test ends with over.
func (p *Pace) Wait(d time.Duration, over *Failure) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.until, p.over = time.Now().Add(d), over
	if p.timer != nil {
		p.timer.Stop() // one that has run down already looks, and finds the new step
	}
	p.timer = time.AfterFunc(d, p.look)
}

// Done says that the step is over and nothing is waited for.
func (p *Pace) Done() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.over = nil
	if p.timer != nil {
		p.timer.Stop()
		p.timer = nil
	}
}

// look runs when a timer has run down.
func (p *Pace) look() {
	p.mu.Lock()
	over := p.over
	if over == nil || time.Now().Before(p.until) { // the step has ended meanwhile
		p.mu.Unlock()
		return
	}
	p.over = nil
	p.mu.Unlock()
	p.end(over)
}

// GaveUp is the failure of the step that took too long, when that ended ctx; else nil.
func GaveUp(ctx context.Context) *Failure {
	f, _ := context.Cause(ctx).(*Failure)
	return f
}
