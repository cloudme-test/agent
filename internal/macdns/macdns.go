// Package macdns reads the DNS configuration of macOS, as its
// dns_configuration_copy returns it (libsystem.DNSConfiguration; dnsinfo.h in
// Apple's published configd sources).
//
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
//	12 int32   number of "scoped" resolvers: asked only by a program that binds
//	           itself to one interface
//	16 pointer to that many pointers to dns_resolver_t
//
// dns_resolver_t, packed the same way:
//
//	 0 pointer domain (C string; null for the resolver of every name)
//	 8 int32   number of name servers
//	12 pointer to that many pointers to struct sockaddr
//	20 uint16  port, 0 for the usual one
//	64 uint32  index of the interface, for a scoped one
//	68 uint32  flags
//
// Both platforms of macOS are little-endian with 8-byte pointers.
package macdns

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io/fs"
	"iter"
	"net/netip"
	"os"
	"strings"
)

const (
	macConfigSize   = 24 // what is read of dns_config_t
	macResolverSize = 72 // what is read of dns_resolver_t
	macFlagScoped   = 0x1000
	macMaxResolvers = 1024
	macMaxServers   = 64

	// Address families of macOS.
	macAFInet  = 2
	macAFInet6 = 30
)

var (
	// ErrLayout: the configuration does not read as expected, which says nothing
	// about the resolvers.
	ErrLayout = errors.New("macdns: the system's DNS configuration does not read as expected")
	// ErrNone: the configuration reads well and has no resolver for every name.
	ErrNone = errors.New("macdns: the system has no default resolver")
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

// text returns the C string at address p, false when it does not end in the
// block.
func (m macBlock) text(p uint64) (string, bool) {
	_, ok := m.at(p, 0)
	if !ok {
		return "", false
	}
	b := m.b[p-m.base:]
	n := bytes.IndexByte(b, 0)
	if n < 0 {
		return "", false
	}
	return string(b[:n]), true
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

// Default returns the name server the system asks for a name of no special
// domain: the first one of the first resolver that has no domain. The system
// has sorted them (a VPN's resolver for every name comes before the network's).
// zone names the interface of a scope id. The error is ErrLayout or ErrNone.
func Default(b []byte, base uint64, zone func(uint32) string) (netip.AddrPort, error) {
	list, err := Defaults(b, base, zone)
	if err != nil {
		return netip.AddrPort{}, err
	}
	return list[0], nil
}

// Defaults returns all name servers of Default's resolver, at least one, in the order
// the system has them.
func Defaults(b []byte, base uint64, zone func(uint32) string) ([]netip.AddrPort, error) {
	m := macBlock{b, base}
	for r, err := range m.resolvers(0) {
		if err != nil {
			return nil, err
		}
		if binary.LittleEndian.Uint64(r) != 0 || flags(r)&macFlagScoped != 0 {
			continue // for one domain, or for one interface
		}
		if list, err := m.servers(r, zone); err != nil || len(list) > 0 {
			return list, err
		}
	}
	return nil, ErrNone
}

// OwnResolver reports whether the system asks other servers than Default's for
// name: a resolver for its domain, as a file in /etc/resolver or a VPN for some
// domains only sets one. A configuration that does not read is ErrLayout.
func OwnResolver(b []byte, base uint64, name string) (bool, error) {
	m := macBlock{b, base}
	name = strings.TrimSuffix(name, ".")
	for r, err := range m.resolvers(0) {
		if err != nil {
			return false, err
		}
		p := binary.LittleEndian.Uint64(r)
		if p == 0 || flags(r)&macFlagScoped != 0 {
			continue
		}
		domain, ok := m.text(p)
		if !ok {
			return false, ErrLayout
		}
		domain = strings.TrimSuffix(domain, ".")
		if domain == "" {
			continue
		}
		if n := len(name) - len(domain); n == 0 && strings.EqualFold(name, domain) ||
			n > 0 && name[n-1] == '.' && strings.EqualFold(name[n:], domain) {
			return true, nil
		}
	}
	return false, nil
}

// SettingsFile is where the system keeps the settings of VPNs, filters and
// encrypted DNS, for every account to read.
const SettingsFile = "/Library/Preferences/com.apple.networkextension.plist"

// Encrypted reports whether file (SettingsFile) holds settings for DNS over
// HTTPS or TLS, which the DNS configuration does not show: the names of the
// system's classes for them are in it as plain text. Settings that are there
// but switched off count too, and so does a file that is there and does not
// read: the caller must not send in the clear what may be encrypted.
func Encrypted(file string) bool {
	b, err := os.ReadFile(file)
	if err != nil {
		return !errors.Is(err, fs.ErrNotExist)
	}
	return bytes.Contains(b, []byte("NEDNSOverHTTPS")) || bytes.Contains(b, []byte("NEDNSOverTLS"))
}

// Scoped is the resolver of one interface.
type Scoped struct {
	Index  int // of the interface
	Server netip.AddrPort
}

// ScopedResolvers returns the resolver of each interface that has one, in the
// system's order of its network services, whatever VPN stands before them. It is
// the first name server of the interface's first resolver for every name.
func ScopedResolvers(b []byte, base uint64, zone func(uint32) string) ([]Scoped, error) {
	m := macBlock{b, base}
	var out []Scoped
	seen := map[int]bool{}
	for r, err := range m.resolvers(12) {
		if err != nil {
			return nil, err
		}
		index := int(binary.LittleEndian.Uint32(r[64:]))
		if binary.LittleEndian.Uint64(r) != 0 || flags(r)&macFlagScoped == 0 || index == 0 || seen[index] {
			continue
		}
		ap, ok, err := m.server(r, zone)
		if err != nil {
			return nil, err
		}
		if ok {
			out, seen[index] = append(out, Scoped{index, ap}), true
		}
	}
	return out, nil
}

func flags(resolver []byte) uint32 { return binary.LittleEndian.Uint32(resolver[68:]) }

// resolvers goes through the records of the list whose number and pointer are at
// off in the head, up to the first that does not read (ErrLayout).
func (m macBlock) resolvers(off int) iter.Seq2[[]byte, error] {
	return func(yield func([]byte, error) bool) {
		le := binary.LittleEndian
		head, ok := m.at(m.base, macConfigSize)
		if !ok {
			yield(nil, ErrLayout)
			return
		}
		ps, ok := m.list(le.Uint64(head[off+4:]), int32(le.Uint32(head[off:])), macMaxResolvers)
		if !ok {
			yield(nil, ErrLayout)
			return
		}
		for _, p := range ps {
			r, ok := m.at(p, macResolverSize)
			if !ok {
				yield(nil, ErrLayout)
				return
			}
			if !yield(r, nil) {
				return
			}
		}
	}
}

// server is the first usable name server of a resolver's record; ok is false
// when it has none.
func (m macBlock) server(r []byte, zone func(uint32) string) (ap netip.AddrPort, ok bool, err error) {
	list, err := m.servers(r, zone)
	if err != nil || len(list) == 0 {
		return ap, false, err
	}
	return list[0], true, nil
}

// servers are the usable name servers of a resolver's record.
func (m macBlock) servers(r []byte, zone func(uint32) string) (out []netip.AddrPort, err error) {
	le := binary.LittleEndian
	servers, in := m.list(le.Uint64(r[12:]), int32(le.Uint32(r[8:])), macMaxServers)
	if !in {
		return nil, ErrLayout
	}
	for _, s := range servers {
		ap, ok, err := m.sockaddr(s, zone)
		if err != nil {
			return nil, err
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
		out = append(out, ap)
	}
	return out, nil
}

// sockaddr reads the struct sockaddr_in or sockaddr_in6 at address p; ok is
// false for another family and for the unspecified address.
func (m macBlock) sockaddr(p uint64, zone func(uint32) string) (ap netip.AddrPort, ok bool, err error) {
	h, in := m.at(p, 2)
	if !in {
		return ap, false, ErrLayout
	}
	var a netip.Addr
	var sa []byte
	switch h[1] {
	case macAFInet:
		if sa, in = m.at(p, 16); !in || h[0] < 8 {
			return ap, false, ErrLayout
		}
		a = netip.AddrFrom4([4]byte(sa[4:8]))
	case macAFInet6:
		if sa, in = m.at(p, 28); !in || h[0] < 28 {
			return ap, false, ErrLayout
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
