package netguard

import (
	"errors"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"
)

func noLocal() (LocalNets, error) { return LocalNets{}, nil }

func newTestGuard(t *testing.T, blocked ...string) *Guard {
	t.Helper()
	g, err := New(Options{BlockedCIDRs: blocked, LocalNets: noLocal})
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func addrs(ss ...string) []netip.Addr {
	out := make([]netip.Addr, len(ss))
	for i, s := range ss {
		out[i] = netip.MustParseAddr(s)
	}
	return out
}

func reasonOf(t *testing.T, err error) Reason {
	t.Helper()
	var b *BlockedError
	if !errors.As(err, &b) {
		t.Fatalf("want *BlockedError, got %v", err)
	}
	return b.Reason
}

// TestMustBlockLiterals is the literal part of the "must block" suite.
func TestMustBlockLiterals(t *testing.T) {
	g := newTestGuard(t)
	cases := []struct {
		addr string
		want Reason
	}{
		// unspecified, loopback, private, CGNAT, link-local
		{"0.0.0.0", ReasonUnspecified},
		{"0.1.2.3", ReasonUnspecified},
		{"::", ReasonUnspecified},
		{"127.0.0.1", ReasonLoopback},
		{"127.255.255.254", ReasonLoopback},
		{"::1", ReasonLoopback},
		{"10.0.0.1", ReasonPrivate},
		{"172.16.0.1", ReasonPrivate},
		{"172.31.255.255", ReasonPrivate},
		{"192.168.1.1", ReasonPrivate},
		{"100.64.0.1", ReasonCGNAT},
		{"100.127.255.255", ReasonCGNAT},
		{"169.254.1.1", ReasonLinkLocal},
		{"fe80::1", ReasonLinkLocal},
		// multicast, broadcast, reserved
		{"224.0.0.1", ReasonMulticast},
		{"239.255.255.250", ReasonMulticast},
		{"ff02::1", ReasonMulticast},
		{"255.255.255.255", ReasonReserved},
		{"240.0.0.1", ReasonReserved},
		{"192.0.0.8", ReasonReserved},
		{"192.0.2.1", ReasonReserved},
		{"198.18.0.1", ReasonReserved},
		{"198.51.100.1", ReasonReserved},
		{"203.0.113.1", ReasonReserved},
		{"192.88.99.1", ReasonReserved},
		{"2001:db8::1", ReasonReserved},
		{"3fff::1", ReasonReserved},
		{"2001::1", ReasonReserved},      // Teredo
		{"100::1", ReasonReserved},       // discard prefix, outside 2000::/3
		{"fec0::1", ReasonReserved},      // deprecated site-local
		{"::7f00:1", ReasonReserved},     // IPv4-compatible ::/96 (deprecated)
		{"::a00:1", ReasonReserved},      // ::/96 carrying 10.0.0.1
		{"::808:808", ReasonReserved},    // ::/96 carrying a public address: still blocked
		{"64:ff9b:1::1", ReasonReserved}, // local-use NAT64
		// IPv6 ULA
		{"fd00::1", ReasonULA},
		{"fc00::1", ReasonULA},
		// IPv4-mapped IPv6: always blocked, even for public IPv4
		{"::ffff:127.0.0.1", ReasonIPv4Mapped},
		{"::ffff:7f00:1", ReasonIPv4Mapped},
		{"::ffff:10.0.0.1", ReasonIPv4Mapped},
		{"::ffff:169.254.169.254", ReasonIPv4Mapped},
		{"::ffff:1.1.1.1", ReasonIPv4Mapped},
		// NAT64 / 6to4 wrapping a blocked IPv4 address
		{"64:ff9b::7f00:1", ReasonNAT64},
		{"64:ff9b::a00:1", ReasonNAT64},
		{"64:ff9b::c0a8:101", ReasonNAT64},  // 192.168.1.1
		{"64:ff9b::a9fe:a9fe", ReasonNAT64}, // 169.254.169.254
		{"fec0::1:2", ReasonReserved},       // site-local fec0::/10
		{"2002:7f00:1::1", Reason6to4},
		{"2002:c0a8:101::1", Reason6to4},
		// cloud metadata
		{"169.254.169.254", ReasonMetadata},
		{"169.254.170.2", ReasonMetadata},
		{"169.254.0.23", ReasonMetadata},
		{"100.100.100.200", ReasonMetadata},
		{"168.63.129.16", ReasonMetadata},
		{"192.0.0.192", ReasonMetadata},
		{"fd00:ec2::254", ReasonMetadata},
		{"fd20:ce::254", ReasonMetadata},
	}
	for _, c := range cases {
		a := netip.MustParseAddr(c.addr)
		err := g.Check(a)
		if err == nil {
			t.Errorf("%s: allowed, want blocked (%s)", c.addr, c.want)
			continue
		}
		if got := reasonOf(t, err); got != c.want {
			t.Errorf("%s: reason %s, want %s", c.addr, got, c.want)
		}
	}
}

func TestAllowsPublicAddresses(t *testing.T) {
	g := newTestGuard(t)
	for _, s := range []string{"1.1.1.1", "8.8.8.8", "114.114.114.114", "223.5.5.5", "9.9.9.9",
		"2606:4700:4700::1111", "2400:3200::1", "2001:4860:4860::8888",
		"64:ff9b::808:808", // NAT64 for 8.8.8.8
		"2002:808:808::1",  // 6to4 for 8.8.8.8
		"2001:4:112::1",    // AS112, inside 2001::/23 but globally reachable
	} {
		if err := g.Check(netip.MustParseAddr(s)); err != nil {
			t.Errorf("%s blocked: %v", s, err)
		}
	}
}

func TestZoneIsBlocked(t *testing.T) {
	g := newTestGuard(t)
	err := g.Check(netip.MustParseAddr("fe80::1%eth0"))
	if got := reasonOf(t, err); got != ReasonZone {
		t.Fatalf("reason %s, want zone", got)
	}
	if got := reasonOf(t, g.Check(netip.Addr{})); got != ReasonInvalid {
		t.Fatalf("zero Addr: reason %s, want invalid", got)
	}
}

func TestCenterBlocklist(t *testing.T) {
	// " 1.1.1.1 " and the /64 are the shapes the gateway uses for the node's
	// own public IPv4 and IPv6 /64.
	g := newTestGuard(t, "8.8.8.0/24", " 1.1.1.1 ", "2606:4700::/32", "2a01:4f8:1:2::/64")
	for _, s := range []string{"8.8.8.8", "8.8.8.255", "1.1.1.1", "2606:4700:4700::1111", "2a01:4f8:1:2::99"} {
		if got := reasonOf(t, g.Check(netip.MustParseAddr(s))); got != ReasonBlocklist {
			t.Errorf("%s: reason %s, want blocklist", s, got)
		}
	}
	for _, s := range []string{"8.8.9.1", "1.1.1.2", "2001:4860::1", "2a01:4f8:1:3::1"} {
		if err := g.Check(netip.MustParseAddr(s)); err != nil {
			t.Errorf("%s blocked: %v", s, err)
		}
	}
	if _, err := New(Options{BlockedCIDRs: []string{"8.8.8.0/33"}}); err == nil {
		t.Error("invalid blocklist entry must be an error")
	}
	if _, err := New(Options{BlockedCIDRs: []string{"not-an-ip"}}); err == nil {
		t.Error("invalid blocklist entry must be an error")
	}
}

// TestBlocklistIPv4MappedEntries: an entry written as an IPv4-mapped IPv6
// address or prefix blocks the IPv4 addresses it names. Checks see targets
// unmapped, so a mapped entry kept as it is would never match anything.
func TestBlocklistIPv4MappedEntries(t *testing.T) {
	g := newTestGuard(t, "::ffff:93.184.215.14", "::ffff:93.184.216.0/120", "::ffff:151.101.0.0/118", " ::FFFF:5.6.7.8 ")
	for _, s := range []string{"93.184.215.14", "93.184.216.0", "93.184.216.255", "151.101.1.1", "151.101.3.255", "5.6.7.8"} {
		if got := reasonOf(t, g.Check(netip.MustParseAddr(s))); got != ReasonBlocklist {
			t.Errorf("%s: reason %s, want blocklist", s, got)
		}
	}
	for _, s := range []string{"93.184.215.15", "93.184.217.1", "151.101.4.1", "5.6.7.9", "2606:4700::1111"} {
		if err := g.Check(netip.MustParseAddr(s)); err != nil {
			t.Errorf("%s blocked: %v", s, err)
		}
	}
	// The whole mapped range is every IPv4 address.
	all := newTestGuard(t, "::ffff:0:0/96")
	if got := reasonOf(t, all.Check(netip.MustParseAddr("8.8.8.8"))); got != ReasonBlocklist {
		t.Errorf("::ffff:0:0/96 does not block 8.8.8.8: %s", got)
	}
	// A mapped prefix shorter than /96 is no IPv4 prefix: an error, like any
	// entry that cannot be used (the caller must not run with a partial list).
	for _, bad := range []string{"::ffff:10.0.0.0/95", "::ffff:10.0.0.0/64", "::ffff:10.0.0.0/0", "::ffff:10.0.0.0/129"} {
		if _, err := New(Options{BlockedCIDRs: []string{bad}, LocalNets: noLocal}); err == nil {
			t.Errorf("%q must be an error", bad)
		}
	}
	// An IPv6 entry that is not a mapped one stays IPv6.
	v6 := newTestGuard(t, "2606:4700::/32")
	if err := v6.Check(netip.MustParseAddr("8.8.8.8")); err != nil {
		t.Errorf("IPv6 entries must not block IPv4 targets: %v", err)
	}
}

func TestLocalSubnetsAndGateways(t *testing.T) {
	local := LocalNets{
		Prefixes: []netip.Prefix{
			netip.MustParsePrefix("45.76.10.0/24"), // public LAN-side subnet of a server
			netip.MustParsePrefix("2a05:f480:1000::/64"),
		},
		Gateways: []netip.Addr{
			netip.MustParseAddr("61.140.1.1"), // gateway outside every subnet (e.g. /32 setups)
			netip.MustParseAddr("2a05:f480:2000::1"),
		},
	}
	g, err := New(Options{LocalNets: func() (LocalNets, error) { return local, nil }})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		addr string
		want Reason
	}{
		{"45.76.10.1", ReasonLocalSubnet},
		{"45.76.10.254", ReasonLocalSubnet},
		{"2a05:f480:1000::99", ReasonLocalSubnet},
		{"61.140.1.1", ReasonGateway},
		{"2a05:f480:2000::1", ReasonGateway},
	} {
		if got := reasonOf(t, g.Check(netip.MustParseAddr(c.addr))); got != c.want {
			t.Errorf("%s: reason %s, want %s", c.addr, got, c.want)
		}
	}
	for _, s := range []string{"45.76.11.1", "61.140.1.2", "2a05:f480:1001::1"} {
		if err := g.Check(netip.MustParseAddr(s)); err != nil {
			t.Errorf("%s blocked: %v", s, err)
		}
	}
}

func TestLocalNetsErrorFailsClosed(t *testing.T) {
	g, err := New(Options{LocalNets: func() (LocalNets, error) { return LocalNets{}, errors.New("no netlink") }})
	if err != nil {
		t.Fatal(err)
	}
	if got := reasonOf(t, g.Check(netip.MustParseAddr("8.8.8.8"))); got != ReasonLocalUnknown {
		t.Fatalf("reason %s, want %s", got, ReasonLocalUnknown)
	}
}

// TestEmbeddedIPv4GetsDynamicChecks: a NAT64 or 6to4 address that wraps a
// public IPv4 address passes the fixed rules, but the wrapped address must
// still pass the center blocklist, the node's subnets and its gateways. The
// error names the IPv6 address asked for.
func TestEmbeddedIPv4GetsDynamicChecks(t *testing.T) {
	local := LocalNets{
		Prefixes: []netip.Prefix{netip.MustParsePrefix("45.76.10.0/24")},
		Gateways: []netip.Addr{netip.MustParseAddr("61.140.1.1")},
	}
	g, err := New(Options{BlockedCIDRs: []string{"93.184.215.0/24"}, LocalNets: func() (LocalNets, error) { return local, nil }})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		addr string
		want Reason
	}{
		{"64:ff9b::5db8:d70e", ReasonBlocklist}, // 93.184.215.14
		{"2002:5db8:d70e::1", ReasonBlocklist},
		{"64:ff9b::2d4c:a14", ReasonLocalSubnet}, // 45.76.10.20
		{"2002:2d4c:a14::1", ReasonLocalSubnet},
		{"64:ff9b::3d8c:101", ReasonGateway}, // 61.140.1.1
		{"2002:3d8c:101::1", ReasonGateway},
	} {
		a := netip.MustParseAddr(c.addr)
		err := g.Check(a)
		if got := reasonOf(t, err); got != c.want {
			t.Errorf("%s: reason %s, want %s", c.addr, got, c.want)
		}
		var b *BlockedError
		if errors.As(err, &b) && b.IP != a {
			t.Errorf("%s: error names %s, want the address asked for", c.addr, b.IP)
		}
	}
	for _, s := range []string{"64:ff9b::808:808", "2002:808:808::1"} {
		if err := g.Check(netip.MustParseAddr(s)); err != nil {
			t.Errorf("%s blocked: %v", s, err)
		}
	}
	if v4, r, ok := Embedded4(netip.MustParseAddr("64:ff9b::a00:1")); !ok || v4 != netip.MustParseAddr("10.0.0.1") || r != ReasonNAT64 {
		t.Fatalf("Embedded4 = %v %s %v", v4, r, ok)
	}
	if _, _, ok := Embedded4(netip.MustParseAddr("2606:4700::1")); ok {
		t.Fatal("plain IPv6 has no embedded IPv4")
	}
}

// TestLocalCacheRefreshesInBackground: only the first Get waits for the
// reader; a stale cache returns the old value at once and refreshes in the
// background (never re-read /proc while a probe times a connection), one
// refresh at a time; a failed refresh fails closed.
func TestLocalCacheRefreshesInBackground(t *testing.T) {
	var calls atomic.Int32
	release := make(chan struct{})
	fn := func() (LocalNets, error) {
		if calls.Add(1) == 2 {
			<-release // the background refresh is slow and then fails
			return LocalNets{}, errors.New("route table gone")
		}
		return LocalNets{Prefixes: []netip.Prefix{netip.MustParsePrefix("45.76.10.0/24")}}, nil
	}
	c := NewLocalCache(fn, time.Minute)
	var clock atomic.Int64
	clock.Store(time.Now().UnixNano())
	c.now = func() time.Time { return time.Unix(0, clock.Load()) }
	if ln, err := c.Get(); err != nil || len(ln.Prefixes) != 1 {
		t.Fatalf("first Get = %v, %v", ln, err)
	}
	clock.Add(int64(90 * time.Second))
	// The refresh this Get starts blocks until release is closed: a Get that waited for it would not return at all,
	// so whether it returns is the check, not how fast (a 50 ms bound failed nothing and could fail a busy host). The
	// 5 s only bounds the hang.
	type got struct {
		ln  LocalNets
		err error
	}
	done := make(chan got, 1)
	go func() { ln, err := c.Get(); done <- got{ln, err} }()
	select {
	case g := <-done:
		if g.err != nil || len(g.ln.Prefixes) != 1 {
			t.Fatalf("stale Get = %v, %v; want the cached value", g.ln, g.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("stale Get waited for the background refresh; want the cached value at once")
	}
	c.Get() // a refresh is already running: no second one
	close(release)
	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, err := c.Get(); err != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the background refresh result was never stored")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if n := calls.Load(); n != 2 {
		t.Fatalf("reader called %d times, want 2", n)
	}
	p := NewLocalCache(func() (LocalNets, error) { panic("boom") }, time.Minute)
	if _, err := p.Get(); err == nil {
		t.Fatal("a panicking reader must fail closed")
	}
}

func TestParseNumericIPv4(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"2130706433", "127.0.0.1"},
		{"017700000001", "127.0.0.1"},
		{"0x7f000001", "127.0.0.1"},
		{"0X7F000001", "127.0.0.1"},
		{"0x7f.0.0.1", "127.0.0.1"},
		{"0177.0.0.1", "127.0.0.1"},
		{"127.1", "127.0.0.1"},
		{"127.0.1", "127.0.0.1"},
		{"0x7f.1", "127.0.0.1"},
		{"0177.1", "127.0.0.1"},
		{"127.0.0.1.", "127.0.0.1"},
		{"167772161", "10.0.0.1"},
		{"012.0.0.1", "10.0.0.1"},
		{"0xa.0.0.1", "10.0.0.1"},
		{"3232235777", "192.168.1.1"},
		{"0xc0a80101", "192.168.1.1"},
		{"0300.0250.1.1", "192.168.1.1"},
		{"2852039166", "169.254.169.254"},
		{"0xa9fea9fe", "169.254.169.254"},
		{"0251.0376.0251.0376", "169.254.169.254"},
		{"0", "0.0.0.0"},
		{"0x0", "0.0.0.0"},
		{"192.0.2.4", "192.0.2.4"},
	}
	for _, c := range cases {
		a, ok := ParseNumericIPv4(c.in)
		if !ok || a.String() != c.want {
			t.Errorf("ParseNumericIPv4(%q) = %v, %v; want %s", c.in, a, ok, c.want)
		}
	}
	for _, s := range []string{"", "example.com", "192.0.2.4.5", "256.1.1.1", "1.256.1.1", "1.2.65536",
		"4294967296", "08.0.0.1", "0x1g", "1..2", "a.b.c.d", "192.0.2.-4", "+192.0.2.4"} {
		if a, ok := ParseNumericIPv4(s); ok {
			t.Errorf("ParseNumericIPv4(%q) = %v, want not numeric", s, a)
		}
	}
}

func TestBlockedErrorMessage(t *testing.T) {
	e := &BlockedError{Host: "0x7f.1", IP: netip.MustParseAddr("127.0.0.1"), Reason: ReasonNumericHost}
	if got, want := e.Error(), `netguard: blocked 127.0.0.1 ("0x7f.1"): numeric_host`; got != want {
		t.Fatalf("Error() = %q, want %q", got, want)
	}
	if !IsBlocked(e) || IsBlocked(errors.New("x")) {
		t.Fatal("IsBlocked wrong")
	}
}
