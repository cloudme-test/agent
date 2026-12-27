package nameservers

import (
	"context"
	"math"
	"slices"
	"sync"
	"time"

	"github.com/miekg/dns"

	"go.cloud.me/test-agent/netguard"
)

// Values of Timing.Clock, which are proto's dns_clock.
const (
	// ClockAnswer: Waited is taken out of the lookup's time.
	ClockAnswer = "answer"
	// ClockUnsure: the time may hold waiting for the node's own servers that cannot
	// be told from the time the answer took. Nothing is taken out.
	ClockUnsure = "unsure"
	// ClockEarlier: no lookup; an earlier request of the same test had the address.
	ClockEarlier = "earlier"
)

// Timing says how much of a lookup's time was waiting for servers that did not
// answer.
type Timing struct {
	Waited time.Duration
	Clock  string // "" for a lookup that was answered at the first asking
}

// Into takes the waiting out of a result's times, in milliseconds, and fills the two
// fields that say so.
func (t Timing) Into(dnsMs, totalMs, waitMs *float64, clock *string) {
	waited := float64(t.Waited.Microseconds()) / 1000
	for _, ms := range []*float64{dnsMs, totalMs} {
		*ms = max(math.Round((*ms-waited)*1000)/1000, 0)
	}
	*waitMs, *clock = waited, t.Clock
}

type lookKey struct{}

// Watch returns a context for one lookup and its record.
func Watch(ctx context.Context) (context.Context, *Look) {
	l := newLook()
	return context.WithValue(ctx, lookKey{}, l), l
}

// Look is the record of one lookup: its questions (A and AAAA), and every asking.
type Look struct {
	mu         sync.Mutex
	k          *Keeper
	family     netguard.Family
	start, fin time.Time
	system     bool
	questions  map[uint16]*question
	news       chan struct{} // closed when a question has been answered
}

// question is one of a lookup's, over all the connections Go makes for it.
type question struct {
	typ      uint16
	start    time.Time
	end      time.Time // when Go had the answer, or the error that stands for it; zero: neither
	askings  []*asking
	winner   *asking
	had      time.Time // when its answer came; one that is cut short goes on over TCP, and end moves with it
	enough   bool      // the answer has an address
	failures int       // exchanges that ended with nothing but errors
	lastErr  []byte    // the last of these errors
	over     bool      // no more asking: its time is up
}

// asking is a question sent to one server once.
type asking struct {
	server   *server
	sent     time.Time
	answered time.Time // a usable answer came
	replied  time.Time // any answer came
	gone     bool      // an error, or nobody there: it is not waited for
	cut      bool      // its socket was closed here before an answer came: nobody knows whether one would have
	first    time.Time // sent again on the same port: when it was sent at first
}

func newLook() *Look { return &Look{questions: map[uint16]*question{}, news: make(chan struct{})} }

func (l *Look) begin(k *Keeper, ctx context.Context) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.k, l.family, l.start = k, netguard.WantedFamily(ctx), time.Now()
}

func (l *Look) end(system bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.fin, l.system = time.Now(), system
}

// question returns the record of the question typ. l.mu is held.
func (l *Look) question(typ uint16) *question {
	q := l.questions[typ]
	if q == nil {
		q = &question{typ: typ, start: time.Now()}
		l.questions[typ] = q
	}
	return q
}

// limit is until when the question may still be asked: its whole time, or less when
// the lookup does not need it any more. A router that drops every AAAA question would
// else hold a test of an IPv4 address for as long as Go goes on asking. l.mu is held.
func (l *Look) limit(q *question) time.Time {
	p := l.k.o.pace
	other := dns.TypeA
	if q.typ == dns.TypeA {
		other = dns.TypeAAAA
	}
	needed := dns.TypeA
	if l.family == 6 {
		needed = dns.TypeAAAA
	}
	whole := q.start.Add(p.whole)
	if o := l.questions[other]; o != nil && other == needed && o.enough {
		// A slow server has both answers at about the same time: this one's may be on its
		// way when the other one comes, however late that is.
		end := q.start.Add(p.spare)
		if soon := o.had.Add(p.behind); soon.After(end) {
			end = soon
		}
		if end.Before(whole) {
			return end
		}
	}
	return whole
}

// answered records that q has its answer. l.mu is held.
func (l *Look) answered(q *question, a *asking, enough bool) {
	q.winner, q.end, q.enough = a, time.Now(), enough
	q.had = q.end
	close(l.news)
	l.news = make(chan struct{})
}

// again reports whether the lookup had to ask more than once, or took that long.
func (l *Look) again() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.system {
		return l.fin.Sub(l.start) >= l.k.o.pace.rounds[1]
	}
	for _, q := range l.questions {
		for _, a := range q.askings {
			if a.sent.Sub(q.start) >= l.k.o.pace.rounds[1] {
				return true
			}
		}
	}
	return false
}

// Settle says what of the lookup's time was waiting, at the end of the test: the
// later it is asked, the more is known of the askings that were not answered first.
// It waits for a moment (pace.grace) when two answers may still come together.
func (l *Look) Settle() Timing {
	if l == nil {
		return Timing{}
	}
	l.mu.Lock()
	k := l.k
	l.mu.Unlock()
	if k == nil {
		return Timing{} // nothing was looked up
	}
	if l.system {
		if l.again() {
			return Timing{Clock: ClockUnsure}
		}
		return Timing{}
	}
	for d := l.soon(); d > 0; d = l.soon() {
		time.Sleep(d)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	wall := l.fin.Sub(l.start)
	var low, high time.Duration // the time the answers took, at least and at most
	const little = 5 * time.Millisecond
	answered, waited, open := false, false, false
	for _, q := range l.questions {
		if q.end.IsZero() {
			// Never answered. A server that is known to be silent made the node wait;
			// else it may be the name's own servers, which do not answer this one's
			// questions for one of the types.
			if slices.ContainsFunc(q.askings, func(a *asking) bool { return !a.gone && !l.k.isSilent(a.server) }) {
				open = true
			}
			waited = true
			continue
		}
		lo, hi := l.took(q)
		low, high, answered = max(low, lo), max(high, hi), true
		waited = waited || q.end.Sub(q.start)-lo >= little
	}
	switch {
	case !answered || !waited || wall-low < little: // a busy computer's own delay is no waiting
		return Timing{}
	case high-low >= little, open && wall-high >= little:
		return Timing{Clock: ClockUnsure}
	}
	return Timing{Waited: wall - high, Clock: ClockAnswer}
}

// soon is how long until every answer that came with another has been read.
func (l *Look) soon() (d time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, q := range l.questions {
		if q.winner == nil || len(q.askings) < 2 {
			continue
		}
		for _, a := range q.askings {
			d = max(d, l.k.o.pace.grace-time.Since(a.replied))
		}
	}
	return d
}

// took says how long the answer to q took, at least and at most.
//
// The answer is that of the asking it came for, unless an older asking was answered
// too: a server that needs 1.3 s for a name gives the answer to the question of 0 s
// and to that of 1 s at once, and was slow, not silent. An older asking without an
// answer was lost when its server has answered a later one, when it is older than the
// patience, or when the server is known to be silent. Else nobody can say. l.mu is held.
func (l *Look) took(q *question) (low, high time.Duration) {
	w := q.winner
	if w == nil {
		return q.end.Sub(q.start), q.end.Sub(q.start)
	}
	from, sure := w.sent, w.first.IsZero()
	for _, a := range q.askings {
		if a == w || !a.sent.Before(w.sent) || a.gone {
			continue
		}
		switch {
		case !a.answered.IsZero():
			if a.sent.Before(from) {
				from = a.sent
			}
			sure = sure && a.server == w.server
		case l.lost(q, a):
		default:
			sure = false
		}
	}
	whole := q.end.Sub(q.start)
	switch {
	case from.Equal(q.askings[0].sent):
		return whole, whole // answered at the first asking, however late a busy computer sent it
	case sure:
		return q.end.Sub(from), q.end.Sub(from)
	}
	return q.end.Sub(w.sent), whole
}

// lost reports whether the asking a of q has certainly got no answer. l.mu is held.
func (l *Look) lost(q *question, a *asking) bool {
	if a.gone || a.cut || !a.answered.IsZero() {
		return false
	}
	if time.Since(a.sent) >= l.k.o.pace.patience || l.k.isSilent(a.server) {
		return true
	}
	for _, b := range q.askings {
		if b.server == a.server && b.sent.After(a.sent) && !b.replied.IsZero() && time.Since(b.replied) >= l.k.o.pace.grace {
			return true
		}
	}
	return false
}

// losses returns the server of every asking that was lost for certain: it has answered
// a later one. A forwarder that was asked again on the same port does not say which.
func (l *Look) losses() (out []*server) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, q := range l.questions {
		for _, a := range q.askings {
			if a.gone || a.cut || !a.replied.IsZero() {
				continue
			}
			for _, b := range q.askings {
				if b.server == a.server && b.sent.After(a.sent) && b.first.IsZero() && !b.replied.IsZero() {
					out = append(out, a.server)
					break
				}
			}
		}
	}
	return out
}
