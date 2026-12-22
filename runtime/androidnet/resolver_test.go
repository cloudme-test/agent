//go:build cmt_android

package androidnet

import (
	"bytes"
	"context"
	"net"
	"net/netip"
	"os"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// Which of the
// network's resolvers the agent uses, and in what order. They use only what
// v1.5.0 already had (SystemDNS, Resolver, Stats.Fallbacks, the Network
// fields), so that they run against v1.5.0's code too: there they fail.

// fakeConn is a resolver connection: Write takes anything, Read returns what
// read says.
type fakeConn struct {
	read func(b []byte) (int, error)
}

func (c *fakeConn) Read(b []byte) (int, error)       { return c.read(b) }
func (c *fakeConn) Write(b []byte) (int, error)      { return len(b), nil }
func (c *fakeConn) Close() error                     { return nil }
func (c *fakeConn) LocalAddr() net.Addr              { return &net.UDPAddr{} }
func (c *fakeConn) RemoteAddr() net.Addr             { return &net.UDPAddr{} }
func (c *fakeConn) SetDeadline(time.Time) error      { return nil }
func (c *fakeConn) SetReadDeadline(time.Time) error  { return nil }
func (c *fakeConn) SetWriteDeadline(time.Time) error { return nil }

// fakePacketConn is fakeConn as a UDP connection (a net.PacketConn).
type fakePacketConn struct{ fakeConn }

func (c *fakePacketConn) ReadFrom(b []byte) (int, net.Addr, error) {
	n, err := c.read(b)
	return n, &net.UDPAddr{}, err
}
func (c *fakePacketConn) WriteTo(b []byte, _ net.Addr) (int, error) { return len(b), nil }

// dialLog records the addresses dialed; fail says which of them cannot be
// dialed, conn what a dial that works returns.
type dialLog struct {
	mu   sync.Mutex
	got  []string
	fail func(address string) bool
	conn func(network, address string) net.Conn
}

func (d *dialLog) dial(_ context.Context, network, address string) (net.Conn, error) {
	d.mu.Lock()
	d.got = append(d.got, address)
	d.mu.Unlock()
	if d.fail != nil && d.fail(address) {
		return nil, &net.OpError{Op: "dial", Net: network, Err: os.NewSyscallError("connect", syscall.ENETUNREACH)}
	}
	if d.conn != nil {
		return d.conn(network, address), nil
	}
	return &fakePacketConn{fakeConn{read: func([]byte) (int, error) { return 0, os.ErrDeadlineExceeded }}}, nil
}

func (d *dialLog) take() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	g := d.got
	d.got = nil
	return g
}

func want(t *testing.T, what string, got []string, w ...string) {
	t.Helper()
	if strings.Join(got, " ") != strings.Join(w, " ") {
		t.Fatalf("%s: dialed %q, want %q", what, got, w)
	}
}

// The real phone's mobile data (Android 17, a travel eSIM): one IPv4 address,
// an IPv4 route only, and the carrier names two IPv6 resolvers before two
// IPv4 ones. v1.5.0 asked only the IPv6 ones (unreachable) and could not even
// register. The node's system resolver is the first IPv4 one.
func TestRoutableSystemDNSV4Only(t *testing.T) {
	m, _ := newTestMonitor(t, &bytes.Buffer{}, nil, "api37-cellular-v4only-v6dns-first")
	if err := m.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	n, _ := m.Current()
	if len(n.DNS) != 4 || n.Transport != TransportCellular || n.NAT64.IsValid() {
		t.Fatalf("parsed %+v", n)
	}
	if ap, err := m.SystemDNS(); err != nil || ap != netip.MustParseAddrPort("192.0.2.2:53") {
		t.Fatalf("SystemDNS: %v %v", ap, err)
	}
}

// Go's queries on that network go to the IPv4 resolvers, in their order.
func TestRoutableDialV4Only(t *testing.T) {
	m, _ := newTestMonitor(t, &bytes.Buffer{}, nil, "api37-cellular-v4only-v6dns-first")
	d := &dialLog{}
	m.dialForTest = d.dial
	_ = m.Refresh(context.Background())
	for _, r := range []*net.Resolver{m.Resolver(PublicFallback), m.Resolver(nil)} {
		for _, a := range []string{"127.0.0.1:53", "[::1]:53", "192.0.2.53:53"} {
			if _, err := r.Dial(context.Background(), "udp", a); err != nil {
				t.Fatalf("%s: %v", a, err)
			}
		}
		want(t, "v4-only network", d.take(), "192.0.2.2:53", "192.0.2.3:53", "192.0.2.2:53")
	}
}

// A network whose link properties list no routes: nothing is ruled out, and a
// resolver that cannot be dialed is passed for the next, around the whole
// list (v1.5.0 used the first two only, and gave up at the first failure).
func TestFailoverNextOnDialError(t *testing.T) {
	out := []byte("Active default network: 7\nCurrent Networks:\n" +
		"  NetworkAgentInfo{network{7}  handle{1}  lp{{InterfaceName: rmnet0 LinkAddresses: [ 198.51.100.9/32 ] " +
		"DnsAddresses: [ /2001:db8:1::1,/2001:db8:1::2,/2001:db8:1::3,/198.51.100.4 ] MTU: 1500}}  nc{[ Transports: CELLULAR]}}\n")
	m, _ := newTestMonitor(t, &bytes.Buffer{}, nil, out)
	d := &dialLog{fail: func(a string) bool { return strings.HasPrefix(a, "[2001:db8:1::") }}
	m.dialForTest = d.dial
	_ = m.Refresh(context.Background())
	if _, err := m.Resolver(nil).Dial(context.Background(), "udp", "127.0.0.1:53"); err != nil {
		t.Fatal(err)
	}
	want(t, "127.0.0.1", d.take(), "[2001:db8:1::1]:53", "[2001:db8:1::2]:53", "[2001:db8:1::3]:53", "198.51.100.4:53")
	if _, err := m.Resolver(nil).Dial(context.Background(), "udp", "[::1]:53"); err != nil {
		t.Fatal(err)
	}
	want(t, "[::1]", d.take(), "[2001:db8:1::2]:53", "[2001:db8:1::3]:53", "198.51.100.4:53")
}

// When none of the network's resolvers can be dialed, the agent's own lookups
// go to the public fallback; a measurement's never do.
func TestFailoverFallbackWhenNoneDials(t *testing.T) {
	var log bytes.Buffer
	m, _ := newTestMonitor(t, &log, nil, "api37-cellular-v4only-v6dns-first")
	d := &dialLog{fail: func(a string) bool { return strings.HasPrefix(a, "192.0.2.") }}
	m.dialForTest = d.dial
	_ = m.Refresh(context.Background())
	if _, err := m.Resolver(nil).Dial(context.Background(), "udp", "127.0.0.1:53"); err == nil {
		t.Fatal("a measurement's lookup left the network's resolvers")
	}
	want(t, "measurement", d.take(), "192.0.2.2:53", "192.0.2.3:53")
	if _, err := m.Resolver(PublicFallback).Dial(context.Background(), "udp", "127.0.0.1:53"); err != nil {
		t.Fatal(err)
	}
	want(t, "own lookup", d.take(), "192.0.2.2:53", "192.0.2.3:53", "223.5.5.5:53")
	if s := m.Stats(); s.Fallbacks != 1 {
		t.Fatalf("stats %+v", s)
	}
	if !strings.Contains(log.String(), "public fallback") {
		t.Fatalf("no warning:\n%s", log.String())
	}
}

// Resolvers that time out in the agent's own lookups are passed over for a
// while: once every one of them has, its lookups go to the fallback, while a
// measurement still asks the network's (and a DNS task's system resolver stays
// the network's). A change of network, or the time, ends that.
func TestFailoverFallbackAfterTimeouts(t *testing.T) {
	m, _ := newTestMonitor(t, &bytes.Buffer{}, nil, "api37-cellular-v4only-v6dns-first", "api37-privdns-opportunistic")
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	m.o.Now = func() time.Time { return now }
	d := &dialLog{}
	m.dialForTest = d.dial // every connection times out
	ctx := context.Background()
	_ = m.Refresh(ctx)
	own, meas := m.Resolver(PublicFallback), m.Resolver(nil)
	read := func(c net.Conn) {
		t.Helper()
		if _, err := c.Read(make([]byte, 512)); err == nil {
			t.Fatal("the fake did not time out")
		}
	}
	for _, a := range []string{"127.0.0.1:53", "[::1]:53"} {
		c, err := own.Dial(ctx, "udp", a)
		if err != nil {
			t.Fatal(err)
		}
		read(c)
	}
	want(t, "first lookups", d.take(), "192.0.2.2:53", "192.0.2.3:53")
	if _, err := own.Dial(ctx, "udp", "127.0.0.1:53"); err != nil {
		t.Fatal(err)
	}
	want(t, "own lookup after two timeouts", d.take(), "223.5.5.5:53")
	if _, err := meas.Dial(ctx, "udp", "127.0.0.1:53"); err != nil {
		t.Fatal(err)
	}
	want(t, "measurement after two timeouts", d.take(), "192.0.2.2:53")
	if ap, err := m.SystemDNS(); err != nil || ap != netip.MustParseAddrPort("192.0.2.2:53") {
		t.Fatalf("SystemDNS: %v %v", ap, err)
	}
	now = now.Add(2*time.Minute + time.Second)
	if _, err := own.Dial(ctx, "udp", "127.0.0.1:53"); err != nil {
		t.Fatal(err)
	}
	want(t, "own lookup two minutes later", d.take(), "192.0.2.2:53")
	for _, a := range []string{"127.0.0.1:53", "[::1]:53"} {
		c, _ := own.Dial(ctx, "udp", a)
		read(c)
	}
	_ = d.take()
	_ = m.Refresh(ctx) // the phone turned private DNS on: another network for the Monitor
	if _, err := own.Dial(ctx, "udp", "127.0.0.1:53"); err != nil {
		t.Fatal(err)
	}
	want(t, "own lookup after a change of network", d.take(), "192.0.2.2:53")
}

// A resolver that answers REFUSED to the agent's own lookups is passed over
// too (until its mark runs out, see TestFailoverFallbackAfterTimeouts), one that
// answers keeps its place. The node's system resolver is the first one that has
// not failed.
func TestFailoverRefusedAnswer(t *testing.T) {
	m, _ := newTestMonitor(t, &bytes.Buffer{}, nil, "api37-cellular-v4only-v6dns-first")
	answer := map[string]byte{"192.0.2.2:53": 5, "192.0.2.3:53": 0} // REFUSED, NOERROR
	d := &dialLog{conn: func(_, address string) net.Conn {
		rc := answer[address]
		return &fakePacketConn{fakeConn{read: func(b []byte) (int, error) {
			return copy(b, []byte{0x12, 0x34, 0x81, 0x80 | rc, 0, 1, 0, 0, 0, 0, 0, 0}), nil
		}}}
	}}
	m.dialForTest = d.dial
	ctx := context.Background()
	_ = m.Refresh(ctx)
	own := m.Resolver(PublicFallback)
	c, _ := own.Dial(ctx, "udp", "127.0.0.1:53")
	_, _ = c.Read(make([]byte, 512))
	if ap, _ := m.SystemDNS(); ap != netip.MustParseAddrPort("192.0.2.3:53") {
		t.Fatalf("SystemDNS after REFUSED: %v", ap)
	}
	_ = d.take()
	c, _ = own.Dial(ctx, "udp", "127.0.0.1:53")
	want(t, "after REFUSED", d.take(), "192.0.2.3:53")
	_, _ = c.Read(make([]byte, 512))
	if _, err := own.Dial(ctx, "udp", "127.0.0.1:53"); err != nil {
		t.Fatal(err)
	}
	want(t, "the next lookup", d.take(), "192.0.2.3:53")
}

// Private DNS (Android's private_dns_mode off, opportunistic, hostname): in
// every mode the agent uses the network's resolvers (DnsAddresses), never the
// private DNS server's addresses (ValidatedPrivateDnsAddresses), whichever of
// the two the output prints first.
func TestPrivateDNSModesUseNetworkResolvers(t *testing.T) {
	a := netip.MustParseAddr
	for _, c := range []struct {
		sample  string
		use     bool
		name    string
		dns     []netip.Addr
		system  string
		dialed0 string
	}{
		{"api37-privdns-off", false, "", []netip.Addr{a("2001:db8:37::53"), a("198.51.100.53")}, "[2001:db8:37::53]:53", "[2001:db8:37::53]:53"},
		{"api37-privdns-opportunistic", true, "",
			[]netip.Addr{a("2001:db8:35::1"), a("2001:db8:35::2"), a("192.0.2.2"), a("192.0.2.3")}, "192.0.2.2:53", "192.0.2.2:53"},
		{"api37-privdns-hostname-validated-first", true, "dns.example.net",
			[]netip.Addr{a("fe80::1%wlan0"), a("203.0.113.1")}, "[fe80::1%wlan0]:53", "[fe80::1%wlan0]:53"},
		{"api30", true, "dns.example.net", []netip.Addr{a("fe80::1%wlan0"), a("192.168.31.1")}, "[fe80::1%wlan0]:53", "[fe80::1%wlan0]:53"},
	} {
		t.Run(c.sample, func(t *testing.T) {
			n, err := ParseConnectivity(readSample(t, c.sample))
			if err != nil {
				t.Fatal(err)
			}
			if n.UsePrivateDNS != c.use || n.PrivateDNS != c.name || !equalAddrs(n.DNS, c.dns) {
				t.Fatalf("parsed private DNS %v %q, DNS %v; want %v %q, %v", n.UsePrivateDNS, n.PrivateDNS, n.DNS, c.use, c.name, c.dns)
			}
			m, _ := newTestMonitor(t, &bytes.Buffer{}, nil, c.sample)
			d := &dialLog{}
			m.dialForTest = d.dial
			_ = m.Refresh(context.Background())
			if ap, err := m.SystemDNS(); err != nil || ap.String() != c.system {
				t.Fatalf("SystemDNS: %v %v, want %s", ap, err, c.system)
			}
			if _, err := m.Resolver(PublicFallback).Dial(context.Background(), "udp", "127.0.0.1:53"); err != nil {
				t.Fatal(err)
			}
			want(t, "own lookup", d.take(), c.dialed0)
		})
	}
}

func equalAddrs(a, b []netip.Addr) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// What marks a resolver as failed, and what does not: in
// the agent's own lookups SERVFAIL marks it like REFUSED, while a packet that is
// no response (QR clear) or is too short to be one does not; a measurement's
// lookups mark nothing, also when they time out or are refused.
func TestFailoverWhatMarks(t *testing.T) {
	reply := func(b []byte) func([]byte) (int, error) {
		return func(p []byte) (int, error) { return copy(p, b), nil }
	}
	timeout := func([]byte) (int, error) { return 0, os.ErrDeadlineExceeded }
	for _, c := range []struct {
		name  string
		own   bool
		read  func([]byte) (int, error)
		marks bool
	}{
		{"own SERVFAIL", true, reply([]byte{1, 2, 0x81, 0x82, 0, 1, 0, 0, 0, 0, 0, 0}), true},
		{"own REFUSED", true, reply([]byte{1, 2, 0x81, 0x85, 0, 1, 0, 0, 0, 0, 0, 0}), true},
		{"own NOERROR", true, reply([]byte{1, 2, 0x81, 0x80, 0, 1, 0, 0, 0, 0, 0, 0}), false},
		{"own query, not a response", true, reply([]byte{1, 2, 0x01, 0x05, 0, 1, 0, 0, 0, 0, 0, 0}), false},
		{"own three bytes", true, reply([]byte{1, 2, 0x81}), false},
		{"measurement timeout", false, timeout, false},
		{"measurement REFUSED", false, reply([]byte{1, 2, 0x81, 0x85, 0, 1, 0, 0, 0, 0, 0, 0}), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			m, _ := newTestMonitor(t, &bytes.Buffer{}, nil, "api37-cellular-v4only-v6dns-first")
			d := &dialLog{conn: func(string, string) net.Conn { return &fakePacketConn{fakeConn{read: c.read}} }}
			m.dialForTest = d.dial
			ctx := context.Background()
			_ = m.Refresh(ctx)
			r := m.Resolver(nil)
			if c.own {
				r = m.Resolver(PublicFallback)
			}
			n := 2 // a measurement asks the first resolver twice: it is never passed over
			if c.own {
				n = 1 // the agent's own second lookup would go to the second one (and mark it too)
			}
			for range n {
				conn, err := r.Dial(ctx, "udp", "127.0.0.1:53")
				if err != nil {
					t.Fatal(err)
				}
				_, _ = conn.Read(make([]byte, 512))
			}
			_ = d.take()
			if _, err := m.Resolver(PublicFallback).Dial(ctx, "udp", "127.0.0.1:53"); err != nil {
				t.Fatal(err)
			}
			first := "192.0.2.2:53"
			if c.marks {
				first = "192.0.2.3:53"
			}
			want(t, "the next own lookup", d.take(), first)
			if s := m.Stats(); (s.ResolverFailures > 0) != c.marks {
				t.Fatalf("stats %+v", s)
			}
		})
	}
}

// Once all the network's resolvers failed, the agent's own lookups for Go's
// second address ([::1]:53) go to the second fallback resolver, those for the
// first to the first; one that cannot be dialed is passed for the other.
func TestFailoverFallbackSlots(t *testing.T) {
	m, _ := newTestMonitor(t, &bytes.Buffer{}, nil, "api37-cellular-v4only-v6dns-first")
	failing := map[string]bool{"192.0.2.2:53": true, "192.0.2.3:53": true}
	d := &dialLog{fail: func(a string) bool { return failing[a] }}
	m.dialForTest = d.dial
	ctx := context.Background()
	_ = m.Refresh(ctx)
	own := m.Resolver(PublicFallback)
	if _, err := own.Dial(ctx, "udp", "127.0.0.1:53"); err != nil {
		t.Fatal(err)
	}
	want(t, "127.0.0.1", d.take(), "192.0.2.2:53", "192.0.2.3:53", "223.5.5.5:53")
	if _, err := own.Dial(ctx, "udp", "[::1]:53"); err != nil {
		t.Fatal(err)
	}
	want(t, "[::1]", d.take(), "1.1.1.1:53")
	failing["1.1.1.1:53"] = true
	if _, err := own.Dial(ctx, "udp", "[::1]:53"); err != nil {
		t.Fatal(err)
	}
	want(t, "[::1] with 1.1.1.1 unreachable", d.take(), "1.1.1.1:53", "223.5.5.5:53")
}
