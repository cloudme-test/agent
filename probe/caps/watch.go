package caps

import (
	"context"
	"slices"
	"time"

	"go.cloud.me/test-agent/proto"
)

// Watch keeps the list of what this host can do as its networks change: a
// router that started before its provider had given it IPv6, a machine that
// started during an outage, a phone that goes from one network to another. Not
// safe for concurrent use.
type Watch struct {
	o Options
	// NetID names the network the host is on, where the host can say it (a
	// phone); nil: only the routes tell.
	netID func() string

	list    []proto.Capability
	net     string        // the network list was detected on
	seen    look          // what the last Look found, when it differs from list
	retryAt time.Time     // when a missing dns_tcp is tried again
	retryIn time.Duration // how long after that one the next try is

	now    func() time.Time
	route  func(fam int) bool
	detect func(context.Context) []proto.Capability
}

// look is what a Look asks for; the zero value is none.
type look struct {
	v4, v6 bool
	net    string
}

// A missing dns_tcp is tried again after retryFirst, then ever more rarely, down
// to once in retryMost: during an outage every connect fails, and a network that
// filters port 53 is not to be knocked at all day.
const (
	retryFirst = time.Minute
	retryMost  = time.Hour
)

// NewWatch detects what the host can do now (Detect).
func NewWatch(ctx context.Context, o Options, netID func() string) *Watch {
	if netID == nil {
		netID = func() string { return "" }
	}
	o = o.withDefaults()
	w := &Watch{o: o, netID: netID, now: time.Now, detect: func(ctx context.Context) []proto.Capability { return Detect(ctx, o) }}
	w.route = func(fam int) bool {
		if fam == 4 {
			return hasRoute("udp4", o.RouteProbe4)
		}
		return hasRoute("udp6", o.RouteProbe6)
	}
	w.start(ctx)
	return w
}

func (w *Watch) start(ctx context.Context) {
	w.net, w.list = w.netID(), w.detect(ctx)
	w.retryIn = retryFirst
	w.retryAt = w.now().Add(w.retryIn)
}

// List is what the host can do, as found last.
func (w *Watch) List() []proto.Capability { return w.list }

// Look asks again and returns the list. It is cheap and sends nothing while
// nothing has changed: it asks the kernel for a route to the Internet over each
// family, and which network this is. Only when that differs from what the list
// was detected with, at two looks in a row (a change of networks takes a moment,
// with routes coming and going), is everything detected again. So it is, ever
// more rarely, while DNS over TCP does not work. A host without any route is
// offline; that says nothing of what it can do.
func (w *Watch) Look(ctx context.Context) []proto.Capability {
	l := look{v4: w.route(4), v6: w.route(6), net: w.netID()}
	if !l.v4 && !l.v6 {
		w.seen = look{}
		return w.list
	}
	moved := l != look{v4: slices.Contains(w.list, proto.CapIPv4), v6: slices.Contains(w.list, proto.CapIPv6), net: w.net}
	switch {
	case moved && l != w.seen:
		w.seen = l
		return w.list
	case moved:
		w.retryIn = retryFirst
	case !slices.Contains(w.list, proto.CapDNSTCP) && !w.now().Before(w.retryAt):
		w.retryIn = min(2*w.retryIn, retryMost)
	default:
		w.seen = look{}
		return w.list
	}
	list := w.detect(ctx)
	if ctx.Err() != nil {
		return w.list // cut short
	}
	w.list, w.net, w.seen, w.retryAt = list, l.net, look{}, w.now().Add(w.retryIn)
	return w.list
}
