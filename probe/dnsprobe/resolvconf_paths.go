//go:build !darwin

package dnsprobe

import "net/netip"

// ResolvConfPaths are read in order by SystemResolver. On OpenWrt the first
// two hold the ISP's resolvers (the /etc/resolv.conf there points at the local
// dnsmasq); on Asuswrt-Merlin /tmp/resolv.dnsmasq does. A file under /tmp is
// believed only if root owns it and nobody else can write it (see
// readResolvFile): on a server /tmp is world-writable, and the system
// resolver is the one address the guard exempts.
var ResolvConfPaths = []string{
	"/tmp/resolv.conf.d/resolv.conf.auto",
	"/tmp/resolv.conf.auto",
	"/tmp/resolv.dnsmasq",
	"/etc/resolv.conf",
}

// configured: the files are all there is.
func configured(string) (list []netip.AddrPort, known bool, err error) { return nil, false, nil }

// PlainServers returns SystemServers.
func PlainServers(string) []netip.AddrPort {
	list, _ := SystemServers()
	return list
}
