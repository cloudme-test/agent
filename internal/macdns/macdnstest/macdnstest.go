// Package macdnstest builds DNS configurations of macOS for tests. Never import
// it from non-test code.
package macdnstest

import (
	"encoding/binary"
	"fmt"
	"net/netip"
)

// Resolver is one dns_resolver_t of a block Config builds.
type Resolver struct {
	Domain  string
	Servers []string // address, or address%scope
	Port    uint16   // of the resolver
	SAPort  uint16   // in the socket addresses
	Index   uint32   // of the interface
	Flags   uint32
}

// Base is the address the block says it has: not aligned to 16, which must not
// matter.
const Base = 0x104acb010

// Config builds the block dns_configuration_copy returns.
func Config(resolvers, scoped []Resolver) []byte {
	le := binary.LittleEndian
	b := make([]byte, 60)
	add := func(p []byte) uint64 {
		for len(b)%4 != 0 {
			b = append(b, 0)
		}
		at := Base + uint64(len(b))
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
	one := func(r Resolver) uint64 {
		rec := make([]byte, 96)
		if r.Domain != "" {
			le.PutUint64(rec, add(append([]byte(r.Domain), 0)))
		}
		var sas []uint64
		for _, s := range r.Servers {
			a := netip.MustParseAddr(s)
			sa := make([]byte, 16)
			if a.Is4() {
				sa[0], sa[1] = 16, 2
				copy(sa[4:], a.AsSlice())
			} else {
				sa = make([]byte, 28)
				sa[0], sa[1] = 28, 30
				copy(sa[8:], a.WithZone("").AsSlice())
				var scope uint32
				_, _ = fmt.Sscan(a.Zone(), &scope)
				le.PutUint32(sa[24:], scope)
			}
			binary.BigEndian.PutUint16(sa[2:], r.SAPort)
			sas = append(sas, add(sa))
		}
		le.PutUint32(rec[8:], uint32(len(sas)))
		if len(sas) > 0 {
			le.PutUint64(rec[12:], list(sas))
		}
		le.PutUint16(rec[20:], r.Port)
		le.PutUint32(rec[64:], r.Index)
		le.PutUint32(rec[68:], r.Flags)
		return add(rec)
	}
	for i, rs := range [][]Resolver{resolvers, scoped} {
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
