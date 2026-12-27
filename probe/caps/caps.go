// Package caps detects which proto.Capability values this host supports.
// Which capabilities a task needs is proto.RequiredCapabilities (shared with
// the center's scheduler).
package caps

import (
	"context"
	"net"
	"net/netip"
	"slices"
	"time"

	"go.cloud.me/test-agent/egress"
	"go.cloud.me/test-agent/probe/icmpx"
	"go.cloud.me/test-agent/proto"
)

// HTTP3 reports whether this binary was built with the http3 tag. It is the
// one HTTP/3 build switch of the agent: default builds and router builds
// (openwrt, merlin) have no tag and no quic-go; server builds (linux, docker)
// use -tags http3. The runtime reads this value instead of keeping its own.
var HTTP3 = http3Built

// Options tunes Detect; the zero value is what the agent uses.
type Options struct {
	// RouteProbe4/RouteProbe6 are the addresses used to ask the kernel for a
	// route (a UDP "connect" sends no packet). Zero = a.root-servers.net.
	RouteProbe4, RouteProbe6 netip.AddrPort
	// DNSTCPProbe is tried with a TCP connect to decide dns_tcp. Empty = the
	// first two root servers of each available family.
	DNSTCPProbe []netip.AddrPort
	// DNSTCPTimeout bounds each TCP connect attempt; 0 = 3 s.
	DNSTCPTimeout time.Duration
	// NoAPI leaves the API check out, on a node that must refuse it.
	NoAPI bool
}

var (
	rootA4 = netip.MustParseAddrPort("198.41.0.4:53")
	rootB4 = netip.MustParseAddrPort("170.247.170.2:53")
	rootA6 = netip.MustParseAddrPort("[2001:503:ba3e::2:30]:53")
	rootB6 = netip.MustParseAddrPort("[2801:1b8:10::b]:53")
)

func (o Options) withDefaults() Options {
	if !o.RouteProbe4.IsValid() {
		o.RouteProbe4 = rootA4
	}
	if !o.RouteProbe6.IsValid() {
		o.RouteProbe6 = rootA6
	}
	if o.DNSTCPTimeout <= 0 {
		o.DNSTCPTimeout = 3 * time.Second
	}
	return o
}

// Detect returns the capabilities of this host now, sorted, never nil; Watch
// follows them. Only the
// dns_tcp check sends packets (a TCP handshake to a root server on port 53);
// it tries the probes in turn until one connects, each for at most
// DNSTCPTimeout, so with the default two root servers per family Detect can
// take up to 12 s on a dual-stack host with port 53 filtered (6 s with one
// family), 4 × DNSTCPTimeout in all, not just one timeout. Cancelling ctx
// shortens it.
func Detect(ctx context.Context, o Options) []proto.Capability {
	o = o.withDefaults()
	// The encrypted DNS probes and the TLS inspection need nothing of the
	// host: the capabilities say that this agent has them (the version gate
	// of KindDoH, KindDoT and KindTLS). dns_synthetic likewise says how this
	// agent reports a synthetic system resolver answer: the gate of a full
	// recursion DNS task on the system resolver.
	out := []proto.Capability{proto.CapDoH, proto.CapDoT, proto.CapDNSSynthetic, proto.CapTLS}
	v4 := hasRoute("udp4", o.RouteProbe4)
	v6 := hasRoute("udp6", o.RouteProbe6)
	if v4 {
		out = append(out, proto.CapIPv4)
		if canICMP(4) {
			out = append(out, proto.CapICMP4)
		}
	}
	if v6 {
		out = append(out, proto.CapIPv6)
		if canICMP(6) {
			out = append(out, proto.CapICMP6)
		}
	}
	if c, err := icmpx.ListenRaw(4); err == nil {
		c.Close()
		out = append(out, proto.CapRawSocket)
	}
	if HTTP3 {
		// The DoQ probe needs quic-go too: the same builds have it, and like
		// doh and dot the capability only says so.
		out = append(out, proto.CapHTTP3, proto.CapDoQ)
		// The API check is in the same builds, the server builds: router builds
		// leave it out to stay small.
		if !o.NoAPI {
			out = append(out, proto.CapAPI)
		}
	}
	probes := o.DNSTCPProbe
	if len(probes) == 0 {
		if v4 {
			probes = append(probes, rootA4, rootB4)
		}
		if v6 {
			probes = append(probes, rootA6, rootB6)
		}
	}
	for _, ap := range probes {
		cctx, cancel := context.WithTimeout(ctx, o.DNSTCPTimeout)
		c, err := egress.Dialer(nil).DialContext(cctx, "tcp", ap.String())
		cancel()
		if err == nil {
			c.Close()
			out = append(out, proto.CapDNSTCP)
			break
		}
	}
	slices.Sort(out)
	return out
}

// hasRoute reports whether the kernel has a route to ap from a usable source
// address. Connecting a UDP socket sends nothing.
func hasRoute(network string, ap netip.AddrPort) bool {
	c, err := egress.Dialer(nil).Dial(network, ap.String())
	if err != nil {
		return false
	}
	defer c.Close()
	la, ok := c.LocalAddr().(*net.UDPAddr)
	if !ok {
		return false
	}
	ip, ok := netip.AddrFromSlice(la.IP)
	if !ok {
		return false
	}
	ip = ip.Unmap()
	// Private IPv4 sources are normal behind NAT; an IPv6 host with only a
	// ULA source has no IPv6 Internet access.
	return ip.IsGlobalUnicast() && !(ip.Is6() && ip.IsPrivate())
}

func canICMP(fam int) bool {
	c, err := icmpx.Listen(fam, true)
	if err != nil {
		return false
	}
	c.Close()
	return true
}
