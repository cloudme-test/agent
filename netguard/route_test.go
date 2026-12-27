package netguard

import (
	"encoding/binary"
	"io/fs"
	"net"
	"net/netip"
	"slices"
	"testing"
)

const procRouteV4 = `Iface	Destination	Gateway 	Flags	RefCnt	Use	Metric	Mask		MTU	Window	IRTT
eth0	00000000	0101A8C0	0003	0	0	100	00000000	0	0	0
eth0	0001A8C0	00000000	0001	0	0	100	00FFFFFF	0	0	0
wg0	0000000A	FE00000A	0003	0	0	0	000000FF	0	0	0
eth0	00000000	0101A8C0	0003	0	0	200	00000000	0	0	0
`

// Rows: default via fe80::1; 2a05:f480:1000::/64 on-link; fd00::/8 via a
// gateway; ::1 on lo; 2a0e:97c0::/48 on-link on eth1; a VPN catch-all
// 2000::/3 on wg0 (too short to count); a reject route.
const procRouteV6 = `00000000000000000000000000000000 00 00000000000000000000000000000000 00 fe800000000000000000000000000001 00000400 00000001 00000000 00000003     eth0
2a05f480100000000000000000000000 40 00000000000000000000000000000000 00 00000000000000000000000000000000 00000100 00000001 00000000 00000001     eth0
fd000000000000000000000000000000 08 00000000000000000000000000000000 00 2a05f480200000000000000000000001 00000400 00000001 00000000 00000003     eth0
00000000000000000000000000000001 80 00000000000000000000000000000000 00 00000000000000000000000000000000 00000000 00000002 00000000 80200001       lo
2a0e97c0000000000000000000000000 30 00000000000000000000000000000000 00 00000000000000000000000000000000 00000100 00000001 00000000 00000001     eth1
20000000000000000000000000000000 03 00000000000000000000000000000000 00 00000000000000000000000000000000 00000400 00000001 00000000 00000001      wg0
2a0e97c1000000000000000000000000 30 00000000000000000000000000000000 00 00000000000000000000000000000000 00000400 00000001 00000000 00000201     eth0
`

func TestParseRouteV4(t *testing.T) {
	got, onLink, err := parseRouteV4([]byte(procRouteV4), binary.LittleEndian)
	if err != nil {
		t.Fatal(err)
	}
	want := addrs("192.168.1.1", "10.0.0.254")
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("gateways = %v, want %v", got, want)
	}
	if wantNets := []netip.Prefix{netip.MustParsePrefix("192.168.1.0/24")}; !slices.Equal(onLink, wantNets) {
		t.Fatalf("on-link = %v, want %v", onLink, wantNets)
	}
}

// Rows (little-endian layout): the PPPoE peer, a /32 host route without a
// gateway that no interface address covers (OpenWrt pppd); a public /32 routed
// to a VM on the same host (tap101); an on-link /28; the PPPoE default route,
// which has no gateway either (too short to count); a VPN half-default
// 0.0.0.0/1 on tun0 (too short); a reject route; a route on lo; and a route
// that is not up.
const procRouteV4OnLink = `Iface	Destination	Gateway 	Flags	RefCnt	Use	Metric	Mask		MTU	Window	IRTT
pppoe-wan	01000065	00000000	0005	0	0	0	FFFFFFFF	0	0	0
tap101	140A202D	00000000	0005	0	0	0	FFFFFFFF	0	0	0
eth1	300A202D	00000000	0001	0	0	0	F0FFFFFF	0	0	0
pppoe-wan	00000000	00000000	0001	0	0	0	00000000	0	0	0
tun0	00000000	00000000	0001	0	0	0	00000080	0	0	0
eth0	0000212D	00000000	0201	0	0	0	00FFFFFF	0	0	0
lo	0000007F	00000000	0001	0	0	0	000000FF	0	0	0
eth2	0000222D	00000000	0000	0	0	0	00FFFFFF	0	0	0
`

// TestParseRouteV4OnLink: an IPv4 route without a gateway is a network attached
// to the node, like an interface subnet, even when no interface address covers
// it (a PPPoE peer, a public address routed to a VM or container on the same
// host). It counts as ParseRouteV6 counts the IPv6 on-link routes: up, not
// reject, not on lo, and at least /16 (a shorter one is a default route or a
// VPN catch-all and would block much of the Internet).
func TestParseRouteV4OnLink(t *testing.T) {
	gws, onLink, err := parseRouteV4([]byte(procRouteV4OnLink), binary.LittleEndian)
	if err != nil {
		t.Fatal(err)
	}
	if len(gws) != 0 {
		t.Errorf("gateways = %v, want none", gws)
	}
	want := []netip.Prefix{netip.MustParsePrefix("101.0.0.1/32"), netip.MustParsePrefix("45.32.10.20/32"),
		netip.MustParsePrefix("45.32.10.48/28")}
	if !slices.Equal(onLink, want) {
		t.Fatalf("on-link = %v, want %v", onLink, want)
	}
	g, err := New(Options{LocalNets: func() (LocalNets, error) { return LocalNets{Prefixes: onLink}, nil }})
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range []string{"101.0.0.1", "45.32.10.20", "45.32.10.50"} {
		if reasonOf(t, g.Check(netip.MustParseAddr(a))) != ReasonLocalSubnet {
			t.Errorf("%s: want %s", a, ReasonLocalSubnet)
		}
	}
	// A non-contiguous mask is no prefix the kernel prints: the table is unreadable.
	if _, _, err := parseRouteV4([]byte("h\neth0 0000A8C0 00000000 0001 0 0 0 FF00FFFF 0 0 0\n"), binary.LittleEndian); err == nil {
		t.Error("non-contiguous mask must fail")
	}
}

// TestRouteV4ByteOrder: the kernel prints the network-order gateway as a
// host-order %08X, so the same gateway reads "0101A8C0" on a little-endian
// machine and "C0A80101" on a big-endian one (mips). Both layouts must decode
// to 192.168.1.1; decoding with the wrong order gives 1.1.168.192 and would
// leave the real gateway unblocked.
func TestRouteV4ByteOrder(t *testing.T) {
	want := netip.MustParseAddr("192.168.1.1")
	for _, c := range []struct {
		name  string
		order binary.ByteOrder
		hex   string
	}{
		{"little-endian", binary.LittleEndian, "0101A8C0"},
		{"big-endian", binary.BigEndian, "C0A80101"},
	} {
		if got, err := hexAddr4(c.hex, c.order); err != nil || got != want {
			t.Errorf("%s: hexAddr4(%q) = %v, %v; want %v", c.name, c.hex, got, err, want)
		}
		table := "Iface\tDestination\tGateway\tFlags\neth0\t00000000\t" + c.hex + "\t0003\n"
		gws, _, err := parseRouteV4([]byte(table), c.order)
		if err != nil || len(gws) != 1 || gws[0] != want {
			t.Errorf("%s: parseRouteV4 = %v, %v; want [%v]", c.name, gws, err, want)
		}
	}
	// The other layout must not read as the right gateway.
	if got, _ := hexAddr4("C0A80101", binary.LittleEndian); got == want {
		t.Errorf("little-endian decode of the big-endian text gave %v", got)
	}
	// Production decodes with the machine's own order, the order the kernel
	// printed the file in: the spelling this machine would print must parse.
	text := "C0A80101"
	if binary.NativeEndian.Uint16([]byte{1, 0}) == 1 { // little-endian host
		text = "0101A8C0"
	}
	gws, _, err := ParseRouteV4([]byte("h\neth0 00000000 " + text + " 0003\n"))
	if err != nil || len(gws) != 1 || gws[0] != want {
		t.Errorf("ParseRouteV4 with native layout %s = %v, %v; want [%v]", text, gws, err, want)
	}
}

func TestParseRouteV6(t *testing.T) {
	gws, onLink, err := ParseRouteV6([]byte(procRouteV6))
	if err != nil {
		t.Fatal(err)
	}
	want := addrs("fe80::1", "2a05:f480:2000::1")
	if len(gws) != len(want) || gws[0] != want[0] || gws[1] != want[1] {
		t.Fatalf("gateways = %v, want %v", gws, want)
	}
	wantNets := []netip.Prefix{netip.MustParsePrefix("2a05:f480:1000::/64"), netip.MustParsePrefix("2a0e:97c0::/48")}
	if !slices.Equal(onLink, wantNets) {
		t.Fatalf("on-link = %v, want %v (no lo, no reject, nothing shorter than /32)", onLink, wantNets)
	}
}

func TestParseRouteRejectsGarbage(t *testing.T) {
	if _, _, err := ParseRouteV4([]byte("h\neth0 00000000 zz 0003\n")); err == nil {
		t.Error("bad v4 gateway must fail")
	}
	bad := "00000000000000000000000000000000 00 00000000000000000000000000000000 00 zz 0 0 0 00000003 eth0\n"
	if _, _, err := ParseRouteV6([]byte(bad)); err == nil {
		t.Error("bad v6 next hop must fail")
	}
}

// TestRoutesFailClosed: without the IPv4 routing table the gateway check
// would silently pass everything, so it is an error; only the IPv6 table may
// be missing (IPv6 disabled in the kernel).
func TestRoutesFailClosed(t *testing.T) {
	files := map[string]string{procRoute: procRouteV4, procRoute6: procRouteV6}
	read := func(p string) ([]byte, error) {
		s, ok := files[p]
		if !ok {
			return nil, fs.ErrNotExist
		}
		return []byte(s), nil
	}
	gws, onLink, err := routesFrom(read)
	if err != nil || len(gws) != 4 || len(onLink) != 3 {
		t.Fatalf("both tables: %v %v %v", gws, onLink, err)
	}
	delete(files, procRoute6)
	if gws, onLink, err := routesFrom(read); err != nil || len(gws) != 2 || len(onLink) != 1 {
		t.Fatalf("no IPv6 table: %v %v %v", gws, onLink, err)
	}
	delete(files, procRoute)
	if _, _, err := routesFrom(read); err == nil {
		t.Fatal("missing /proc/net/route must be an error")
	}
	files[procRoute] = "h\neth0 00000000 zz 0003\n"
	if _, _, err := routesFrom(read); err == nil {
		t.Fatal("unparsable /proc/net/route must be an error")
	}
}

// A mask without a length is an error: as a length of 0 it would make the whole
// Internet the node's own network.
func TestNetworkOf(t *testing.T) {
	for _, c := range []struct {
		addr string
		mask net.IPMask
		want string
	}{
		{"192.0.2.7", net.CIDRMask(24, 32), "192.0.2.0/24"},
		{"192.0.2.7", net.CIDRMask(120, 128), "192.0.2.0/24"},
		{"192.0.2.7", net.CIDRMask(32, 32), "192.0.2.7/32"},
		{"192.0.2.7", net.CIDRMask(0, 32), "0.0.0.0/0"}, // as it was set
		{"2001:db8::7", net.CIDRMask(64, 128), "2001:db8::/64"},
		{"192.0.2.7", net.IPv4Mask(255, 0, 255, 0), ""},
		{"192.0.2.7", nil, ""},
		{"2001:db8::7", nil, ""},
	} {
		p, err := networkOf(netip.MustParseAddr(c.addr), c.mask)
		if (err != nil) != (c.want == "") || err == nil && p.String() != c.want {
			t.Errorf("%s with the mask %v: %v, %v; want %q", c.addr, c.mask, p, err, c.want)
		}
	}
}
