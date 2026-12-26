package dnsprobe

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/netip"
	"testing"
)

// macResolver is one dns_resolver_t of a block macConfig builds.
type macResolver struct {
	domain  string
	servers []string // address, or address%scope
	port    uint16   // of the resolver
	saPort  uint16   // in the socket addresses
	flags   uint32
}

const macBase = 0x104acb010 // not aligned to 16, as malloc's need not matter

// macConfig builds the block dns_configuration_copy returns.
func macConfig(resolvers, scoped []macResolver) []byte {
	le := binary.LittleEndian
	b := make([]byte, 60)
	add := func(p []byte) uint64 {
		for len(b)%4 != 0 {
			b = append(b, 0)
		}
		at := macBase + uint64(len(b))
		b = append(b, p...)
		return at
	}
	list := func(ps []uint64) uint64 {
		var l []byte
		for _, p := range ps {
			l = le.AppendUint64(l, p)
		}
		return add(l)
	}
	one := func(r macResolver) uint64 {
		rec := make([]byte, 96)
		if r.domain != "" {
			le.PutUint64(rec, add(append([]byte(r.domain), 0)))
		}
		var sas []uint64
		for _, s := range r.servers {
			a := netip.MustParseAddr(s)
			sa := make([]byte, 16)
			if a.Is4() {
				sa[0], sa[1] = 16, macAFInet
				copy(sa[4:], a.AsSlice())
			} else {
				sa = make([]byte, 28)
				sa[0], sa[1] = 28, macAFInet6
				copy(sa[8:], a.WithZone("").AsSlice())
				var scope uint32
				_, _ = fmt.Sscan(a.Zone(), &scope)
				le.PutUint32(sa[24:], scope)
			}
			binary.BigEndian.PutUint16(sa[2:], r.saPort)
			sas = append(sas, add(sa))
		}
		le.PutUint32(rec[8:], uint32(len(sas)))
		if len(sas) > 0 {
			le.PutUint64(rec[12:], list(sas))
		}
		le.PutUint16(rec[20:], r.port)
		le.PutUint32(rec[68:], r.flags)
		return add(rec)
	}
	for i, rs := range [][]macResolver{resolvers, scoped} {
		var ps []uint64
		for _, r := range rs {
			ps = append(ps, one(r))
		}
		le.PutUint32(b[12*i:], uint32(len(ps)))
		if len(ps) > 0 {
			at := list(ps)
			le.PutUint64(b[12*i+4:], at)
		}
	}
	return b
}

func macZone(i uint32) string { return fmt.Sprintf("en%d", i) }

// The resolver of a Mac is the first one its configuration has for every name.
func TestParseMacDNS(t *testing.T) {
	mdns := macResolver{domain: "local"}
	corp := macResolver{domain: "corp.example", servers: []string{"10.9.9.9"}}
	home := macResolver{servers: []string{"192.0.2.1", "192.0.2.2"}, flags: 0x2}
	vpn := macResolver{servers: []string{"198.51.100.53"}, flags: 0x4002}
	for _, c := range []struct {
		name      string
		resolvers []macResolver
		scoped    []macResolver
		want      string
	}{
		{"the network's", []macResolver{home, mdns}, nil, "192.0.2.1:53"},
		{"a VPN's for every name comes first", []macResolver{vpn, home, mdns}, nil, "198.51.100.53:53"},
		{"one for a domain is passed over", []macResolver{corp, home}, nil, "192.0.2.1:53"},
		{"a scoped one is passed over", []macResolver{{servers: []string{"192.0.2.9"}, flags: macFlagScoped}, home}, nil, "192.0.2.1:53"},
		{"a resolver without servers is passed over", []macResolver{{}, home}, nil, "192.0.2.1:53"},
		{"the unspecified address is none", []macResolver{{servers: []string{"0.0.0.0", "192.0.2.7"}}}, nil, "192.0.2.7:53"},
		{"a port of its own", []macResolver{{servers: []string{"127.0.0.1"}, port: 5353}}, nil, "127.0.0.1:5353"},
		{"a port in the address", []macResolver{{servers: []string{"127.0.0.1"}, saPort: 54}}, nil, "127.0.0.1:54"},
		{"IPv6", []macResolver{{servers: []string{"2001:db8::53"}}}, nil, "[2001:db8::53]:53"},
		{"link-local IPv6 with its interface", []macResolver{{servers: []string{"fe80::1%4"}}}, nil, "[fe80::1%en4]:53"},
		{"no network: only multicast DNS", []macResolver{mdns}, nil, ""},
		{"only scoped resolvers", []macResolver{mdns}, []macResolver{home}, ""},
		{"none at all", nil, nil, ""},
	} {
		got, err := parseMacDNS(macConfig(c.resolvers, c.scoped), macBase, macZone)
		if c.want == "" {
			if !errors.Is(err, errNoMacResolver) {
				t.Errorf("%s: %v, %v; want %v", c.name, got, err, errNoMacResolver)
			}
			continue
		}
		if err != nil || got != netip.MustParseAddrPort(c.want) {
			t.Errorf("%s: %v, %v; want %s", c.name, got, err, c.want)
		}
	}
}

// A block that is not laid out as this program knows it is an error and never a
// resolver outside what it says, however it is broken.
func TestParseMacDNSBroken(t *testing.T) {
	good := macConfig([]macResolver{{domain: "corp.example", servers: []string{"10.9.9.9"}},
		{servers: []string{"fe80::1%4", "192.0.2.1"}}}, nil)
	for n := range good {
		// A shorter block reads the same or not at all.
		if ap, err := parseMacDNS(good[:n], macBase, macZone); err == nil && ap != netip.MustParseAddrPort("[fe80::1%en4]:53") {
			t.Fatalf("cut to %d bytes: %v", n, ap)
		}
	}
	for _, c := range []struct {
		name string
		at   int
		v    uint32
	}{{"a negative count", 0, 0xffffffff}, {"a huge count", 0, 1 << 30}, {"a pointer before the block", 4, 16}, {"a pointer behind it", 4, macBase&0xffffffff + 1<<20}} {
		b := append([]byte(nil), good...)
		binary.LittleEndian.PutUint32(b[c.at:], c.v)
		if ap, err := parseMacDNS(b, macBase, macZone); !errors.Is(err, errMacDNSLayout) {
			t.Errorf("%s: %v, %v; want %v", c.name, ap, err, errMacDNSLayout)
		}
	}
	r := rand.New(rand.NewPCG(1, 2))
	for range 200_000 {
		b := append([]byte(nil), good...)
		for range 1 + r.IntN(8) {
			b[r.IntN(len(b))] = byte(r.Uint32())
		}
		_, _ = parseMacDNS(b, macBase, macZone) // must not panic
	}
}
