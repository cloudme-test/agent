package agent

import (
	"context"
	"net/http/httptrace"
	"net/netip"
	"net/url"
	"sync/atomic"
	"syscall"

	"go.cloud.me/test-agent/netguard"
)

// The center names the gateways, and the agent connects to them, some of the time
// only to measure how far they are. A center in strange hands could so name the
// addresses of the network the node is in and learn from the times what is there. So
// a gateway has a public address, or the agent does not connect. A center that is
// itself in a private network, as in a test or in a company's own installation, may
// have its gateways there.

// sawCenter notes where the center is: where the connection went over which it has
// just answered. ctx is what traceCenter gave for that request. The answer came with a
// certificate for the center's name; a connection alone says nothing, since a wrong DNS
// answer sends it anywhere.
func (a *agent) sawCenter(at *atomic.Pointer[netip.Addr]) {
	if ip := at.Load(); ip != nil {
		a.centerInside.Store(inside(*ip))
		a.centerSeen.Store(true)
	}
}

// traceCenter returns a context for a request to the center, and where its address
// will be.
func traceCenter(ctx context.Context) (context.Context, *atomic.Pointer[netip.Addr]) {
	at := new(atomic.Pointer[netip.Addr])
	return httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotConn: func(i httptrace.GotConnInfo) {
		if ap, err := netip.ParseAddrPort(i.Conn.RemoteAddr().String()); err == nil {
			ip := ap.Addr()
			at.Store(&ip)
		}
	}}), at
}

// inside reports whether an address is one no public server has. The fake addresses
// of a proxy's DNS stand for public ones.
func inside(addr netip.Addr) bool {
	addr = addr.Unmap().WithZone("")
	return !netguard.FakeIP(addr) && netguard.Static(addr) != ""
}

// centerIsInside reports whether the center is in a private network, by the address
// or the name it is configured with, else by where its last answer came from, which is
// kept with the gateway list.
func (a *agent) centerIsInside() bool {
	u, err := url.Parse(a.c.Settings.CenterURL)
	if err != nil {
		return false
	}
	if ip, err := netip.ParseAddr(u.Hostname()); err == nil {
		return inside(ip)
	}
	return netguard.LocalName(u.Hostname()) || a.centerInside.Load()
}

// gatewayControl refuses a connection to a gateway at an address that is not public.
func (a *agent) gatewayControl(_, address string, _ syscall.RawConn) error {
	ap, err := netip.ParseAddrPort(address)
	if err != nil {
		return &netguard.BlockedError{Host: address, Reason: netguard.ReasonInvalid}
	}
	if !inside(ap.Addr()) || a.centerIsInside() {
		return nil
	}
	return &netguard.BlockedError{Host: address, IP: ap.Addr(), Reason: netguard.Static(ap.Addr().Unmap().WithZone(""))}
}
