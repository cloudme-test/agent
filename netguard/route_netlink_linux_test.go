//go:build linux && cmt_android

package netguard

import (
	"encoding/binary"
	"net/netip"
	"reflect"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

// rtMsg builds one RTM_NEWROUTE message as the kernel sends it in a dump.
type rtRoute struct {
	family uint8
	dst    string // "" for the default route
	bits   uint8
	gw     string
	oif    uint32
	table  uint32 // > 255 goes into RTA_TABLE only, as the kernel does
	typ    uint8
	cloned bool
}

func (r rtRoute) bytes() []byte {
	var attrs []byte
	attr := func(typ uint16, v []byte) {
		l := 4 + len(v)
		h := make([]byte, 4)
		binary.NativeEndian.PutUint16(h[0:], uint16(l))
		binary.NativeEndian.PutUint16(h[2:], typ)
		attrs = append(attrs, h...)
		attrs = append(attrs, v...)
		for len(attrs)%4 != 0 {
			attrs = append(attrs, 0)
		}
	}
	u32 := func(v uint32) []byte { b := make([]byte, 4); binary.NativeEndian.PutUint32(b, v); return b }
	if r.dst != "" {
		attr(unix.RTA_DST, netip.MustParseAddr(r.dst).AsSlice())
	}
	if r.gw != "" {
		attr(unix.RTA_GATEWAY, netip.MustParseAddr(r.gw).AsSlice())
	}
	attr(unix.RTA_OIF, u32(r.oif))
	attr(unix.RTA_TABLE, u32(r.table))
	tbl := uint8(r.table)
	if r.table > 255 {
		tbl = unix.RT_TABLE_COMPAT
	}
	var flags uint32
	if r.cloned {
		flags = unix.RTM_F_CLONED
	}
	rt := []byte{r.family, r.bits, 0, 0, tbl, unix.RTPROT_STATIC, unix.RT_SCOPE_UNIVERSE, r.typ, 0, 0, 0, 0}
	binary.NativeEndian.PutUint32(rt[8:], flags)
	body := append(rt, attrs...)
	h := make([]byte, unix.SizeofNlMsghdr)
	binary.NativeEndian.PutUint32(h[0:], uint32(len(h)+len(body)))
	binary.NativeEndian.PutUint16(h[4:], unix.RTM_NEWROUTE)
	binary.NativeEndian.PutUint16(h[6:], unix.NLM_F_MULTI)
	return append(h, body...)
}

// v1.5: Android keeps every network's routes in a table of its own (wlan0's,
// rmnet_data0's), and /proc/net/route shows only the main table: the default
// gateways were missing. On android the agent reads every table over netlink
// (ParseNetlinkRoutes) with the rules of ParseRouteV4/V6: gateways of every
// table, on-link routes (unicast, no gateway, not on lo) of at least /16
// (IPv4) or /32 (IPv6, not multicast); the local table, unreachable and
// similar routes and cached clones are left out.
func TestParseNetlinkRoutes(t *testing.T) {
	const lo, wlan, rmnet = 1, 30, 40
	routes := []rtRoute{
		{family: unix.AF_INET, gw: "192.168.1.1", oif: wlan, table: 1030, typ: unix.RTN_UNICAST},                                 // wlan0's table: default via the router
		{family: unix.AF_INET, dst: "192.168.1.0", bits: 24, oif: wlan, table: 1030, typ: unix.RTN_UNICAST},                      // its subnet
		{family: unix.AF_INET, oif: rmnet, table: 1040, typ: unix.RTN_UNICAST},                                                   // rmnet: default without a gateway (point to point)
		{family: unix.AF_INET, dst: "100.72.10.20", bits: 30, oif: rmnet, table: 1040, typ: unix.RTN_UNICAST},                    // its /30
		{family: unix.AF_INET, dst: "100.72.10.21", bits: 32, gw: "100.72.10.21", oif: rmnet, table: 254, typ: unix.RTN_UNICAST}, // main table
		{family: unix.AF_INET, dst: "127.0.0.0", bits: 8, oif: lo, table: 255, typ: unix.RTN_LOCAL},                              // local table
		{family: unix.AF_INET, dst: "192.168.1.23", bits: 32, oif: wlan, table: 255, typ: unix.RTN_LOCAL},                        // local table
		{family: unix.AF_INET, dst: "10.0.0.0", bits: 8, oif: 0, table: 1040, typ: unix.RTN_UNREACHABLE},                         // unreachable
		{family: unix.AF_INET, dst: "172.16.0.0", bits: 12, oif: lo, table: 97, typ: unix.RTN_UNICAST},                           // via lo
		{family: unix.AF_INET6, gw: "fe80::1", oif: wlan, table: 1030, typ: unix.RTN_UNICAST},
		{family: unix.AF_INET6, dst: "2001:db8:26:1::", bits: 64, oif: rmnet, table: 1040, typ: unix.RTN_UNICAST},
		{family: unix.AF_INET6, dst: "2000::", bits: 3, oif: rmnet, table: 1040, typ: unix.RTN_UNICAST},                        // shorter than /32
		{family: unix.AF_INET6, dst: "ff00::", bits: 8, oif: wlan, table: 1030, typ: unix.RTN_UNICAST},                         // multicast
		{family: unix.AF_INET6, dst: "2001:db8:99::1", bits: 128, oif: wlan, table: 1030, typ: unix.RTN_UNICAST, cloned: true}, // cache
	}
	var b []byte
	for _, r := range routes {
		b = append(b, r.bytes()...)
	}
	msgs, err := syscall.ParseNetlinkMessage(b)
	if err != nil {
		t.Fatal(err)
	}
	gws, onLink, err := ParseNetlinkRoutes(msgs, func(i int) bool { return i == lo })
	if err != nil {
		t.Fatal(err)
	}
	wantGW := []netip.Addr{netip.MustParseAddr("192.168.1.1"), netip.MustParseAddr("100.72.10.21"), netip.MustParseAddr("fe80::1")}
	wantOn := []netip.Prefix{netip.MustParsePrefix("192.168.1.0/24"), netip.MustParsePrefix("100.72.10.20/30"),
		netip.MustParsePrefix("2001:db8:26:1::/64")}
	if !reflect.DeepEqual(gws, wantGW) {
		t.Errorf("gateways %v, want %v", gws, wantGW)
	}
	if !reflect.DeepEqual(onLink, wantOn) {
		t.Errorf("on-link %v, want %v", onLink, wantOn)
	}
}

// The real tables of the CI container: the default gateway is found over
// netlink as it is in /proc/net/route.
func TestNetlinkRoutesFindTheDefaultGateway(t *testing.T) {
	procGW, _, err := systemRoutes()
	if err != nil {
		t.Fatal(err)
	}
	nlGW, _, err := netlinkRoutes()
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range procGW {
		found := false
		for _, n := range nlGW {
			found = found || n == g
		}
		if !found {
			t.Errorf("gateway %s of /proc/net/route not found over netlink (%v)", g, nlGW)
		}
	}
	ln, err := SystemLocalNetsAllTables()
	if err != nil || len(ln.Prefixes) == 0 {
		t.Fatalf("SystemLocalNetsAllTables: %+v %v", ln, err)
	}
}
