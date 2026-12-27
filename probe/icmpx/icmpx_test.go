package icmpx

import (
	"encoding/binary"
	"net"
	"net/netip"
	"testing"
	"time"

	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"
)

func quotedV4(proto byte, dst netip.Addr, l4 []byte) []byte {
	h := make([]byte, 20)
	h[0] = 0x45
	h[8] = 1 // TTL left when it expired
	h[9] = proto
	copy(h[12:16], []byte{192, 0, 2, 9})
	d := dst.As4()
	copy(h[16:20], d[:])
	return append(h, l4...)
}

func quotedV6(next byte, dst netip.Addr, l4 []byte) []byte {
	h := make([]byte, 40)
	h[0] = 0x60
	h[6] = next
	h[7] = 1
	d := dst.As16()
	copy(h[24:40], d[:])
	return append(h, l4...)
}

func ports(src, dst uint16) []byte {
	b := make([]byte, 8)
	binary.BigEndian.PutUint16(b[0:2], src)
	binary.BigEndian.PutUint16(b[2:4], dst)
	return b
}

// echoHdr is the first 8 bytes of an ICMP echo request (type 8), as an ICMP
// error quotes them.
func echoHdr(id, seq uint16) []byte {
	b := []byte{8, 0, 0, 0, 0, 0, 0, 0}
	binary.BigEndian.PutUint16(b[4:6], id)
	binary.BigEndian.PutUint16(b[6:8], seq)
	return b
}

// echoHdr6 is echoHdr for ICMPv6: an echo request is type 128 there.
func echoHdr6(id, seq uint16) []byte {
	b := echoHdr(id, seq)
	b[0] = 128
	return b
}

func marshal(t *testing.T, m icmp.Message) []byte {
	t.Helper()
	b, err := m.Marshal(nil)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParseV4(t *testing.T) {
	dst := netip.MustParseAddr("1.1.1.1")
	router := netip.MustParseAddr("10.0.0.1")
	now := time.Now()

	te := marshal(t, icmp.Message{Type: ipv4.ICMPTypeTimeExceeded, Body: &icmp.TimeExceeded{Data: quotedV4(ProtoUDP, dst, ports(40001, 33434))}})
	p, ok := Parse(4, te, router, now)
	if !ok || p.Kind != KindTimeExceeded || p.From != router || p.Dst != dst || p.Key() != (Key{ProtoUDP, 40001, 33434}) {
		t.Fatalf("udp time exceeded = %+v, %v", p, ok)
	}
	un := marshal(t, icmp.Message{Type: ipv4.ICMPTypeDestinationUnreachable, Code: 3, Body: &icmp.DstUnreach{Data: quotedV4(ProtoTCP, dst, ports(50000, 443))}})
	p, ok = Parse(4, un, dst, now)
	if !ok || p.Kind != KindUnreachable || p.Key() != (Key{ProtoTCP, 50000, 443}) {
		t.Fatalf("tcp unreachable = %+v, %v", p, ok)
	}
	te2 := marshal(t, icmp.Message{Type: ipv4.ICMPTypeTimeExceeded, Body: &icmp.TimeExceeded{Data: quotedV4(ProtoICMP, dst, echoHdr(77, 5))}})
	p, ok = Parse(4, te2, router, now)
	if !ok || p.Key() != (Key{ProtoICMP, 77, 5}) {
		t.Fatalf("icmp time exceeded = %+v, %v", p, ok)
	}
	rep := marshal(t, icmp.Message{Type: ipv4.ICMPTypeEchoReply, Body: &icmp.Echo{ID: 77, Seq: 6, Data: []byte("x")}})
	p, ok = Parse(4, rep, dst, now)
	if !ok || p.Kind != KindEchoReply || p.Dst != dst || p.Key() != (Key{ProtoICMP, 77, 6}) {
		t.Fatalf("echo reply = %+v, %v", p, ok)
	}
	req := marshal(t, icmp.Message{Type: ipv4.ICMPTypeEcho, Body: &icmp.Echo{ID: 1, Seq: 1}})
	if _, ok := Parse(4, req, dst, now); ok {
		t.Fatal("echo request must be ignored")
	}
	short := marshal(t, icmp.Message{Type: ipv4.ICMPTypeTimeExceeded, Body: &icmp.TimeExceeded{Data: quotedV4(ProtoUDP, dst, nil)}})
	if _, ok := Parse(4, short, router, now); ok {
		t.Fatal("quote without 8 payload bytes must be ignored")
	}
}

func TestParseV6(t *testing.T) {
	dst := netip.MustParseAddr("2606:4700:4700::1111")
	router := netip.MustParseAddr("2001:db8::1")
	now := time.Now()
	te := marshal(t, icmp.Message{Type: ipv6.ICMPTypeTimeExceeded, Body: &icmp.TimeExceeded{Data: quotedV6(ProtoTCP, dst, ports(41000, 80))}})
	p, ok := Parse(6, te, router, now)
	if !ok || p.Kind != KindTimeExceeded || p.Dst != dst || p.Key() != (Key{ProtoTCP, 41000, 80}) {
		t.Fatalf("v6 time exceeded = %+v, %v", p, ok)
	}
	te2 := marshal(t, icmp.Message{Type: ipv6.ICMPTypeTimeExceeded, Body: &icmp.TimeExceeded{Data: quotedV6(ProtoICMPv6, dst, echoHdr6(9, 300))}})
	p, ok = Parse(6, te2, router, now)
	if !ok || p.Key() != (Key{ProtoICMPv6, 9, 300}) {
		t.Fatalf("v6 icmp quote = %+v, %v", p, ok)
	}
	rep := marshal(t, icmp.Message{Type: ipv6.ICMPTypeEchoReply, Body: &icmp.Echo{ID: 9, Seq: 301}})
	p, ok = Parse(6, rep, dst, now)
	if !ok || p.Kind != KindEchoReply || p.Key() != (Key{ProtoICMPv6, 9, 301}) {
		t.Fatalf("v6 echo reply = %+v, %v", p, ok)
	}
}

// echoOnce sends one echo request through a Demux on c and returns the RTT
// of its reply (to the reply's At) and the time from the send until the test
// had the reply, which the RTT cannot exceed.
func echoOnce(t *testing.T, c *Conn, dst netip.Addr) (rtt, waited time.Duration) {
	t.Helper()
	d := NewDemux(c, dst)
	defer d.Close()
	if d.Target() != dst {
		t.Fatalf("Target = %s, want %s", d.Target(), dst)
	}
	k := d.EchoKey(1)
	ch := d.Register(k)
	defer d.Unregister(k)
	sent, err := d.SendEcho(1, 0, make([]byte, 56))
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	select {
	case p := <-ch:
		waited = time.Since(sent)
		if p.Kind != KindEchoReply {
			t.Fatalf("got %+v", p)
		}
		return p.At.Sub(sent), waited
	case <-time.After(2 * time.Second):
		t.Fatalf("no echo reply from %s (mode %d)", dst, c.Mode())
	}
	return 0, 0
}

// TestDemuxReaderPanicIsRethrownByClose: a panic on the reader goroutine
// must not crash the process; Close raises it on the caller's goroutine.
func TestDemuxReaderPanicIsRethrownByClose(t *testing.T) {
	c, err := ListenRaw(4)
	if err != nil {
		t.Fatalf("raw socket: %v (the CI container has NET_RAW)", err)
	}
	d := newDemux(c, netip.MustParseAddr("127.0.0.1"), func(int, []byte, netip.Addr, time.Time) (Packet, bool) {
		panic("parse boom")
	})
	if _, err := d.SendEcho(1, 0, []byte("x")); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond) // the raw socket sees the request (and the reply) on loopback
	defer func() {
		if r := recover(); r != "parse boom" {
			t.Fatalf("Close raised %v, want the reader's panic", r)
		}
	}()
	d.Close()
	t.Fatal("Close returned normally")
}

// TestEchoLoopback needs CAP_NET_RAW (granted in the CI container).
func TestEchoLoopback(t *testing.T) {
	lo := netip.MustParseAddr("127.0.0.1")
	raw, err := ListenRaw(4)
	if err != nil {
		t.Fatalf("raw socket: %v (the CI container has NET_RAW)", err)
	}
	if raw.Mode() != ModeRaw {
		t.Fatal("ListenRaw must give a raw socket")
	}
	// The reply arrived before the test had it: the RTT fits in that wait,
	// however long a busy host makes it (an earlier version of the test asked
	// for at most 1 s).
	if rtt, waited := echoOnce(t, raw, lo); rtt <= 0 || rtt > waited {
		t.Fatalf("raw rtt %v, %v from the send until the reply was handed over", rtt, waited)
	}
	pc, err := Listen(4, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("preferred IPv4 mode: %d (1 = ping socket, 2 = raw)", pc.Mode())
	echoOnce(t, pc, lo)
}

func TestEchoLoopbackV6(t *testing.T) {
	if !hasLoopback6() {
		t.Fatal("no ::1 in this network namespace: the CI containers and the OpenWrt guests have it")
	}
	c, err := Listen(6, true)
	if err != nil {
		t.Fatal(err)
	}
	echoOnce(t, c, netip.MustParseAddr("::1"))
}

func hasLoopback6() bool {
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.Equal(net.IPv6loopback) {
			return true
		}
	}
	return false
}

func TestListenBadFamily(t *testing.T) {
	if _, err := Listen(5, true); err == nil {
		t.Fatal("family 5 must fail")
	}
}

// An IPv6 request that was too long for the way travels in pieces, and an error
// quotes the first one: the header of the fragment stands before the probe's.
func TestParseV6Fragment(t *testing.T) {
	dst, router := netip.MustParseAddr("2606:4700:4700::1111"), netip.MustParseAddr("2001:db8::1")
	piece := func(next byte, offset uint16, payload []byte) []byte {
		b := make([]byte, 8, 8+len(payload))
		b[0] = next
		binary.BigEndian.PutUint16(b[2:4], offset<<3|1) // more pieces follow
		return append(b, payload...)
	}
	for _, c := range []struct {
		name  string
		quote []byte
		want  Key // zero: no probe's
	}{
		{"an echo request", quotedV6(ipv6Fragment, dst, piece(ProtoICMPv6, 0, echoHdr6(9, 300))), Key{ProtoICMPv6, 9, 300}},
		{"a later piece", quotedV6(ipv6Fragment, dst, piece(ProtoICMPv6, 154, echoHdr6(9, 300))), Key{}},
		{"cut short", quotedV6(ipv6Fragment, dst, piece(ProtoICMPv6, 0, echoHdr6(9, 300)[:7])), Key{}},
		{"an echo reply", quotedV6(ipv6Fragment, dst, piece(ProtoICMPv6, 0, append([]byte{129}, echoHdr6(9, 300)[1:]...))), Key{}},
		{"a fragment in a fragment", quotedV6(ipv6Fragment, dst, piece(ipv6Fragment, 0, piece(ProtoICMPv6, 0, echoHdr6(9, 300)))), Key{}},
	} {
		b := marshal(t, icmp.Message{Type: ipv6.ICMPTypeDestinationUnreachable, Body: &icmp.DstUnreach{Data: c.quote}})
		p, ok := Parse(6, b, router, time.Now())
		if ok != (c.want != Key{}) || ok && (p.Key() != c.want || p.Dst != dst || p.Kind != KindUnreachable) {
			t.Errorf("%s: %+v, %v; want %+v", c.name, p, ok, c.want)
		}
	}
}

// Two open Conns never have one identifier, whatever the dice say, and that of a
// closed one is free again.
func TestIDsAreUnique(t *testing.T) {
	const n = 0xfffd // the highest: the next one after it is 1
	same := func(int) int { return n }
	a, b, c := takeID(same), takeID(same), takeID(same)
	free := func(ids_ ...int) {
		ids.Lock()
		defer ids.Unlock()
		for _, id := range ids_ {
			delete(ids.used, id)
		}
	}
	defer free(a, b, c)
	if a != 0xfffe || b == a || c == a || c == b || min(a, b, c) < 1 || max(a, b, c) > 0xfffe {
		t.Fatalf("%d, %d, %d", a, b, c)
	}
	free(a)
	if again := takeID(same); again != a {
		t.Errorf("%d after %d was free again", again, a)
	}
	conn := newConn(&idleSock{closed: make(chan struct{})}, 4, ModeRaw)
	used := func() bool { ids.Lock(); defer ids.Unlock(); return ids.used[conn.ID()] }
	if !used() {
		t.Error("the identifier of an open Conn is free")
	}
	_ = conn.Close()
	if used() {
		t.Error("the identifier of a closed Conn is not free")
	}
}
