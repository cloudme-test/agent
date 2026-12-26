package netguard

import (
	"errors"
	"net/netip"
	"testing"
)

// v1.5: a carrier's NAT64 can use a network-specific prefix (RFC 6052 §2.2),
// not 64:ff9b::/96. Android names it (LinkProperties' NAT64 prefix), and the
// agent passes it as LocalNets.NAT64: an address in it carries an IPv4
// address, which gets every check an IPv4 target gets, as for 64:ff9b::/96.
// Without the prefix such an address is plain IPv6 (as before, on every
// platform).
func TestNetworkSpecificNAT64(t *testing.T) {
	nsp96 := netip.MustParsePrefix("2a0d:1111:6464::/96")
	nsp64 := netip.MustParsePrefix("2a0d:2222:6464:6464::/64")
	local := LocalNets{
		Prefixes: []netip.Prefix{netip.MustParsePrefix("45.76.10.0/24")},
		Gateways: []netip.Addr{netip.MustParseAddr("61.140.1.1")},
		NAT64:    []netip.Prefix{nsp96, nsp64},
	}
	g, err := New(Options{BlockedCIDRs: []string{"93.184.215.0/24"}, LocalNets: func() (LocalNets, error) { return local, nil }})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		addr string
		want Reason
	}{
		{"2a0d:1111:6464::a00:1", ReasonNAT64},     // 10.0.0.1
		{"2a0d:1111:6464::7f00:1", ReasonNAT64},    // 127.0.0.1
		{"2a0d:1111:6464::a9fe:a9fe", ReasonNAT64}, // 169.254.169.254
		{"2a0d:1111:6464::6440:1", ReasonNAT64},    // 100.64.0.1, CGNAT
		{"2a0d:1111:6464::5db8:d70e", ReasonBlocklist},
		{"2a0d:1111:6464::2d4c:a14", ReasonLocalSubnet},
		{"2a0d:1111:6464::3d8c:101", ReasonGateway},
		{"2a0d:2222:6464:6464:a:0:100:0", ReasonNAT64}, // 10.0.0.1 in a /64 prefix (the u octet skipped)
	} {
		a := netip.MustParseAddr(c.addr)
		err := g.Check(a)
		if got := reasonOf(t, err); got != c.want {
			t.Errorf("%s: reason %q, want %q", c.addr, got, c.want)
		}
		var b *BlockedError
		if errors.As(err, &b) && b.IP != a {
			t.Errorf("%s: error names %s", c.addr, b.IP)
		}
	}
	for _, s := range []string{"2a0d:1111:6464::808:808", "2a0d:2222:6464:6464:8:808:800:0"} {
		if err := g.Check(netip.MustParseAddr(s)); err != nil {
			t.Errorf("%s (8.8.8.8) blocked: %v", s, err)
		}
	}
	if !g.OwnNetwork(netip.MustParseAddr("2a0d:1111:6464::2d4c:a14")) {
		t.Error("an own-network IPv4 behind the NAT64 prefix is not the node's own network")
	}
	// Linux and the routers: nothing names a network-specific prefix.
	plain, err := New(Options{LocalNets: func() (LocalNets, error) { return LocalNets{}, nil }})
	if err != nil {
		t.Fatal(err)
	}
	if err := plain.Check(netip.MustParseAddr("2a0d:1111:6464::a00:1")); err != nil {
		t.Errorf("without a NAT64 prefix: %v", err)
	}
}

// An answer in the node's NAT64 prefix is what the IPv4 address in it is: a private one refuses the whole target, also when
// it is in the node's own network, and a fake one is a fake one. Only the guard knows the prefix.
func TestAnswersInTheNAT64Prefix(t *testing.T) {
	local := LocalNets{Prefixes: []netip.Prefix{netip.MustParsePrefix("192.168.1.0/24"), netip.MustParsePrefix("45.76.10.0/24")},
		NAT64: []netip.Prefix{netip.MustParsePrefix("2a0d:1111:6464::/96")}}
	g, err := New(Options{LocalNets: func() (LocalNets, error) { return local, nil }})
	if err != nil {
		t.Fatal(err)
	}
	for s, want := range map[string]AnswerClass{
		"2a0d:1111:6464::c0a8:101": AnswerNotGlobal, // 192.168.1.1
		"2a0d:1111:6464::c612:7":   AnswerFakeIP,    // 198.18.0.7
		"2a0d:1111:6464::808:808":  AnswerGlobal,    // 8.8.8.8
		"192.168.1.1":              AnswerNotGlobal,
		"2606:4700::1111":          AnswerGlobal,
	} {
		if got := AnswerClassOf(g, netip.MustParseAddr(s)); got != want {
			t.Errorf("%s: %d, want %d", s, got, want)
		}
	}
	if got := AnswerClassOf(struct{ Checker }{g}, netip.MustParseAddr("2a0d:1111:6464::c0a8:101")); got != AnswerGlobal {
		t.Errorf("a Checker that does not know the prefix: %d", got)
	}
	for _, c := range []struct{ private, want string }{
		{"2a0d:1111:6464::c0a8:101", string(ReasonNAT64)},
		{"2a0d:1111:6464::2d4c:a14", "1.1.1.1"}, // 45.76.10.20, a public address of the node's own network: left out
	} {
		a, err := Resolve(t.Context(), g, &fakeResolver{answers: [][]netip.Addr{addrs(c.private, "1.1.1.1")}}, "split.example", 0)
		got := a.String()
		if err != nil {
			got = string(reasonOf(t, err))
		}
		if got != c.want {
			t.Errorf("%s: %s, want %s", c.private, got, c.want)
		}
	}
}

func TestEmbedded4In(t *testing.T) {
	v4 := netip.MustParseAddr("192.0.2.33")
	for _, c := range []struct{ prefix, addr string }{ // RFC 6052 §2.4, the examples of its table
		{"2001:db8::/32", "2001:db8:c000:221::"},
		{"2001:db8:100::/40", "2001:db8:1c0:2:21::"},
		{"2001:db8:122::/48", "2001:db8:122:c000:2:2100::"},
		{"2001:db8:122:300::/56", "2001:db8:122:3c0:0:221::"},
		{"2001:db8:122:344::/64", "2001:db8:122:344:c0:2:2100:0"},
		{"2001:db8:122:344::/96", "2001:db8:122:344::192.0.2.33"},
	} {
		p, a := netip.MustParsePrefix(c.prefix), netip.MustParseAddr(c.addr)
		if got, ok := embedded4In(p, a); !ok || got != v4 {
			t.Errorf("%s in %s: %v %v", c.addr, c.prefix, got, ok)
		}
	}
	if _, ok := embedded4In(netip.MustParsePrefix("2001:db8::/80"), netip.MustParseAddr("2001:db8::1")); ok {
		t.Error("a /80 is no RFC 6052 prefix")
	}
	if _, ok := embedded4In(netip.MustParsePrefix("2001:db8::/96"), netip.MustParseAddr("2001:db9::1")); ok {
		t.Error("an address outside the prefix")
	}
}
