//go:build darwin

package netguard

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math/bits"
	"net"
	"net/netip"
	"syscall"

	"golang.org/x/net/route"

	"go.cloud.me/test-agent/egress"
)

// movesAbout: a Mac may be in another network than a while ago, and may have
// slept in between (LocalCache).
const movesAbout = true

func systemRoutes() ([]netip.Addr, []netip.Prefix, error) {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil, nil, fmt.Errorf("netguard: list interfaces: %w", err)
	}
	loop, tunnel := map[int]bool{}, map[int]bool{}
	for _, ifc := range ifs {
		loop[ifc.Index] = ifc.Flags&net.FlagLoopback != 0
		tunnel[ifc.Index] = ifc.Flags&net.FlagPointToPoint != 0
	}
	line := 0
	if l, err := egress.Current(); err == nil {
		line = l.Index
	}
	return ribRoutes(route.FetchRIB, func(index int) bool { return loop[index] }, pastTunnels(line, tunnel))
}

// pastTunnels tells the routes that say nothing about the node's own networks: with
// the option to use the Mac's own line (the interface with this index; 0: it is off)
// no test goes by a VPN's interface. A public address the VPN takes to itself is
// reached by the line then, as from any other house. What is not public stays
// blocked, and so do the addresses and networks of the interface itself
// (systemLocalNets).
func pastTunnels(line int, tunnel map[int]bool) func(index int, to netip.Prefix) bool {
	return func(index int, to netip.Prefix) bool {
		return line != 0 && index != line && tunnel[index] && Static(to.Addr()) == ""
	}
}

// SystemLocalNetsAllTables is SystemLocalNets: macOS has one table, which holds
// the routes of every interface (the scoped ones too).
func SystemLocalNetsAllTables() (LocalNets, error) { return SystemLocalNets() }

// ribRoutes reads the IPv4 and IPv6 routes with fetch (sysctl NET_RT_DUMP,
// which any account may read). A table that cannot be read, holds something
// that does not parse or is empty is an error: lo0 always has routes of both
// families, so an empty table was kept from the program, and the node must not
// take that for a machine without local networks.
func ribRoutes(fetch func(af int, typ route.RIBType, arg int) ([]byte, error), loopback func(index int) bool, past func(index int, to netip.Prefix) bool) ([]netip.Addr, []netip.Prefix, error) {
	var gws []netip.Addr
	var onLink []netip.Prefix
	for _, f := range []struct {
		name string
		af   int
	}{{"IPv4", syscall.AF_INET}, {"IPv6", syscall.AF_INET6}} {
		b, err := fetch(f.af, route.RIBTypeRoute, 0)
		if err != nil {
			return nil, nil, fmt.Errorf("netguard: read the %s routes: %w", f.name, err)
		}
		msgs, err := route.ParseRIB(route.RIBTypeRoute, b)
		if err != nil {
			return nil, nil, fmt.Errorf("netguard: parse the %s routes: %w", f.name, err)
		}
		g, o, n, err := parseRouteMessages(msgs, loopback, past)
		if err != nil {
			return nil, nil, fmt.Errorf("netguard: parse the %s routes: %w", f.name, err)
		}
		if n == 0 {
			return nil, nil, fmt.Errorf("netguard: the system gave no %s routes, not even those of the loopback interface", f.name)
		}
		for _, a := range g {
			gws = appendUnique(gws, a)
		}
		onLink = append(onLink, o...)
	}
	return gws, onLink, nil
}

// parseRouteMessages reads a route dump with the rules of ParseRouteV4 and
// ParseRouteV6: the gateway of every route with RTF_GATEWAY, and the on-link
// routes (up, no gateway, not reject, not on a loopback interface) of at least
// /16 for IPv4 and /32 for IPv6 (not multicast). n is the number of routes seen.
//
// A route the system cloned from another one for a single destination
// (RTF_WASCLONED) is no on-link network: the route it came from is in the table
// as well, and where that is a VPN's default route without a gateway (utun)
// every address the machine has talked to has such a host route. past are the ones
// to leave out besides (pastTunnels).
func parseRouteMessages(msgs []route.Message, loopback func(index int) bool, past func(index int, to netip.Prefix) bool) (gws []netip.Addr, onLink []netip.Prefix, n int, err error) {
	for _, m := range msgs {
		rm, ok := m.(*route.RouteMessage)
		if !ok {
			continue
		}
		n++
		if len(rm.Addrs) <= syscall.RTAX_NETMASK {
			return nil, nil, 0, errors.New("a route without a destination")
		}
		if rm.Flags&syscall.RTF_GATEWAY != 0 {
			if gw, ok := routeAddr(rm.Addrs[syscall.RTAX_GATEWAY]); ok {
				if !gw.IsUnspecified() {
					gws = appendUnique(gws, gw)
				}
				continue
			}
			// The gateway is an interface: attached to the machine, as without the flag.
		}
		if rm.Flags&syscall.RTF_UP == 0 || rm.Flags&(syscall.RTF_REJECT|syscall.RTF_BLACKHOLE|syscall.RTF_WASCLONED) != 0 || loopback(rm.Index) {
			continue
		}
		dst, ok := routeAddr(rm.Addrs[syscall.RTAX_DST])
		if !ok {
			return nil, nil, 0, errors.New("a route without a destination")
		}
		length, err := routeBits(rm, dst)
		if err != nil {
			return nil, nil, 0, err
		}
		p := netip.PrefixFrom(dst, length).Masked()
		if length < minOnLink(p) || dst.IsMulticast() || dst == netip.AddrFrom4([4]byte{255, 255, 255, 255}) {
			continue
		}
		if past(rm.Index, p) {
			continue
		}
		onLink = append(onLink, p)
	}
	return gws, onLink, n, nil
}

// routeAddr is the IP address in a, without a zone; ok is false when a is
// something else (an interface, nothing).
func routeAddr(a route.Addr) (ip netip.Addr, ok bool) {
	switch a := a.(type) {
	case *route.Inet4Addr:
		return netip.AddrFrom4(a.IP), true
	case *route.Inet6Addr:
		return netip.AddrFrom16(a.IP), true
	}
	return netip.Addr{}, false
}

// routeBits is the prefix length of the route rm to dst.
func routeBits(rm *route.RouteMessage, dst netip.Addr) (int, error) {
	if rm.Flags&syscall.RTF_HOST != 0 {
		return dst.BitLen(), nil
	}
	switch m := rm.Addrs[syscall.RTAX_NETMASK].(type) {
	case nil:
		if dst.IsUnspecified() {
			return 0, nil // a default route
		}
	case *route.Inet4Addr:
		v := binary.BigEndian.Uint32(m.IP[:])
		if n := bits.LeadingZeros32(^v); dst.Is4() && v<<n == 0 {
			return n, nil
		}
	case *route.Inet6Addr:
		n, _ := net.IPMask(m.IP[:]).Size()
		if dst.Is6() && (n > 0 || m.IP == [16]byte{}) {
			return n, nil
		}
	}
	return 0, fmt.Errorf("the route to %s has no usable mask", dst)
}
