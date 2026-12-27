package egress

import (
	"cmp"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"

	"go.cloud.me/test-agent/internal/macdns"
)

// iface is what findLine knows of an interface.
type iface struct {
	name               string
	index              int
	up, ether          bool
	addrs              []netip.Addr
	default4, default6 bool // a default route goes out by it, scoped or not
}

var errNoWay = errors.New("has no way to the Internet of its own (no address with a default route)")

// has4 reports whether i has an IPv4 address a network gave it.
func (i iface) has4() bool {
	return slices.ContainsFunc(i.addrs, func(a netip.Addr) bool { a = a.Unmap(); return a.Is4() && a.IsGlobalUnicast() })
}

// line is i as a Line; the error says why it is none.
func (i iface) line() (Line, error) {
	l := Line{Name: i.name, Index: i.index}
	// Tunnels are no Ethernet, but some programs make interfaces that say they
	// are (feth, tap, bridge, vmnet). What macOS names en is hardware: Ethernet,
	// Wi-Fi, a phone on a cable.
	if !i.ether || !strings.HasPrefix(i.name, "en") {
		return l, errors.New("is neither Ethernet nor Wi-Fi")
	}
	if !i.up {
		return l, errors.New("is switched off")
	}
	for _, a := range i.addrs {
		a = a.Unmap().WithZone("")
		if !a.IsGlobalUnicast() {
			continue // link-local and the like
		}
		l.Addrs = append(l.Addrs, a)
		l.V4 = l.V4 || a.Is4() && i.default4
		l.V6 = l.V6 || a.Is6() && !a.IsPrivate() && i.default6 // a network of unique local addresses is not the Internet
	}
	if !l.V4 && !l.V6 {
		return l, errNoWay
	}
	return l, nil
}

// errCovered: the interface has a default route, and a socket bound to it still
// gets no way out. The kernel takes any route that begins at 0.0.0.0 for a
// default route, also 0.0.0.0/1, and then no longer finds the interface's own,
// unless the system keeps a second one just for sockets bound to it. It does for a
// VPN that is made with the system's own means, and for one that leaves 0.0.0.0/8
// alone (sing-box, mihomo). OpenVPN and wg-quick set 0.0.0.0/1 themselves.
var errCovered = errors.New("has no way past the VPN that is on: its routes cover the interface's own (OpenVPN and wg-quick set such routes)")

// errTaken: the interface has an address and no default route any more, while a
// tunnel has one: a VPN has put its own in the place (OpenVPN without def1).
var errTaken = errors.New("has no way past the VPN that is on: it has taken the default route (OpenVPN does so)")

// choose picks the line: the interface named want, else the first that can be one
// in the order of resolvers, which is the system's order of its networks, else
// the one with the lowest index. way asks the kernel for which families a socket
// bound to the interface has a route.
func choose(want string, ifs []iface, resolvers []macdns.Scoped, way func(index int) (v4, v6 bool)) (Line, error) {
	rank := func(index int) int {
		if n := slices.IndexFunc(resolvers, func(r macdns.Scoped) bool { return r.Index == index }); n >= 0 {
			return n
		}
		return len(resolvers)
	}
	ifs = slices.Clone(ifs)
	slices.SortStableFunc(ifs, func(a, b iface) int {
		return cmp.Or(cmp.Compare(rank(a.index), rank(b.index)), cmp.Compare(a.index, b.index))
	})
	var covered error
	tunneled := slices.ContainsFunc(ifs, func(i iface) bool { return !i.ether && i.up && i.default4 && len(i.addrs) > 0 })
	for _, i := range ifs {
		if want != "" && i.name != want {
			continue
		}
		l, err := i.line()
		if err == nil {
			v4, v6 := way(l.Index)
			if l.V4, l.V6 = l.V4 && v4, l.V6 && v6; !l.V4 && !l.V6 {
				err = errCovered
				if covered == nil {
					covered = fmt.Errorf("%s %w", l.Name, err)
				}
			}
		}
		if errors.Is(err, errNoWay) && tunneled && i.has4() {
			err = errTaken
			if covered == nil {
				covered = fmt.Errorf("%s %w", l.Name, err)
			}
		}
		if err != nil {
			if want != "" {
				return Line{}, fmt.Errorf("%s %w", want, err)
			}
			continue
		}
		l.ResolverNote = "the system lists none for " + l.Name
		if n := rank(l.Index); n < len(resolvers) {
			l.Resolver = resolvers[n].Server
			l.ResolverNote = ""
			if l.Resolver.Addr().IsLoopback() || slices.Contains(l.Addrs, l.Resolver.Addr()) {
				l.Resolver = netip.AddrPort{}
				l.ResolverNote = "the one set for " + l.Name + " is a program on this computer, which may ask anywhere"
			}
		}
		return l, nil
	}
	switch {
	case want != "":
		return Line{}, fmt.Errorf("there is no interface %s", want)
	case covered != nil:
		return Line{}, covered
	}
	return Line{}, errors.New("no Ethernet or Wi-Fi interface has an address with a default route")
}
