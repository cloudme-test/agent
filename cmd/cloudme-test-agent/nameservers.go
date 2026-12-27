package main

import (
	"log/slog"
	"net"
	"net/netip"
	"net/url"

	"go.cloud.me/test-agent/egress"
	"go.cloud.me/test-agent/nameservers"
	"go.cloud.me/test-agent/probe"
	"go.cloud.me/test-agent/probe/dnsprobe"
)

// resolvConf is the file Go's resolver takes the name servers from.
const resolvConf = "/etc/resolv.conf"

// ownServers sets up how names are looked up, for the tests and for the program itself,
// before anything looks one up (package nameservers). The caller runs the Keeper.
//
//   - Linux, Docker, routers: the servers of /etc/resolv.conf, asked by the program. A DNS
//     test without a server of its own asks dnsprobe.SystemServers, which on a router are
//     the ones behind its forwarder.
//   - A phone: the servers of its network (androidServers).
//   - macOS: the system looks names up, as for every program of the Mac, and the Keeper
//     watches its servers, unless it asks them encrypted: the program could only ask
//     them in the clear. With the option to use the Mac's own line the program asks the
//     line's.
func ownServers(centerURL string, droid *androidRuntime, log *slog.Logger) *nameservers.Keeper {
	o := nameservers.Options{Name: checkName(centerURL), Log: log}
	system := nameservers.Seldom(func() []netip.AddrPort { return dnsprobe.PlainServers(o.Name) })
	switch {
	case droid != nil:
		return androidServers(droid, o)
	case egress.On():
		o.Lookups = system
		k := nameservers.New(o)
		egress.AskWith(k.Dial)
		return k
	case onMac:
		o.Lookups, o.System = system, probe.SystemLookups().LookupNetIP
		return nameservers.New(o)
	}
	o.Lookups, o.Tests = nameservers.FromFile(resolvConf), system
	k := nameservers.New(o)
	net.DefaultResolver.PreferGo, net.DefaultResolver.Dial = true, k.Dial
	return k
}

// checkName is the name the servers are asked for in the quiet checks: the center's, which
// the node looks up anyway; "" when it has none.
func checkName(centerURL string) string {
	u, err := url.Parse(centerURL)
	if err != nil || u.Hostname() == "" {
		return ""
	}
	if _, err := netip.ParseAddr(u.Hostname()); err == nil {
		return ""
	}
	return u.Hostname()
}
