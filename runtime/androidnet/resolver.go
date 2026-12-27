//go:build cmt_android

package androidnet

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"syscall"
	"time"
)

// PublicFallback are the resolvers of the agent's own control plane (the
// center, the gateways, upgrade downloads) when the phone's default network
// names none, cannot be read, or every resolver it names failed lately: never
// used for a measurement.
var PublicFallback = []netip.AddrPort{
	netip.MustParseAddrPort("223.5.5.5:53"),
	netip.MustParseAddrPort("1.1.1.1:53"),
}

// ErrNoResolver: the default network names no resolver (or is unknown).
var ErrNoResolver = errors.New("androidnet: the default network has no DNS server")

// failedFor is how long a resolver of the network that failed one of the
// agent's own lookups is passed over; a change of network forgets every
// failure at once.
const failedFor = 2 * time.Minute

// SystemDNS returns the node's system resolver on a phone (dnsprobe's
// Env.SystemDNS), the one address the probe guard lets a DNS task reach
// without a check, on port 53: the first of the default network's routable
// resolvers (Network.Routable) that has not failed lately, else the first of
// them. Nothing else is ever returned: no fallback, and never the private DNS
// server, whatever the phone's private DNS mode.
func (m *Monitor) SystemDNS() (netip.AddrPort, error) {
	list := m.usable()
	if len(list) == 0 {
		return netip.AddrPort{}, ErrNoResolver
	}
	now := m.o.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, a := range list {
		if !m.failingLocked(a, now) {
			return netip.AddrPortFrom(a, 53), nil
		}
	}
	return netip.AddrPortFrom(list[0], 53), nil
}

// usable returns the default network's routable resolvers (nil when there is
// no network or it names none).
func (m *Monitor) usable() []netip.Addr {
	if n, ok := m.Current(); ok {
		return n.Routable
	}
	return nil
}

func (m *Monitor) failingLocked(a netip.Addr, now time.Time) bool {
	t, ok := m.failed[a]
	return ok && now.Sub(t) < failedFor
}

func (m *Monitor) noteFailed(a netip.Addr) {
	now := m.o.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.ok || !containsAddr(m.cur.Routable, a) {
		return // the network changed meanwhile
	}
	if m.failed == nil {
		m.failed = make(map[netip.Addr]time.Time)
	}
	m.failed[a] = now
	m.stats.ResolverFailures++
}

func (m *Monitor) noteAnswered(a netip.Addr) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.failed, a)
}

func containsAddr(list []netip.Addr, a netip.Addr) bool {
	for _, b := range list {
		if b == a {
			return true
		}
	}
	return false
}

// order returns list from index start on, wrapping around, and splits it into
// the resolvers that have not failed lately and those that have.
func (m *Monitor) order(list []netip.Addr, start int) (good, failing []netip.Addr) {
	now := m.o.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	for k := range list {
		a := list[(start+k)%len(list)]
		if m.failingLocked(a, now) {
			failing = append(failing, a)
		} else {
			good = append(good, a)
		}
	}
	return good, failing
}

// fallbackLogEvery spaces the warnings about lookups sent to the fallback.
const fallbackLogEvery = 10 * time.Minute

// Resolver returns a pure-Go resolver whose queries go to the default
// network's routable resolvers (Network.Routable), as they are at each query
// (a phone moves between networks). With fallback, a query goes there when
// the network names none or every one of its resolvers failed lately, with a
// warning at most every 10 minutes (counted in Stats.Fallbacks); a resolver
// without fallback (a measurement's) never leaves the network's resolvers.
//
// How the queries are steered: Go reads /etc/resolv.conf, which Android does
// not have, and then asks 127.0.0.1:53 and [::1]:53. Dial takes the first for
// the network's first resolver and the second for its second (its first again
// when it has one); any other address (a resolv.conf some ROM ships) for the
// first. When that resolver cannot be dialed (a family the network has no
// route for, say), Dial goes on with the next one, around the whole list; so
// it does past a resolver that failed lately, until it has none left: then the
// fallback, if there is one, else those that failed too. Only the lookups of a
// resolver with fallback, the agent's own (names of the center, its gateways
// and upgrades), mark a resolver as failed (a connection refused or not made,
// a timeout, an answer SERVFAIL or REFUSED) or as answering again; a
// measurement's lookups, which may fail for their names' sake, mark nothing.
// Like the resolvers of /etc/resolv.conf on Linux, these connections do not go
// through the probe guard: where they go is the phone's configuration, never a
// task's. Probe targets are still resolved through netguard.Resolve, which
// checks every answer. A query that times out makes the Monitor refresh
// (Invalidate).
func (m *Monitor) Resolver(fallback []netip.AddrPort) *net.Resolver {
	r := &net.Resolver{PreferGo: true}
	m.SteerResolver(r, fallback)
	return r
}

// SteerResolver sets r's Dial as Resolver does (and PreferGo): for
// net.DefaultResolver, which the standard library's clients use.
func (m *Monitor) SteerResolver(r *net.Resolver, fallback []netip.AddrPort) {
	dial := m.dialForTest
	if dial == nil {
		var d net.Dialer
		dial = d.DialContext
	}
	own := len(fallback) > 0 // the agent's own lookups: they keep the record of failures
	r.PreferGo = true
	r.Dial = func(ctx context.Context, network, address string) (net.Conn, error) {
		list := m.usable()
		start := 0
		if address == "[::1]:53" && len(list) > 1 {
			start = 1
		}
		good, failing := m.order(list, start)
		var lastErr error
		try := func(a netip.Addr) net.Conn {
			c, err := dial(ctx, network, netip.AddrPortFrom(a, 53).String())
			if err != nil {
				lastErr = err
				if own && ctx.Err() == nil {
					m.noteFailed(a)
				}
				return nil
			}
			return m.watch(c, a, own)
		}
		for _, a := range good {
			if c := try(a); c != nil {
				return c, nil
			}
			if ctx.Err() != nil {
				return nil, lastErr
			}
		}
		if own {
			m.noteFallback(len(list) > 0)
			i := 0
			if address == "[::1]:53" {
				i = 1 % len(fallback)
			}
			for k := range fallback {
				c, err := dial(ctx, network, fallback[(i+k)%len(fallback)].String())
				if err == nil {
					return m.watch(c, netip.Addr{}, false), nil
				}
				lastErr = err
				if ctx.Err() != nil {
					break
				}
			}
			return nil, lastErr
		}
		for _, a := range failing {
			if c := try(a); c != nil {
				return c, nil
			}
			if ctx.Err() != nil {
				break
			}
		}
		if lastErr == nil {
			lastErr = &net.OpError{Op: "dial", Net: network, Err: ErrNoResolver}
		}
		return nil, lastErr
	}
}

// Servers returns the default network's routable resolvers, for package nameservers.
func (m *Monitor) Servers() (out []netip.AddrPort) {
	for _, a := range m.usable() {
		out = append(out, netip.AddrPortFrom(a, 53))
	}
	return out
}

// SteerOwn makes r, which the agent's own lookups use, ask the network's resolvers with
// dial (package nameservers) as long as one of them has not failed lately, and else go on
// as SteerResolver does with the public fallback.
func (m *Monitor) SteerOwn(r *net.Resolver, dial func(ctx context.Context, network, address string) (net.Conn, error)) {
	m.SteerResolver(r, PublicFallback)
	alone := r.Dial
	r.Dial = func(ctx context.Context, network, address string) (net.Conn, error) {
		if good, _ := m.order(m.usable(), 0); len(good) > 0 {
			return dial(ctx, network, address)
		}
		return alone(ctx, network, address)
	}
}

// Heard records how a resolver did in a lookup of the agent's own.
func (m *Monitor) Heard(server netip.AddrPort, ok bool) {
	if ok {
		m.noteAnswered(server.Addr())
		return
	}
	m.noteFailed(server.Addr())
	m.Invalidate()
}

// noteFallback counts a lookup sent to the fallback and warns at most every
// fallbackLogEvery: failed says the network names resolvers, which all
// failed lately, rather than none.
func (m *Monitor) noteFallback(failed bool) {
	m.mu.Lock()
	m.stats.Fallbacks++
	n := m.stats.Fallbacks
	now := m.o.Now()
	warn := m.fallLog.IsZero() || now.Sub(m.fallLog) >= fallbackLogEvery
	if warn {
		m.fallLog = now
	}
	m.mu.Unlock()
	if !warn {
		return
	}
	if failed {
		m.o.Log.Warn("the DNS servers of the phone's network do not answer: the agent's own lookups use the public fallback",
			"servers", PublicFallback, "fallback_lookups", n)
		return
	}
	m.o.Log.Warn("the phone's network names no DNS server: the agent's own lookups use the public fallback",
		"servers", PublicFallback, "fallback_lookups", n)
}

// watch wraps a connection to resolver a (the zero Addr for a fallback one;
// own: the agent's own lookup, see Resolver), keeping its type: Go frames a
// query by the connection's type, a PacketConn gets UDP datagrams, anything
// else TCP's length prefix.
func (m *Monitor) watch(c net.Conn, a netip.Addr, own bool) net.Conn {
	w := watchedConn{Conn: c, m: m, a: a, own: own && a.IsValid()}
	if pc, ok := c.(net.PacketConn); ok {
		w.udp = true
		return &watchedPacketConn{watchedConn: w, pc: pc}
	}
	return &w
}

// watchedConn asks the Monitor for a refresh when a query times out, and
// records how a lookup of the agent's own went (see Resolver).
type watchedConn struct {
	net.Conn
	m   *Monitor
	a   netip.Addr
	own bool
	udp bool
}

func (c *watchedConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	c.after(b[:n], err)
	return n, err
}

// after looks at what a read returned.
func (c *watchedConn) after(b []byte, err error) {
	var ne net.Error
	timeout := err != nil && errors.As(err, &ne) && ne.Timeout()
	if timeout {
		c.m.Invalidate()
	}
	if !c.own {
		return
	}
	switch {
	case timeout || errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ENETUNREACH) ||
		errors.Is(err, syscall.EHOSTUNREACH):
		c.m.noteFailed(c.a)
	case err != nil:
		// Closed, or cut short: says nothing about the resolver.
	case c.udp && failedAnswer(b):
		c.m.noteFailed(c.a)
	case !c.udp || len(b) >= 4:
		c.m.noteAnswered(c.a)
	}
}

// failedAnswer: b is a DNS response (a UDP datagram) whose response code is
// SERVFAIL (2) or REFUSED (5).
func failedAnswer(b []byte) bool {
	if len(b) < 4 || b[2]&0x80 == 0 {
		return false
	}
	rc := b[3] & 0x0f
	return rc == 2 || rc == 5
}

// watchedPacketConn is watchedConn for a UDP connection: still a
// net.PacketConn.
type watchedPacketConn struct {
	watchedConn
	pc net.PacketConn
}

func (c *watchedPacketConn) ReadFrom(b []byte) (int, net.Addr, error) {
	n, a, err := c.pc.ReadFrom(b)
	c.after(b[:n], err)
	return n, a, err
}

func (c *watchedPacketConn) WriteTo(b []byte, a net.Addr) (int, error) { return c.pc.WriteTo(b, a) }
