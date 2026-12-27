package netguard

import (
	"fmt"
	"net"
	"net/netip"
)

// SystemLocalNets lists every address of every interface that is up, its
// directly connected network, the on-link IPv4 and IPv6 routes, and the gateways of
// the routing table (systemRoutes: Linux and macOS). It fails when the routing
// table cannot be read, also on a system whose table it does not know.
func SystemLocalNets() (LocalNets, error) { return systemLocalNets(systemRoutes) }

// systemLocalNets is SystemLocalNets with the routes of routes.
func systemLocalNets(routes func() ([]netip.Addr, []netip.Prefix, error)) (LocalNets, error) {
	ifs, err := net.Interfaces()
	if err != nil {
		return LocalNets{}, fmt.Errorf("netguard: list interfaces: %w", err)
	}
	var ln LocalNets
	for _, ifc := range ifs {
		if ifc.Flags&net.FlagUp == 0 {
			continue
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			return LocalNets{}, fmt.Errorf("netguard: addresses of %s: %w", ifc.Name, err)
		}
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip, ok := netip.AddrFromSlice(ipn.IP)
			if !ok {
				continue
			}
			ip = ip.Unmap().WithZone("")
			p, err := networkOf(ip, ipn.Mask)
			if err != nil {
				return LocalNets{}, fmt.Errorf("netguard: %s: %w", ifc.Name, err)
			}
			ln.Prefixes = append(ln.Prefixes, p)
			ln.Addrs = append(ln.Addrs, ip)
		}
	}
	gws, onLink, err := routes()
	if err != nil {
		return LocalNets{}, err
	}
	ln.Gateways = gws
	ln.Prefixes = append(ln.Prefixes, onLink...)
	return ln, nil
}

// networkOf is the network of an interface's address ip. A mask that is missing or
// has a hole has no length: Size gives 0 for it, which would be the whole Internet.
func networkOf(ip netip.Addr, mask net.IPMask) (netip.Prefix, error) {
	ones, bits := mask.Size()
	if bits == 0 {
		return netip.Prefix{}, fmt.Errorf("the mask %q of an address is none", mask.String())
	}
	if ip.Is4() && ones > 32 {
		ones -= 96
	}
	return netip.PrefixFrom(ip, ones).Masked(), nil
}
