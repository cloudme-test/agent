package egress

import (
	"net"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"go.cloud.me/test-agent/internal/macdns"
)

func addrs(s ...string) (out []netip.Addr) {
	for _, a := range s {
		out = append(out, netip.MustParseAddr(a))
	}
	return out
}

// A Mac with a cable, Wi-Fi, a VPN and the interfaces macOS has besides.
var (
	cable = iface{name: "en0", index: 15, up: true, ether: true, default4: true, default6: true, addrs: addrs("fe80::1%en0", "192.0.2.10", "2001:db8:1::10")}
	wifi  = iface{name: "en1", index: 16, up: true, ether: true, default4: true, addrs: addrs("192.168.1.10")}
	vpn   = iface{name: "utun4", index: 22, up: true, default4: true, default6: true, addrs: addrs("10.8.0.2")}
	fake  = iface{name: "feth0", index: 23, up: true, ether: true, default4: true, addrs: addrs("10.9.0.2")}
	awdl  = iface{name: "awdl0", index: 17, up: true, ether: true, addrs: addrs("fe80::2%awdl0")}

	server = func(index int, s string) macdns.Scoped {
		return macdns.Scoped{Index: index, Server: netip.MustParseAddrPort(s)}
	}
)

// TestChoose: a VPN's interface is never the line, whatever comes first; the
// system's order of the networks decides between two lines; the owner may name one.
func TestChoose(t *testing.T) {
	change := func(i iface, f func(*iface)) iface { f(&i); return i }
	noRoute := change(cable, func(i *iface) { i.default4, i.default6 = false, false })
	all := []iface{vpn, fake, awdl, wifi, cable}
	both := []macdns.Scoped{server(22, "198.51.100.53:53"), server(15, "192.0.2.1:53"), server(16, "192.168.1.1:53")}
	for _, c := range []struct {
		name, want string
		ifs        []iface
		resolvers  []macdns.Scoped
		line       string // name resolver v4 v6
		err        string
		covered    []int // the interfaces the kernel gives no way
	}{
		{"cable before Wi-Fi", "", all, both, "en0 192.0.2.1:53 v4 v6", "", nil},
		{"Wi-Fi before cable, as the system has it", "", all, []macdns.Scoped{both[2], both[1]}, "en1 192.168.1.1:53 v4", "", nil},
		{"the owner's choice", "en1", all, both, "en1 192.168.1.1:53 v4", "", nil},
		{"one without a resolver comes last", "", all, both[2:], "en1 192.168.1.1:53 v4", "", nil},
		{"no resolver at all: the lowest index", "", all, nil, "en0 none v4 v6", "", nil},
		{"the cable has no route: the other line", "", []iface{vpn, noRoute, wifi}, both, "en1 192.168.1.1:53 v4", "", nil},
		{"the named one has no route: none, not another", "en0", []iface{noRoute, wifi}, both, "", "en0 has no way to the Internet", nil},
		{"the VPN has taken the default route", "", []iface{vpn, noRoute}, both, "", "en0 has no way past the VPN that is on: it has taken the default route", nil},
		{"the same with the interface named", "en0", []iface{vpn, noRoute, wifi}, both, "", "en0 has no way past the VPN that is on: it has taken", nil},
		{"no cable, and a VPN's leftovers", "", []iface{vpn, awdl, change(noRoute, func(i *iface) { i.addrs = addrs("fe80::1%en0") })}, both, "", "no Ethernet or Wi-Fi interface", nil},
		{"the VPN named", "utun4", all, both, "", "neither Ethernet nor Wi-Fi", nil},
		{"an interface that only says it is Ethernet", "feth0", all, both, "", "neither Ethernet nor Wi-Fi", nil},
		{"no such interface", "en7", all, both, "", "no interface en7", nil},
		{"switched off", "en1", []iface{change(wifi, func(i *iface) { i.up = false })}, both, "", "switched off", nil},
		{"only a VPN", "", []iface{vpn, fake, awdl}, both, "", "no Ethernet or Wi-Fi interface", nil},
		{"only a self-assigned address", "", []iface{change(wifi, func(i *iface) { i.addrs = addrs("169.254.3.4") })}, both, "", "no Ethernet or Wi-Fi interface", nil},
		{"unique local IPv6 is no IPv6 Internet", "", []iface{change(cable, func(i *iface) { i.addrs = addrs("192.0.2.10", "fd12:3456:789a::5") })}, both, "en0 192.0.2.1:53 v4", "", nil},
		{"a resolver on the computer itself", "", []iface{cable}, []macdns.Scoped{server(15, "127.0.0.1:53")}, "en0 none v4 v6", "", nil},
		{"the same by its own address", "", []iface{cable}, []macdns.Scoped{server(15, "192.0.2.10:53")}, "en0 none v4 v6", "", nil},
		{"a VPN over the cable's own way: the other line", "", all, both, "en1 192.168.1.1:53 v4", "", []int{15}},
		{"the same with the cable named: none, not another", "en0", all, both, "", "en0 has no way past the VPN", []int{15}},
		{"a VPN over every way", "", all, both, "", "en0 has no way past the VPN", []int{15, 16}},
	} {
		l, err := choose(c.want, c.ifs, c.resolvers, func(index int) (bool, bool) {
			return !slices.Contains(c.covered, index), !slices.Contains(c.covered, index)
		})
		if c.err != "" {
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Errorf("%s: %+v, %v; want an error with %q", c.name, l, err, c.err)
			}
			continue
		}
		got := l.Name + " none"
		if l.Resolver.IsValid() {
			got = l.Name + " " + l.Resolver.String()
		} else if l.ResolverNote == "" {
			t.Errorf("%s: no resolver and no word about it", c.name)
		}
		if l.V4 {
			got += " v4"
		}
		if l.V6 {
			got += " v6"
		}
		if err != nil || got != c.line {
			t.Errorf("%s: %s, %v; want %s", c.name, got, err, c.line)
		}
	}
}

// TestOff: without the option everything is the standard library's.
func TestOff(t *testing.T) {
	for _, want := range []string{"", "0"} {
		if err := Use(want, nil); err != nil || On() || Changed() != nil || Resolver() != net.DefaultResolver {
			t.Fatalf("Use(%q): %v, on %v", want, err, On())
		}
	}
	if d := Dialer(nil); d.Control != nil || d.Resolver != nil {
		t.Errorf("a dialer without the option has something of its own: %+v", d)
	}
	if err := Bind(-1, false); err != nil {
		t.Errorf("Bind without the option: %v", err)
	}
	if err := Use("1", nil); !supported && err == nil {
		t.Error("the option is accepted on a system that does not have it")
	}
	current.Store(nil)
}
