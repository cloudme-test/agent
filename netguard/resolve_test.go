package netguard

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync"
	"testing"
	"time"
)

// fakeResolver returns answers[i] on the i-th call (the last one repeats).
type fakeResolver struct {
	mu       sync.Mutex
	answers  [][]netip.Addr
	err      error
	calls    int
	networks []string
}

func (f *fakeResolver) LookupNetIP(_ context.Context, network, _ string) ([]netip.Addr, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.networks = append(f.networks, network)
	i := f.calls
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	if i >= len(f.answers) {
		i = len(f.answers) - 1
	}
	return f.answers[i], nil
}

func TestResolveNumericHostsAreBlocked(t *testing.T) {
	g := newTestGuard(t)
	r := &fakeResolver{answers: [][]netip.Addr{addrs("1.1.1.1")}}
	for _, h := range []string{"2130706433", "017700000001", "0x7f000001", "0177.0.0.1", "127.1",
		"0x7f.1", "127.0.0.1.", "167772161", "0xa9fea9fe", "2852039166", "0", "16843009" /* 1.1.1.1 */} {
		_, err := Resolve(context.Background(), g, r, h, 0)
		if got := reasonOf(t, err); got != ReasonNumericHost {
			t.Errorf("%s: reason %s, want numeric_host", h, got)
		}
	}
	if r.calls != 0 {
		t.Fatalf("numeric hosts must never reach DNS, got %d lookups", r.calls)
	}
}

func TestResolveLiterals(t *testing.T) {
	g := newTestGuard(t)
	r := &fakeResolver{answers: [][]netip.Addr{addrs("1.1.1.1")}}
	ctx := context.Background()
	for h, want := range map[string]Reason{
		"0.0.0.0":                  ReasonUnspecified,
		"[::]":                     ReasonUnspecified,
		"::":                       ReasonUnspecified,
		"[::1]":                    ReasonLoopback,
		"::ffff:127.0.0.1":         ReasonIPv4Mapped,
		"[::ffff:7f00:1]":          ReasonIPv4Mapped,
		"[::ffff:169.254.169.254]": ReasonIPv4Mapped,
		"169.254.169.254":          ReasonMetadata,
		"fe80::1%eth0":             ReasonZone,
		"[]":                       ReasonInvalid,
	} {
		_, err := Resolve(ctx, g, r, h, 0)
		if got := reasonOf(t, err); got != want {
			t.Errorf("%s: reason %s, want %s", h, got, want)
		}
	}
	a, err := Resolve(ctx, g, r, "[2606:4700:4700::1111]", 0)
	if err != nil || a != netip.MustParseAddr("2606:4700:4700::1111") {
		t.Fatalf("bracketed public IPv6 = %v, %v", a, err)
	}
	if _, err := Resolve(ctx, g, r, "1.1.1.1", 6); err == nil {
		t.Fatal("IPv4 literal with family 6 must fail")
	} else {
		var re *ResolveError
		if !errors.As(err, &re) {
			t.Fatalf("want *ResolveError, got %v", err)
		}
	}
	if r.calls != 0 {
		t.Fatalf("literals must not reach DNS, got %d lookups", r.calls)
	}
}

// TestResolveRebinding: the name answers a public address first and a private
// one afterwards. Resolve asks DNS once, returns the public address, and the
// Control hook refuses the private one if anything tried to connect to it.
func TestResolveRebinding(t *testing.T) {
	g := newTestGuard(t)
	r := &fakeResolver{answers: [][]netip.Addr{addrs("93.184.215.14"), addrs("10.0.0.5")}}
	a, err := Resolve(context.Background(), g, r, "rebind.example", 4)
	if err != nil || a != netip.MustParseAddr("93.184.215.14") {
		t.Fatalf("Resolve = %v, %v", a, err)
	}
	if r.calls != 1 {
		t.Fatalf("lookups = %d, want exactly 1", r.calls)
	}
	ctl := Control(g)
	if err := ctl("tcp4", "10.0.0.5:80", nil); reasonOf(t, err) != ReasonPrivate {
		t.Fatalf("Control must refuse the rebound address, got %v", err)
	}
	if err := ctl("tcp4", "93.184.215.14:80", nil); err != nil {
		t.Fatalf("Control refused the checked address: %v", err)
	}
	if err := ctl("tcp4", "93.184.215.14:0", nil); reasonOf(t, err) != ReasonInvalid {
		t.Fatalf("Control must refuse port 0, got %v", err)
	}
	// A name whose first answer is already private is blocked outright.
	r2 := &fakeResolver{answers: [][]netip.Addr{addrs("192.168.1.1")}}
	if _, err := Resolve(context.Background(), g, r2, "lan.example", 0); reasonOf(t, err) != ReasonPrivate {
		t.Fatalf("private answer: %v", err)
	}
}

// TestResolveAnyBlockedAnswerBlocksTheTarget: A and AAAA are both asked for,
// every answer is unmapped and checked, and one blocked answer refuses the
// whole target instead of picking a "safe" one.
func TestResolveAnyBlockedAnswerBlocksTheTarget(t *testing.T) {
	g := newTestGuard(t)
	ctx := context.Background()
	ok := &fakeResolver{answers: [][]netip.Addr{addrs("2606:4700::1", "1.1.1.1")}}
	if a, err := Resolve(ctx, g, ok, "both.example", 0); err != nil || a != netip.MustParseAddr("1.1.1.1") {
		t.Fatalf("family 0 must prefer IPv4, got %v, %v", a, err)
	}
	if a, err := Resolve(ctx, g, ok, "both.example", 6); err != nil || a != netip.MustParseAddr("2606:4700::1") {
		t.Fatalf("family 6 = %v, %v", a, err)
	}
	if got := ok.networks; len(got) != 2 || got[0] != "ip" || got[1] != "ip" {
		t.Fatalf("networks = %v, want [ip ip] (always A and AAAA)", got)
	}
	for _, c := range []struct {
		answers []netip.Addr
		fam     Family
		want    Reason
	}{
		{addrs("1.1.1.1", "127.0.0.1"), 0, ReasonLoopback},
		{addrs("1.1.1.1", "fd00::1"), 4, ReasonULA}, // a blocked AAAA refuses an IPv4 task too
		{addrs("2606:4700::1", "10.1.1.1"), 6, ReasonPrivate},
		{addrs("1.1.1.1", "64:ff9b::a00:1"), 0, ReasonNAT64},    // DNS64 answer wrapping 10.0.0.1
		{addrs("::ffff:10.0.0.1", "1.1.1.1"), 0, ReasonPrivate}, // unmapped first, then checked
	} {
		r := &fakeResolver{answers: [][]netip.Addr{c.answers}}
		_, err := Resolve(ctx, g, r, "mixed.example", c.fam)
		if got := reasonOf(t, err); got != c.want {
			t.Errorf("%v (family %d): reason %s, want %s", c.answers, c.fam, got, c.want)
		}
	}
	m := &fakeResolver{answers: [][]netip.Addr{addrs("::ffff:1.1.1.1")}}
	if a, err := Resolve(ctx, g, m, "mapped.example", 4); err != nil || a != netip.MustParseAddr("1.1.1.1") {
		t.Fatalf("an allowed mapped answer must be used as plain IPv4, got %v, %v", a, err)
	}
}

// Since agent 1.3.1, an answer the guard refuses only because it lies in the node's own networks (an on-link
// network, which holds the node's own IPv6 /64, or a gateway) is left out, and the target is tested on its other
// public addresses; only when none of the wanted family is left is the target refused, with that answer's error. A
// private, reserved or fake answer still refuses the whole target, and so does a public address refused for any
// other reason (the center's policy entries of the blocklist). A Checker that does not know the node's networks
// (OwnNetworker) keeps the whole-target rule.
func TestResolveLeavesOutTheNodesOwnNetwork(t *testing.T) {
	own := LocalNets{Prefixes: []netip.Prefix{netip.MustParsePrefix("45.66.136.0/21"), netip.MustParsePrefix("2a0d:1111:100:d0::/64")},
		Gateways: []netip.Addr{netip.MustParseAddr("45.67.89.1")}, Addrs: addrs("45.66.143.125", "2a0d:1111:100:d0::89f:1")}
	// The node's own address and /64, then the center's policy entries: one elsewhere, and three next to the node.
	g, err := New(Options{BlockedCIDRs: []string{"45.66.143.125/32", "2a0d:1111:100:d0::/64", "93.184.215.0/24",
		"45.66.138.50/32", "45.66.142.0/24", "2a0d:1111:100:d0::bad:0/112"},
		LocalNets: func() (LocalNets, error) { return own, nil }})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, c := range []struct {
		answers []netip.Addr
		fam     Family
		want    string // the address, or the reason of the refusal
	}{
		// NextDNS steering a client in DigitalOcean BLR to its server there: tested on the A record.
		{addrs("68.183.91.243", "2a0d:1111:100:d0::89f:9001"), 0, "68.183.91.243"},
		{addrs("2a0d:1111:100:d0::89f:9001", "68.183.91.243"), 0, "68.183.91.243"},
		{addrs("2a0d:1111:100:d0::89f:9001", "68.183.91.243", "2a00:11c0:26:4::5"), 6, "2a00:11c0:26:4::5"},
		{addrs("45.66.140.9", "1.1.1.1"), 4, "1.1.1.1"},   // on-link IPv4
		{addrs("45.67.89.1", "1.1.1.1"), 0, "1.1.1.1"},    // the gateway
		{addrs("45.66.143.125", "1.1.1.1"), 0, "1.1.1.1"}, // the node's own address, on-link and listed
		// Nothing of the family left: refused with the own-network answer's reason.
		{addrs("2a0d:1111:100:d0::89f:9001"), 0, string(ReasonBlocklist)},
		{addrs("68.183.91.243", "2a0d:1111:100:d0::89f:9001"), 6, string(ReasonBlocklist)},
		{addrs("45.66.140.9"), 0, string(ReasonLocalSubnet)},
		{addrs("45.67.89.1"), 4, string(ReasonGateway)},
		// Every other refused answer still refuses the whole target.
		{addrs("68.183.91.243", "10.0.0.1"), 0, string(ReasonPrivate)},
		{addrs("2a0d:1111:100:d0::53", "10.0.0.1"), 0, string(ReasonPrivate)},
		{addrs("1.1.1.1", "198.18.0.7"), 0, string(ReasonReserved)},
		{addrs("1.1.1.1", "93.184.215.14"), 0, string(ReasonBlocklist)}, // a policy entry, not the node's network
		{addrs("2a0d:1111:100:d0::53", "93.184.215.14"), 0, string(ReasonBlocklist)},
		// So does an address under a policy entry on a node that is in the same network, alone, in a range, or in a
		// /64 the node shares; its neighbours are left out as before.
		{addrs("45.66.138.50", "1.1.1.1"), 0, string(ReasonBlocklist)},
		{addrs("1.1.1.1", "45.66.142.9"), 4, string(ReasonBlocklist)},
		{addrs("1.1.1.1", "2a0d:1111:100:d0::bad:7"), 0, string(ReasonBlocklist)},
		{addrs("64:ff9b::2d42:8a32", "1.1.1.1"), 0, string(ReasonBlocklist)}, // 45.66.138.50 behind NAT64
		{addrs("45.66.138.51", "1.1.1.1"), 0, "1.1.1.1"},
	} {
		a, err := Resolve(ctx, g, &fakeResolver{answers: [][]netip.Addr{c.answers}}, "steered.example", c.fam)
		got := a.String()
		if err != nil {
			got = string(reasonOf(t, err))
		}
		if got != c.want {
			t.Errorf("%v (family %d): %s (%v), want %s", c.answers, c.fam, got, err, c.want)
		}
	}
	// Without the node's networks the whole target is refused, as before.
	strict := struct{ Checker }{g}
	if _, err := Resolve(ctx, strict, &fakeResolver{answers: [][]netip.Addr{addrs("68.183.91.243", "2a0d:1111:100:d0::89f:9001")}},
		"steered.example", 0); reasonOf(t, err) != ReasonBlocklist {
		t.Fatalf("a Checker without OwnNetwork: %v", err)
	}
	unknown, err := New(Options{LocalNets: func() (LocalNets, error) { return LocalNets{}, errors.New("no /proc") }})
	if err != nil {
		t.Fatal(err)
	}
	if unknown.OwnNetwork(netip.MustParseAddr("45.66.140.9")) || !g.OwnNetwork(netip.MustParseAddr("2a0d:1111:100:d0::1")) ||
		g.OwnNetwork(netip.MustParseAddr("93.184.215.14")) || !g.OwnNetwork(netip.MustParseAddr("45.67.89.1")) {
		t.Fatal("OwnNetwork")
	}
}

// A tunnel whose interface has a mask that covers half the Internet or all of it makes no address the node's own
// network: a refused one still refuses the whole target.
func TestResolveWithACatchAllInterface(t *testing.T) {
	for _, p := range []string{"0.0.0.0/0", "45.0.0.0/8", "2000::/3"} {
		tunnel := LocalNets{Prefixes: []netip.Prefix{netip.MustParsePrefix(p)}}
		g, err := New(Options{LocalNets: func() (LocalNets, error) { return tunnel, nil }})
		if err != nil {
			t.Fatal(err)
		}
		in, out := addrs("45.66.138.50", "2606:4700::6810:1"), "2606:4700::6810:1"
		if p == "2000::/3" {
			in, out = addrs("2606:4700::6810:1", "45.66.138.50"), "45.66.138.50"
		}
		if a, err := Resolve(context.Background(), g, &fakeResolver{answers: [][]netip.Addr{in}}, "both.example", 0); err == nil ||
			reasonOf(t, err) != ReasonLocalSubnet {
			t.Errorf("%s: %v, %v, want the target refused, not tested on %s", p, a, err, out)
		}
	}
}

func TestResolveErrors(t *testing.T) {
	g := newTestGuard(t)
	var re *ResolveError
	r := &fakeResolver{err: &net.DNSError{Err: "no such host", Name: "nx.example", IsNotFound: true}}
	if _, err := Resolve(context.Background(), g, r, "nx.example", 0); !errors.As(err, &re) {
		t.Fatalf("lookup failure: want *ResolveError, got %v", err)
	}
	r2 := &fakeResolver{answers: [][]netip.Addr{addrs("1.1.1.1")}}
	if _, err := Resolve(context.Background(), g, r2, "v4only.example", 6); !errors.As(err, &re) {
		t.Fatalf("no AAAA: want *ResolveError, got %v", err)
	}
}

// TestDialerRefusesBlockedAddress proves the Control hook runs before connect:
// a listener on 127.0.0.1 never sees a connection.
func TestDialerRefusesBlockedAddress(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	accepted := make(chan struct{}, 1)
	go func() {
		if c, err := ln.Accept(); err == nil {
			accepted <- struct{}{}
			c.Close()
		}
	}()
	d := Dialer(newTestGuard(t))
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, err = d.DialContext(ctx, "tcp", ln.Addr().String())
	if !IsBlocked(err) {
		t.Fatalf("dial = %v, want blocked", err)
	}
	select {
	case <-accepted:
		t.Fatal("listener accepted a connection the guard should have refused")
	case <-time.After(200 * time.Millisecond):
	}
}

// TestSystemResolverDialer: exactly the system resolver's address and port,
// over UDP or TCP, skip the guard. The same address on another port, another
// local address, the IPv4-mapped spelling and other networks still get the
// full check.
func TestSystemResolverDialer(t *testing.T) {
	g := newTestGuard(t)
	ctl := SystemResolverDialer(g, netip.MustParseAddrPort("127.0.0.53:53")).Control
	for _, c := range []struct {
		network, address string
		allowed          bool
	}{
		{"udp", "127.0.0.53:53", true},
		{"tcp4", "127.0.0.53:53", true},
		{"tcp", "127.0.0.53:80", false},
		{"udp", "127.0.0.1:53", false},
		{"udp", "[::ffff:127.0.0.53]:53", false},
		{"ip4:icmp", "127.0.0.53:53", false},
	} {
		err := ctl(c.network, c.address, nil)
		if c.allowed != (err == nil) {
			t.Errorf("%s %s: err = %v, allowed want %v", c.network, c.address, err, c.allowed)
		}
	}
	// Everything else is checked as usual.
	if err := ctl("tcp", "93.184.215.14:443", nil); err != nil {
		t.Fatalf("public address refused: %v", err)
	}
}

type resolverFunc func(ctx context.Context, network, host string) ([]netip.Addr, error)

func (f resolverFunc) LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error) {
	return f(ctx, network, host)
}

// TestPublicNames: a probe target is a name a public resolver can answer. A
// single label, or a name under a local-use suffix, is refused before any
// lookup with ReasonLocalName, whatever the node's resolver would say: a test
// must not learn which names exist on the hoster's network (one that resolves
// into the LAN would end blocked_by_policy, one that does not dns_failed).
// Every other name is looked up rooted, so the search domains of resolv.conf
// (OpenWrt's "lan", a company domain, cluster.local with ndots:5) are never
// added to it.
func TestPublicNames(t *testing.T) {
	g := newTestGuard(t)
	var asked []string
	r := PublicNames(resolverFunc(func(_ context.Context, _, host string) ([]netip.Addr, error) {
		asked = append(asked, host)
		return addrs("1.1.1.1"), nil
	}))
	ctx := context.Background()
	for _, h := range []string{"nas", "nas.", "localhost", "lan", "router.lan", "router.lan.", "printer.LOCAL",
		"x.home.arpa", "db.internal", "a.b.localhost"} {
		_, err := Resolve(ctx, g, r, h, 0)
		var b *BlockedError
		if !errors.As(err, &b) || b.Reason != ReasonLocalName {
			t.Errorf("%s: %v, want blocked (%s)", h, err, ReasonLocalName)
		}
		if !IsBlocked(err) {
			t.Errorf("%s: IsBlocked = false", h)
		}
	}
	if len(asked) != 0 {
		t.Fatalf("local names were looked up: %v", asked)
	}
	for _, h := range []string{"example.com", "example.com.", "lan.example", "internal.example.org"} {
		if a, err := Resolve(ctx, g, r, h, 0); err != nil || a != netip.MustParseAddr("1.1.1.1") {
			t.Errorf("%s: %v, %v", h, a, err)
		}
	}
	want := []string{"example.com.", "example.com.", "lan.example.", "internal.example.org."}
	if len(asked) != len(want) {
		t.Fatalf("lookups %q, want %q", asked, want)
	}
	for i := range want {
		if asked[i] != want[i] {
			t.Fatalf("lookups %q, want %q (rooted names only)", asked, want)
		}
	}
}

// TestLocalName: one list of local-use suffixes, shared with proto's DNS name
// check: RFC 6761 (localhost, invalid), RFC 6762 (local), RFC 8375
// (home.arpa), the private-use TLD .internal, the names ICANN will not
// delegate for their collisions (home, corp, mail), and common router and
// company conventions (lan, localdomain, intranet, private, fritz.box). A
// single label is local too; the root and the empty name are not names.
func TestLocalName(t *testing.T) {
	for _, n := range []string{"nas", "nas.", "localhost", "a.localhost", "x.invalid", "printer.local", "x.home.arpa",
		"db.internal", "router.lan", "host.localdomain", "nas.home", "dc1.corp", "srv.mail", "wiki.intranet",
		"x.private", "fritz.box", "Repeater.FRITZ.BOX."} {
		if !LocalName(n) {
			t.Errorf("%q: not local", n)
		}
	}
	for _, n := range []string{"", ".", "example.com", "home.example.com", "corp.example.com.", "mail.google.com",
		"x.box", "lan.example", "local.example.org", "example.test"} {
		if LocalName(n) {
			t.Errorf("%q: local", n)
		}
	}
}

// TestPublicNamesRefusesNoName: the empty name and the root are no target; a
// lookup through PublicNames refuses them unasked (ReasonInvalid) instead of
// asking the resolver for "." (LocalName says neither is a local name).
func TestPublicNamesRefusesNoName(t *testing.T) {
	asked := 0
	r := PublicNames(resolverFunc(func(context.Context, string, string) ([]netip.Addr, error) {
		asked++
		return addrs("1.1.1.1"), nil
	}))
	for _, h := range []string{"", "."} {
		_, err := r.LookupNetIP(context.Background(), "ip", h)
		var b *BlockedError
		if !errors.As(err, &b) || b.Reason != ReasonInvalid {
			t.Errorf("%q: %v, want blocked (%s)", h, err, ReasonInvalid)
		}
	}
	if _, err := Resolve(context.Background(), newTestGuard(t), r, ".", 0); !IsBlocked(err) {
		t.Errorf("Resolve(\".\"): %v, want blocked", err)
	}
	if asked != 0 {
		t.Fatalf("the resolver was asked %d times", asked)
	}
}

// TestFakeIP: the synthetic answers of a fake-IP resolver (198.18.0.0/15, the
// benchmarking range Clash and OpenClash answer from) and of a local NAT64
// prefix (64:ff9b:1::/48, RFC 8215); not the well-known NAT64 prefix, which
// carries a real IPv4 address.
func TestFakeIP(t *testing.T) {
	for _, s := range []string{"198.18.0.1", "198.19.255.254", "::ffff:198.18.0.1", "64:ff9b:1::a00:1", "64:ff9b:1:ffff::1"} {
		if !FakeIP(netip.MustParseAddr(s)) {
			t.Errorf("%s: not fake-IP", s)
		}
	}
	for _, s := range []string{"198.17.255.255", "198.20.0.0", "10.0.0.1", "64:ff9b::808:808", "64:ff9b:2::1", "2001:db8::1"} {
		if FakeIP(netip.MustParseAddr(s)) {
			t.Errorf("%s: fake-IP", s)
		}
	}
}

// TestClassifyAnswer: fake-IP answers before the fixed rules (198.18/15 is
// also reserved), every other address the fixed rules refuse is not global,
// and the node's own networks are not looked at.
func TestClassifyAnswer(t *testing.T) {
	for s, want := range map[string]AnswerClass{
		"198.18.0.1": AnswerFakeIP, "::ffff:198.19.0.9": AnswerFakeIP, "64:ff9b:1::a00:1": AnswerFakeIP,
		"10.0.0.1": AnswerNotGlobal, "192.168.1.1": AnswerNotGlobal, "127.0.0.1": AnswerNotGlobal, "0.0.0.0": AnswerNotGlobal,
		"169.254.169.254": AnswerNotGlobal, "100.64.0.1": AnswerNotGlobal, "::1": AnswerNotGlobal, "::": AnswerNotGlobal,
		"fd00::1": AnswerNotGlobal, "fe80::1": AnswerNotGlobal, "224.0.0.1": AnswerNotGlobal, "192.0.2.1": AnswerNotGlobal,
		"240.0.0.1": AnswerNotGlobal, "::ffff:10.1.2.3": AnswerNotGlobal, "64:ff9b::a00:1": AnswerNotGlobal,
		"168.63.129.16":   AnswerNotGlobal,
		"64:ff9b::c612:7": AnswerFakeIP, "2002:c613:9::1": AnswerFakeIP, "2002:a00:1::1": AnswerNotGlobal, // the IPv4 address inside
		"1.1.1.1": AnswerGlobal, "47.246.100.80": AnswerGlobal, "2606:4700::1111": AnswerGlobal, "64:ff9b::808:808": AnswerGlobal,
		"::ffff:8.8.8.8": AnswerGlobal,
	} {
		if got := ClassifyAnswer(netip.MustParseAddr(s)); got != want {
			t.Errorf("%s: %d, want %d", s, got, want)
		}
	}
}
