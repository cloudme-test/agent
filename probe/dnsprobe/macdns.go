package dnsprobe

import (
	"encoding/binary"
	"errors"
	"net/netip"
)

// The DNS configuration of macOS, as its dns_configuration_copy returns it
// (libsystem.DNSConfiguration; dnsinfo.h in Apple's published configd sources).
// It is what the system's own lookups go by and what "scutil --dns" prints.
// /etc/resolv.conf, which the system writes for old programs, mostly says the
// same, but it cannot name a port, and other programs write to it, which the
// system's lookups do not notice.
//
// The block starts with dns_config_t, packed to 4 bytes, and every pointer in it
// points into the block:
//
//	 0 int32   number of resolvers
//	 4 pointer to that many pointers to dns_resolver_t
//	12 ...     the same for "scoped" resolvers (asked only by a program that
//	           binds itself to one interface) and others
//
// dns_resolver_t, packed the same way:
//
//	 0 pointer domain (C string; null for the resolver of every name)
//	 8 int32   number of name servers
//	12 pointer to that many pointers to struct sockaddr
//	20 uint16  port, 0 for the usual one
//	68 uint32  flags
const (
	macConfigSize   = 12 // what is read of dns_config_t
	macResolverSize = 72 // what is read of dns_resolver_t
	macFlagScoped   = 0x1000
	macMaxResolvers = 1024
	macMaxServers   = 64

	// Address families of macOS.
	macAFInet  = 2
	macAFInet6 = 30
)

var (
	errMacDNSLayout  = errors.New("dnsprobe: the system's DNS configuration does not read as expected")
	errNoMacResolver = errors.New("dnsprobe: the system has no default resolver")
)

// macBlock is a copy of the block and the address it had.
type macBlock struct {
	b    []byte
	base uint64
}

// at returns n bytes at address p, false when they are not all in the block.
func (m macBlock) at(p uint64, n int) ([]byte, bool) {
	if p < m.base || p-m.base > uint64(len(m.b)) || uint64(n) > uint64(len(m.b))-(p-m.base) {
		return nil, false
	}
	return m.b[p-m.base:][:n], true
}

// list returns the n pointers at address p.
func (m macBlock) list(p uint64, n int32, most int32) ([]uint64, bool) {
	if n < 0 || n > most {
		return nil, false
	}
	if n == 0 {
		return nil, true
	}
	b, ok := m.at(p, int(n)*8)
	if !ok {
		return nil, false
	}
	out := make([]uint64, n)
	for i := range out {
		out[i] = binary.LittleEndian.Uint64(b[i*8:])
	}
	return out, true
}

// parseMacDNS returns the name server the system asks for a name of no special
// domain: the first one of the first resolver that has no domain. The system
// has sorted them (a VPN's resolver for every name comes before the network's).
// zone names the interface of a scope id. errNoMacResolver: the configuration
// reads well and has none; errMacDNSLayout: it does not read, which says nothing
// about the resolvers.
//
// Both platforms of macOS are little-endian with 8-byte pointers.
func parseMacDNS(b []byte, base uint64, zone func(uint32) string) (netip.AddrPort, error) {
	le := binary.LittleEndian
	m := macBlock{b, base}
	head, ok := m.at(base, macConfigSize)
	if !ok {
		return netip.AddrPort{}, errMacDNSLayout
	}
	resolvers, ok := m.list(le.Uint64(head[4:]), int32(le.Uint32(head)), macMaxResolvers)
	if !ok {
		return netip.AddrPort{}, errMacDNSLayout
	}
	for _, p := range resolvers {
		r, ok := m.at(p, macResolverSize)
		if !ok {
			return netip.AddrPort{}, errMacDNSLayout
		}
		if le.Uint64(r) != 0 || le.Uint32(r[68:])&macFlagScoped != 0 {
			continue // for one domain, or for one interface
		}
		servers, ok := m.list(le.Uint64(r[12:]), int32(le.Uint32(r[8:])), macMaxServers)
		if !ok {
			return netip.AddrPort{}, errMacDNSLayout
		}
		for _, s := range servers {
			ap, ok, err := m.sockaddr(s, zone)
			if err != nil {
				return netip.AddrPort{}, err
			}
			if !ok {
				continue
			}
			if port := le.Uint16(r[20:]); port != 0 {
				ap = netip.AddrPortFrom(ap.Addr(), port)
			}
			if ap.Port() == 0 {
				ap = netip.AddrPortFrom(ap.Addr(), 53)
			}
			return ap, nil
		}
	}
	return netip.AddrPort{}, errNoMacResolver
}

// sockaddr reads the struct sockaddr_in or sockaddr_in6 at address p; ok is
// false for another family and for the unspecified address.
func (m macBlock) sockaddr(p uint64, zone func(uint32) string) (ap netip.AddrPort, ok bool, err error) {
	h, in := m.at(p, 2)
	if !in {
		return ap, false, errMacDNSLayout
	}
	var a netip.Addr
	var sa []byte
	switch h[1] {
	case macAFInet:
		if sa, in = m.at(p, 16); !in || h[0] < 8 {
			return ap, false, errMacDNSLayout
		}
		a = netip.AddrFrom4([4]byte(sa[4:8]))
	case macAFInet6:
		if sa, in = m.at(p, 28); !in || h[0] < 28 {
			return ap, false, errMacDNSLayout
		}
		a = netip.AddrFrom16([16]byte(sa[8:24])).Unmap()
		if scope := binary.LittleEndian.Uint32(sa[24:]); scope != 0 && a.IsLinkLocalUnicast() {
			a = a.WithZone(zone(scope))
		}
	default:
		return ap, false, nil
	}
	if a.IsUnspecified() {
		return ap, false, nil
	}
	return netip.AddrPortFrom(a, binary.BigEndian.Uint16(sa[2:4])), true, nil
}
