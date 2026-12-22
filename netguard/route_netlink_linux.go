//go:build linux && cmt_android

package netguard

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"syscall"

	"golang.org/x/sys/unix"
)

// SystemLocalNetsAllTables is SystemLocalNets with the routes of every
// routing table, read over netlink, instead of /proc/net/route's main table
// (v1.5, the android platform: Android keeps each network's routes in a table
// of its own, so the main table has no default gateway). It fails when the
// IPv4 routes cannot be read, as SystemLocalNets does.
func SystemLocalNetsAllTables() (LocalNets, error) { return systemLocalNets(netlinkRoutes) }

// netlinkRoutes dumps the IPv4 and IPv6 routes of every table
// (ParseNetlinkRoutes). Only the IPv6 dump may fail, with IPv6 disabled.
func netlinkRoutes() ([]netip.Addr, []netip.Prefix, error) {
	loop := map[int]bool{}
	if ifs, err := net.Interfaces(); err == nil {
		for _, ifc := range ifs {
			if ifc.Flags&net.FlagLoopback != 0 {
				loop[ifc.Index] = true
			}
		}
	}
	var gws []netip.Addr
	var onLink []netip.Prefix
	for _, fam := range []int{unix.AF_INET, unix.AF_INET6} {
		b, err := syscall.NetlinkRIB(unix.RTM_GETROUTE, fam)
		if err != nil {
			if fam == unix.AF_INET6 && errors.Is(err, syscall.EAFNOSUPPORT) {
				break
			}
			return nil, nil, fmt.Errorf("netguard: netlink route dump: %w", err)
		}
		msgs, err := syscall.ParseNetlinkMessage(b)
		if err != nil {
			return nil, nil, fmt.Errorf("netguard: netlink route dump: %w", err)
		}
		g, o, err := ParseNetlinkRoutes(msgs, func(i int) bool { return loop[i] })
		if err != nil {
			return nil, nil, err
		}
		for _, a := range g {
			gws = appendUnique(gws, a)
		}
		onLink = append(onLink, o...)
	}
	return gws, onLink, nil
}

// ParseNetlinkRoutes reads the RTM_NEWROUTE messages of a route dump with the
// rules of ParseRouteV4 and ParseRouteV6: the gateway of every unicast route,
// and the on-link unicast routes (no gateway, not on a loopback interface) of
// at least /16 for IPv4 and /32 for IPv6 (not multicast). Routes of the local
// table, other route types (unreachable, blackhole, local, broadcast, ...) and
// cached clones are left out. Multipath next hops (which Android does not use)
// are not read.
func ParseNetlinkRoutes(msgs []syscall.NetlinkMessage, loopback func(index int) bool) ([]netip.Addr, []netip.Prefix, error) {
	var gws []netip.Addr
	var onLink []netip.Prefix
	for i := range msgs {
		m := &msgs[i]
		switch m.Header.Type {
		case unix.NLMSG_DONE:
			return gws, onLink, nil
		case unix.NLMSG_ERROR:
			return nil, nil, errors.New("netguard: netlink route dump: error message")
		case unix.RTM_NEWROUTE:
		default:
			continue
		}
		if len(m.Data) < unix.SizeofRtMsg {
			return nil, nil, errors.New("netguard: netlink route dump: short message")
		}
		family, bits, table, typ := m.Data[0], int(m.Data[1]), uint32(m.Data[4]), m.Data[7]
		flags := binary.NativeEndian.Uint32(m.Data[8:12])
		attrs, err := syscall.ParseNetlinkRouteAttr(m)
		if err != nil {
			return nil, nil, fmt.Errorf("netguard: netlink route dump: %w", err)
		}
		var dst, gw netip.Addr
		oif := 0
		for _, a := range attrs {
			switch a.Attr.Type {
			case unix.RTA_DST:
				dst, _ = netip.AddrFromSlice(a.Value)
			case unix.RTA_GATEWAY:
				gw, _ = netip.AddrFromSlice(a.Value)
			case unix.RTA_OIF:
				if len(a.Value) >= 4 {
					oif = int(binary.NativeEndian.Uint32(a.Value))
				}
			case unix.RTA_TABLE:
				if len(a.Value) >= 4 {
					table = binary.NativeEndian.Uint32(a.Value)
				}
			}
		}
		if table == unix.RT_TABLE_LOCAL || typ != unix.RTN_UNICAST || flags&unix.RTM_F_CLONED != 0 {
			continue
		}
		if gw.IsValid() {
			if gw = gw.Unmap(); !gw.IsUnspecified() {
				gws = appendUnique(gws, gw)
			}
			continue
		}
		if loopback(oif) {
			continue
		}
		if !dst.IsValid() { // a default route without a gateway (point to point)
			continue
		}
		dst = dst.Unmap()
		switch {
		case family == unix.AF_INET && dst.Is4() && bits >= minOnLinkBits4 && bits <= 32:
		case family == unix.AF_INET6 && dst.Is6() && bits >= minOnLinkBits && bits <= 128 && !dst.IsMulticast():
		default:
			continue
		}
		onLink = append(onLink, netip.PrefixFrom(dst, bits).Masked())
	}
	return gws, onLink, nil
}
