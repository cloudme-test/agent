//go:build darwin

package netguard

import (
	"errors"
	"net"
	"net/netip"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/net/route"
)

const (
	lo0, en0, en1, utun4, ppp0 = 1, 15, 16, 22, 30 // interface indexes of the tables below

	up     = syscall.RTF_UP
	gate   = syscall.RTF_UP | syscall.RTF_GATEWAY
	host   = syscall.RTF_UP | syscall.RTF_HOST
	scoped = 0x1000000 // RTF_IFSCOPE: the route of one interface, for sockets bound to it
	cloned = syscall.RTF_UP | syscall.RTF_HOST | syscall.RTF_WASCLONED
)

// entry is one route of a table: dst is a prefix, gw an address or "" for the
// interface itself.
type entry struct {
	dst, gw string
	index   int
	flags   int
}

func addrOf(t *testing.T, s string) route.Addr {
	t.Helper()
	a, err := netip.ParseAddr(s)
	if err != nil {
		t.Fatal(err)
	}
	if a.Is4() {
		return &route.Inet4Addr{IP: a.As4()}
	}
	return &route.Inet6Addr{IP: a.As16()}
}

// rib is the table as sysctl NET_RT_DUMP gives it.
func rib(t *testing.T, table []entry) []byte {
	t.Helper()
	var b []byte
	for _, e := range table {
		p := netip.MustParsePrefix(e.dst)
		m := route.RouteMessage{Version: syscall.RTM_VERSION, Type: syscall.RTM_GET, Flags: e.flags, Index: e.index,
			Addrs: make([]route.Addr, syscall.RTAX_NETMASK+1)}
		m.Addrs[syscall.RTAX_DST] = addrOf(t, p.Addr().String())
		m.Addrs[syscall.RTAX_GATEWAY] = &route.LinkAddr{Index: e.index}
		if e.gw != "" {
			m.Addrs[syscall.RTAX_GATEWAY] = addrOf(t, e.gw)
		}
		if e.flags&syscall.RTF_HOST == 0 {
			mask, _ := netip.AddrFromSlice(net.CIDRMask(p.Bits(), p.Addr().BitLen()))
			m.Addrs[syscall.RTAX_NETMASK] = addrOf(t, mask.String())
		}
		one, err := m.Marshal()
		if err != nil {
			t.Fatal(err)
		}
		b = append(b, one...)
	}
	return b
}

// A Mac at home with a WireGuard or OpenVPN tunnel (utun4) and a PPPoE line.
var (
	table4 = []entry{
		{"0.0.0.0/0", "192.168.1.1", en0, gate},
		{"0.0.0.0/0", "", utun4, up | scoped}, // the tunnel's own default route has no gateway
		{"127.0.0.0/8", "127.0.0.1", lo0, up},
		{"127.0.0.1/32", "127.0.0.1", lo0, host},
		{"192.168.1.0/24", "", en0, up},
		{"192.168.1.1/32", "", en0, cloned},
		{"203.0.113.0/28", "", en0, up},             // a second, public network on the same wire
		{"198.51.100.9/32", "10.8.0.2", ppp0, host}, // the peer of a point-to-point line
		{"100.64.0.0/10", "", utun4, up},            // shorter than /16: a tunnel's catch-all
		{"100.100.0.0/16", "", utun4, up},
		{"0.0.0.0/1", "10.8.0.1", utun4, gate},
		{"8.8.8.8/32", "", utun4, cloned},                 // a test target reached through the tunnel
		{"9.9.9.9/32", "192.168.1.1", en0, cloned | gate}, // the same through the router
		{"192.0.2.0/24", "127.0.0.1", lo0, up | syscall.RTF_REJECT},
		{"198.18.0.0/16", "", en0, up | syscall.RTF_BLACKHOLE},
		{"224.0.0.0/4", "", en0, up},
		{"255.255.255.255/32", "", en0, up},
	}
	table6 = []entry{
		{"::/0", "fe80::211:22ff:fe33:4455", en0, gate},
		{"::/0", "fe80::", utun4, gate | scoped},
		{"::1/128", "::1", lo0, host},
		{"fd12:3456:789a::/64", "", en0, up}, // the ULA network of the home router
		{"fd7a:115c:a1e0::/48", "", utun4, up},
		{"fc00::/7", "fe80::211:22ff:fe33:4455", en0, gate},
		{"2001:db8:77::/64", "", en0, up},
		{"2000::/3", "", utun4, up},
		{"2606:4700:4700::1111/128", "", utun4, cloned},
		{"fe80::/64", "", en0, up},
		{"ff02::/32", "", en0, up},
	}
)

func onLoopback(index int) bool { return index == lo0 }

var tunnels = map[int]bool{utun4: true, ppp0: true}

func fetchOf(t *testing.T, t4, t6 []entry) func(int, route.RIBType, int) ([]byte, error) {
	return func(af int, typ route.RIBType, _ int) ([]byte, error) {
		if typ != route.RIBTypeRoute {
			return nil, errors.New("not the routes")
		}
		if af == syscall.AF_INET {
			return rib(t, t4), nil
		}
		return rib(t, t6), nil
	}
}

func prefixes(s ...string) (out []netip.Prefix) {
	for _, p := range s {
		out = append(out, netip.MustParsePrefix(p))
	}
	return out
}

// TestRIBRoutes: a Mac with a VPN interface and a ULA network. The networks on
// its interfaces and every gateway are found; the VPN's catch-all routes and
// the host routes the system makes for each destination are not taken for
// networks of the machine, which would refuse public targets.
func TestRIBRoutes(t *testing.T) {
	gws, onLink, err := ribRoutes(fetchOf(t, table4, table6), onLoopback, pastTunnels(0, tunnels))
	if err != nil {
		t.Fatal(err)
	}
	if want := addrs("192.168.1.1", "10.8.0.1", "fe80::211:22ff:fe33:4455", "fe80::"); !slices.Equal(gws, want) {
		t.Errorf("gateways = %v, want %v", gws, want)
	}
	if want := prefixes("192.168.1.0/24", "203.0.113.0/28", "198.51.100.9/32", "100.100.0.0/16",
		"fd12:3456:789a::/64", "fd7a:115c:a1e0::/48", "2001:db8:77::/64", "fe80::/64"); !slices.Equal(onLink, want) {
		t.Errorf("on-link = %v\nwant      %v", onLink, want)
	}
	g, err := New(Options{LocalNets: func() (LocalNets, error) { return LocalNets{Prefixes: onLink, Gateways: gws}, nil }})
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range []string{"8.8.8.8", "9.9.9.9", "2606:4700:4700::1111"} {
		if err := g.Check(netip.MustParseAddr(a)); err != nil {
			t.Errorf("a public target behind the VPN: %v", err)
		}
	}
	for _, a := range []string{"192.168.1.7", "fd12:3456:789a::5", "fd7a:115c:a1e0::1", "10.8.0.1", "100.100.3.4"} {
		if g.Check(netip.MustParseAddr(a)) == nil {
			t.Errorf("%s, an address of the owner's networks, is allowed", a)
		}
	}
}

// TestRIBRoutesFailClosed: whatever keeps a table from being read is an error,
// for either family; "no routes" is never taken for "no local networks".
func TestRIBRoutesFailClosed(t *testing.T) {
	good := map[int][]byte{syscall.AF_INET: rib(t, table4), syscall.AF_INET6: rib(t, table6)}
	badMask := rib(t, table4[4:5])
	i := slices.Index(badMask, 255)
	badMask[i+1] = 0 // 255.0.255.0
	oldVersion := slices.Clone(good[syscall.AF_INET])
	for i := 0; i < len(oldVersion); i += int(oldVersion[i]) | int(oldVersion[i+1])<<8 {
		oldVersion[i+2]++
	}
	for _, af := range []int{syscall.AF_INET, syscall.AF_INET6} {
		for name, bad := range map[string]struct {
			b   []byte
			err error
		}{
			"refused":           {nil, syscall.EPERM},
			"empty":             {nil, nil},
			"cut short":         {good[af][:len(good[af])-900], nil},
			"unknown version":   {oldVersion, nil},
			"mask with a hole":  {badMask, nil},
			"message length 0":  {make([]byte, 200), nil},
			"no route messages": {ifaceOnly(t), nil},
		} {
			fetch := func(a int, _ route.RIBType, _ int) ([]byte, error) {
				if a == af {
					return bad.b, bad.err
				}
				return good[a], nil
			}
			if gws, onLink, err := ribRoutes(fetch, onLoopback, pastTunnels(0, tunnels)); err == nil {
				t.Errorf("family %d, %s: %v %v, want an error", af, name, gws, onLink)
			}
			ln, err := systemLocalNets(func() ([]netip.Addr, []netip.Prefix, error) {
				return ribRoutes(fetch, onLoopback, pastTunnels(0, tunnels))
			})
			g, nerr := New(Options{LocalNets: func() (LocalNets, error) { return ln, err }})
			if nerr != nil {
				t.Fatal(nerr)
			}
			if r := reasonOf(t, g.Check(netip.MustParseAddr("8.8.8.8"))); r != ReasonLocalUnknown {
				t.Errorf("family %d, %s: a public target gives %q, want %q", af, name, r, ReasonLocalUnknown)
			}
		}
	}
}

// ifaceOnly is a dump without any route in it: the interface list.
func ifaceOnly(t *testing.T) []byte {
	b, err := route.FetchRIB(syscall.AF_UNSPEC, route.RIBTypeInterface, 0)
	if err != nil || len(b) == 0 {
		t.Fatalf("interface list: %d bytes, %v", len(b), err)
	}
	return b
}

// TestLocalCacheAfterAPause: a Mac that slept, or had nothing to do, may be in
// another network. The first check after that already knows the new one; with a
// value that is only a little old Get does not wait.
func TestLocalCacheAfterAPause(t *testing.T) {
	start := time.Now()
	now, network := start, "45.76.10.0/24"
	c := NewLocalCache(func() (LocalNets, error) { return LocalNets{Prefixes: prefixes(network)}, nil }, 30*time.Second)
	c.now = func() time.Time { return now }
	g, err := New(Options{Local: c})
	if err != nil {
		t.Fatal(err)
	}
	oldNet, newNet := netip.MustParseAddr("45.76.10.7"), netip.MustParseAddr("203.0.114.7")
	network = "203.0.114.0/24"
	now = start.Add(59 * time.Second)
	c.mu.Lock()
	c.refreshing = true // a refresh under way that does not end
	c.mu.Unlock()
	if g.Check(oldNet) == nil {
		t.Fatal("Get waited for a value that is not two TTLs old")
	}
	// Eight hours by the wall clock; the monotonic clock stood still.
	now = start.Round(-1).Add(8 * time.Hour)
	if err := g.Check(newNet); reasonOf(t, err) != ReasonLocalSubnet {
		t.Fatalf("the network the Mac woke up in: %v", err)
	}
	if err := g.Check(oldNet); err != nil {
		t.Fatalf("the network it left: %v", err)
	}
}

// TestSystemLocalNets compares what the agent reads on this machine with
// netstat, the system's own program: every gateway and every on-link network
// netstat shows is known and refused, and so is every interface address.
func TestSystemLocalNets(t *testing.T) {
	ln, err := SystemLocalNets()
	if err != nil {
		t.Fatal(err)
	}
	if len(ln.Gateways) == 0 {
		t.Fatal("no gateway found")
	}
	g, err := New(Options{})
	if err != nil {
		t.Fatal(err)
	}
	covered := func(a netip.Addr) bool {
		return slices.ContainsFunc(ln.Prefixes, func(p netip.Prefix) bool { return p.Contains(a) })
	}
	ifs, err := net.Interfaces()
	if err != nil {
		t.Fatal(err)
	}
	var ifAddrs []net.Addr
	for _, ifc := range ifs {
		if ifc.Flags&net.FlagUp == 0 {
			continue
		}
		a, err := ifc.Addrs()
		if err != nil {
			t.Fatal(err)
		}
		ifAddrs = append(ifAddrs, a...)
	}
	for _, a := range ifAddrs {
		ip, _ := netip.AddrFromSlice(a.(*net.IPNet).IP)
		if ip = ip.Unmap(); !covered(ip) || !slices.Contains(ln.Addrs, ip) || g.Check(ip) == nil {
			t.Errorf("interface address %s: covered %v, in Addrs %v, Check %v", ip, covered(ip), slices.Contains(ln.Addrs, ip), g.Check(ip))
		}
	}
	// -l: Destination Gateway RT_IFA Flags ... Netif [Expire], in full length.
	gateways, networks := 0, 0
	for _, fam := range []string{"inet", "inet6"} {
		out, err := exec.Command("/usr/sbin/netstat", "-rnl", "-f", fam).Output()
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(out), "\n") {
			f := netstatFields(line)
			if f == nil {
				continue
			}
			gw, _, _ := strings.Cut(f[1], "%")
			if a, err := netip.ParseAddr(gw); err == nil && strings.Contains(f[3], "G") {
				gateways++
				if !slices.Contains(ln.Gateways, a) || g.Check(a) == nil {
					t.Errorf("gateway %s of %q: known %v, Check %v", a, line, slices.Contains(ln.Gateways, a), g.Check(a))
				}
				continue
			}
			p, ok := netstatPrefix(f[0])
			if !ok || p.Bits() < minOnLink(p) || p.Addr().IsMulticast() || strings.ContainsAny(f[3], "WRBb") || f[7] == "lo0" ||
				f[0] == "255.255.255.255/32" {
				continue
			}
			networks++
			if !slices.Contains(ln.Prefixes, p) {
				t.Errorf("on-link network %s of %q is not in %v", p, line, ln.Prefixes)
			}
		}
	}
	t.Logf("netstat shows %d gateways and %d on-link networks; read: gateways %v, networks %v", gateways, networks, ln.Gateways, ln.Prefixes)
	if gateways == 0 || networks == 0 {
		t.Error("nothing to compare in what netstat printed")
	}
}

// netstatFields are the columns of a line of "netstat -rnl": Destination, Gateway,
// RT_IFA, Flags, Refs, Use, Mtu, Netif and perhaps Expire. RT_IFA is blank for a
// route without an address of its own; nil: no route.
func netstatFields(line string) []string {
	f := strings.Fields(line)
	if len(f) >= 7 && strings.HasPrefix(f[2], "U") && strings.Trim(f[3], "0123456789") == "" {
		f = slices.Insert(f, 2, "")
	}
	if len(f) < 8 || !strings.HasPrefix(f[3], "U") {
		return nil
	}
	return f
}

func TestNetstatFields(t *testing.T) {
	for line, want := range map[string]string{
		"10.1.2/24          link#15            192.0.2.7          UCS                   0        0   1500          en0      !":   "UCS en0",
		"100.64/10          link#22                               UCS                   0        0   1280        utun4":          "UCS utun4",
		"default            192.0.2.1          192.0.2.7          UGScg               100        0   1500          en0":          "UGScg en0",
		"Destination        Gateway            RT_IFA             Flags                Refs      Use    Mtu        Netif Expire": "",
		"Internet:": "", "": "",
	} {
		got := ""
		if f := netstatFields(line); f != nil {
			got = f[3] + " " + f[7]
		}
		if got != want {
			t.Errorf("%q: %q, want %q", line, got, want)
		}
	}
}

// netstatPrefix reads netstat's short forms: "192.168.1" is 192.168.1.0/24,
// "100.64/10" has a length, a full address without one is a host.
func netstatPrefix(s string) (netip.Prefix, bool) {
	addr, length, has := strings.Cut(s, "/")
	addr, _, _ = strings.Cut(addr, "%")
	bits := 128
	if !strings.Contains(addr, ":") {
		n := strings.Count(addr, ".") + 1
		bits = 8 * n
		addr += strings.Repeat(".0", 4-n)
	}
	if has {
		var err error
		if bits, err = strconv.Atoi(length); err != nil {
			return netip.Prefix{}, false
		}
	}
	a, err := netip.ParseAddr(addr)
	return netip.PrefixFrom(a, bits), err == nil
}

// A refresh that began before the Mac slept ends after the networks were read
// anew: what it read is of the network the Mac has left.
func TestLocalCacheDropsARefreshFromBeforeTheSleep(t *testing.T) {
	start := time.Now()
	var mu sync.Mutex
	now, network := start, "45.76.10.0/24"
	set := func(at time.Time, n string) { mu.Lock(); defer mu.Unlock(); now, network = at, n }
	hold, reading := make(chan struct{}), make(chan struct{})
	reads := 0
	c := NewLocalCache(func() (LocalNets, error) {
		mu.Lock()
		reads++
		n, second := network, reads == 2
		mu.Unlock()
		if second { // the refresh: it has read, and the Mac goes to sleep
			close(reading)
			<-hold
		}
		return LocalNets{Prefixes: prefixes(n)}, nil
	}, 30*time.Second)
	c.now = func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	get := func() string {
		ln, err := c.Get()
		if err != nil || len(ln.Prefixes) != 1 {
			t.Fatal(ln, err)
		}
		return ln.Prefixes[0].String()
	}
	get()
	set(start.Add(31*time.Second), "45.76.10.0/24")
	get()
	<-reading
	set(start.Round(-1).Add(8*time.Hour), "203.0.114.0/24")
	if n := get(); n != "203.0.114.0/24" {
		t.Fatalf("after waking up: %s", n)
	}
	close(hold)
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		c.mu.Lock()
		over := !c.refreshing
		c.mu.Unlock()
		if over {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the refresh does not end")
		}
	}
	if n := get(); n != "203.0.114.0/24" {
		t.Fatalf("after the old refresh: %s", n)
	}
	set(start.Round(-1).Add(8*time.Hour+31*time.Second), "198.51.100.0/24") // refreshes go on
	for end := time.Now().Add(5 * time.Second); get() != "198.51.100.0/24"; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("no refresh any more")
		}
	}
}

// With the option to use the Mac's own line a public address a VPN takes to itself
// is no network of the machine: the tests do not go by the VPN. Everything else
// stays what it was, and without the option all of it.
func TestRoutesPastAVPN(t *testing.T) {
	t4 := append(slices.Clone(table4),
		entry{"45.76.20.0/24", "", utun4, up},   // a public network the VPN routes
		entry{"45.76.21.9/32", "", utun4, host}, // one server
		entry{"45.76.22.0/24", "", en0, up},     // the line's own
		entry{"45.76.23.0/24", "", en1, up},     // another network the Mac is in
		entry{"10.20.0.0/16", "", utun4, up},    // a company's, private
		entry{"0.0.0.0/2", "", utun4, up})       // everything, in pieces
	t6 := append(slices.Clone(table6), entry{"2606:4700:77::/48", "", utun4, up})
	nets := func(line int) []netip.Prefix {
		_, onLink, err := ribRoutes(fetchOf(t, t4, t6), onLoopback, pastTunnels(line, tunnels))
		if err != nil {
			t.Fatal(err)
		}
		return onLink
	}
	off, on := nets(0), nets(en0)
	var gone []string
	for _, p := range off {
		if !slices.Contains(on, p) {
			gone = append(gone, p.String())
		}
	}
	slices.Sort(gone)
	if want := []string{"2606:4700:77::/48", "45.76.20.0/24", "45.76.21.9/32"}; !slices.Equal(gone, want) {
		t.Errorf("open with the option: %v, want %v", gone, want)
	}
	for _, p := range on {
		if !slices.Contains(off, p) {
			t.Errorf("%s is new with the option", p)
		}
	}
	for _, p := range prefixes("45.76.22.0/24", "45.76.23.0/24", "10.20.0.0/16", "100.100.0.0/16", "fd7a:115c:a1e0::/48", "192.168.1.0/24") {
		if !slices.Contains(on, p) {
			t.Errorf("%s is open with the option", p)
		}
	}
}
