//go:build darwin

package traceprobe

import (
	"context"
	"encoding/binary"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"
	"golang.org/x/sys/unix"

	"go.cloud.me/test-agent/netguard"
	"go.cloud.me/test-agent/proto"
)

// The network behind the tunnel: a router of the owner's (its address must not
// show), a public one, and the targets, each one hop further, all played by the
// test. The probes, their answers and the errors go through the real system.
type tunnelNet struct {
	home, router, target netip.Addr
	refused, prohibited  netip.Addr // the public router refuses TCP to these: port unreachable, administratively prohibited
}

var tunnelNets = []tunnelNet{
	{netip.MustParseAddr("10.213.1.1"), netip.MustParseAddr("45.76.10.1"), netip.MustParseAddr("45.76.10.9"),
		netip.MustParseAddr("45.76.10.13"), netip.MustParseAddr("45.76.10.14")},
	{netip.MustParseAddr("fd00:213:1::1"), netip.MustParseAddr("2a05:f480:1::1"), netip.MustParseAddr("2a05:f480:1::9"),
		netip.MustParseAddr("2a05:f480:1::d"), netip.MustParseAddr("2a05:f480:1::e")},
}

// hopDelay is the round trip to the first hop; the others are multiples of it.
const hopDelay = 10 * time.Millisecond

// openTunnel makes a tunnel interface as a VPN program does, with routes for
// the networks above and no gateway, and plays the network behind it until the
// test ends. It changes the machine's routes, so it needs root and
// CMT_TEST_TUNNEL=1: for a virtual machine, not for somebody's Mac.
func openTunnel(t *testing.T) (ifname string) {
	t.Helper()
	if os.Getenv("CMT_TEST_TUNNEL") != "1" || os.Geteuid() != 0 {
		t.Skip("needs root and CMT_TEST_TUNNEL=1: it adds an interface and routes")
	}
	const sysprotoControl, utunOptIfname = 2, 2
	fd, err := unix.Socket(unix.AF_SYSTEM, unix.SOCK_DGRAM, sysprotoControl)
	if err != nil {
		t.Fatal(err)
	}
	info := &unix.CtlInfo{}
	copy(info.Name[:], "com.apple.net.utun_control")
	if err := unix.IoctlCtlInfo(fd, info); err != nil {
		t.Fatal(err)
	}
	if err := unix.Connect(fd, &unix.SockaddrCtl{ID: info.Id}); err != nil { // unit 0: the next free one
		t.Fatal(err)
	}
	if ifname, err = unix.GetsockoptString(fd, sysprotoControl, utunOptIfname); err != nil {
		t.Fatal(err)
	}
	if err := unix.SetNonblock(fd, true); err != nil {
		t.Fatal(err)
	}
	f := os.NewFile(uintptr(fd), ifname)
	t.Cleanup(func() { f.Close() }) // the interface and its routes go with it
	for _, c := range []string{
		"ifconfig " + ifname + " inet 10.213.0.2 10.213.0.1 netmask 255.255.255.255 up",
		"ifconfig " + ifname + " inet6 fd00:213::2 prefixlen 64",
		"route -n add -net 45.0.0.0/8 -interface " + ifname,
		"route -n add -inet6 -net 2a00::/12 -interface " + ifname,
	} {
		a := strings.Fields(c)
		if out, err := exec.Command("/sbin/"+a[0], a[1:]...).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v %s", c, err, out)
		}
	}
	go func() {
		for {
			b := make([]byte, 2000)
			n, err := f.Read(b)
			if err != nil {
				return
			}
			answer, after := answerOf(b[4:n]) // after the 4 bytes of the address family
			if answer != nil {
				time.AfterFunc(after, func() { f.Write(append(b[:4:4], answer...)) })
			}
		}
	}()
	time.Sleep(2 * time.Second) // the IPv6 address is tentative at first
	return ifname
}

// answerOf is what the network behind the tunnel answers to the packet p, and
// how much later.
func answerOf(p []byte) ([]byte, time.Duration) {
	if len(p) < 40 {
		return nil, 0
	}
	n, ttl, proto, l4 := tunnelNets[0], int(p[8]), int(p[9]), int(p[0]&15)*4
	src, _ := netip.AddrFromSlice(p[12:16])
	dst, _ := netip.AddrFromSlice(p[16:20])
	if p[0]>>4 == 6 {
		n, ttl, proto, l4 = tunnelNets[1], int(p[7]), int(p[6]), 40
		src, _ = netip.AddrFromSlice(p[8:24])
		dst, _ = netip.AddrFromSlice(p[24:40])
	}
	if !slices.Contains([]netip.Addr{n.target, n.refused, n.prohibited}, dst) || len(p) < l4+8 {
		return nil, 0
	}
	v6 := src.Is6()
	quoted := &icmp.TimeExceeded{Data: p}
	pick := func(four, six icmp.Type) icmp.Type {
		if v6 {
			return six
		}
		return four
	}
	code := func(four, six int) int {
		if v6 {
			return six
		}
		return four
	}
	expired := pick(ipv4.ICMPTypeTimeExceeded, ipv6.ICMPTypeTimeExceeded)
	unreachable := pick(ipv4.ICMPTypeDestinationUnreachable, ipv6.ICMPTypeDestinationUnreachable)
	switch {
	case ttl == 1:
		return icmpPacket(n.home, src, &icmp.Message{Type: expired, Body: quoted}), hopDelay
	case ttl == 2:
		return icmpPacket(n.router, src, &icmp.Message{Type: expired, Body: quoted}), 2 * hopDelay
	case dst == n.refused && proto == unix.IPPROTO_TCP:
		return icmpPacket(n.router, src, &icmp.Message{Type: unreachable, Code: code(3, 4), Body: &icmp.DstUnreach{Data: p}}), 2 * hopDelay
	case dst == n.prohibited && proto == unix.IPPROTO_TCP:
		return icmpPacket(n.router, src, &icmp.Message{Type: unreachable, Code: code(13, 1), Body: &icmp.DstUnreach{Data: p}}), 2 * hopDelay
	case proto == unix.IPPROTO_UDP:
		return icmpPacket(dst, src, &icmp.Message{Type: unreachable, Code: code(3, 4), Body: &icmp.DstUnreach{Data: p}}), 3 * hopDelay
	case proto == unix.IPPROTO_TCP: // a closed port: RST and ACK
		s := p[l4:]
		r := make([]byte, 20)
		copy(r, []byte{s[2], s[3], s[0], s[1]})
		binary.BigEndian.PutUint32(r[8:], binary.BigEndian.Uint32(s[4:])+1)
		r[12], r[13] = 5<<4, 0x14
		pseudo := append(append(dst.AsSlice(), src.AsSlice()...), 0, 0, 0, 20, 0, 0, 0, unix.IPPROTO_TCP)
		binary.BigEndian.PutUint16(r[16:], checksum(append(pseudo, r...)))
		return ipPacket(dst, src, unix.IPPROTO_TCP, r), 3 * hopDelay
	default: // an echo request
		m, err := icmp.ParseMessage(proto, p[l4:])
		if err != nil {
			return nil, 0
		}
		return icmpPacket(dst, src, &icmp.Message{Type: pick(ipv4.ICMPTypeEchoReply, ipv6.ICMPTypeEchoReply), Body: m.Body}), 3 * hopDelay
	}
}

func icmpPacket(from, to netip.Addr, m *icmp.Message) []byte {
	proto := unix.IPPROTO_ICMP
	var pseudo []byte
	if from.Is6() {
		proto = unix.IPPROTO_ICMPV6
		pseudo = icmp.IPv6PseudoHeader(from.AsSlice(), to.AsSlice())
	}
	b, err := m.Marshal(pseudo)
	if err != nil {
		panic(err)
	}
	return ipPacket(from, to, proto, b)
}

func ipPacket(from, to netip.Addr, proto int, payload []byte) []byte {
	if from.Is6() {
		h := make([]byte, 40)
		h[0], h[6], h[7] = 6<<4, byte(proto), 60
		binary.BigEndian.PutUint16(h[4:], uint16(len(payload)))
		copy(h[8:], from.AsSlice())
		copy(h[24:], to.AsSlice())
		return append(h, payload...)
	}
	h := make([]byte, 20)
	h[0], h[8], h[9] = 4<<4|5, 60, byte(proto)
	binary.BigEndian.PutUint16(h[2:], uint16(20+len(payload)))
	copy(h[12:], from.AsSlice())
	copy(h[16:], to.AsSlice())
	binary.BigEndian.PutUint16(h[10:], checksum(h))
	return append(h, payload...)
}

func checksum(b []byte) uint16 {
	var s uint32
	for i := 0; i+1 < len(b); i += 2 {
		s += uint32(binary.BigEndian.Uint16(b[i:]))
	}
	for s>>16 != 0 {
		s = s&0xffff + s>>16
	}
	return ^uint16(s)
}

// TestTraceThroughTunnel: traceroute and MTR by every protocol, over IPv4 and
// IPv6, with the guard the agent uses: every probe is answered at its hop, the
// owner's router keeps its address to itself, the target ends the trace, and the
// times are the network's.
func TestTraceThroughTunnel(t *testing.T) {
	openTunnel(t)
	guard, err := netguard.New(netguard.Options{})
	if err != nil {
		t.Fatal(err)
	}
	env := Env{Guard: guard, Resolver: net.DefaultResolver}
	const rounds, queries = 5, 3
	clocks := map[string]string{"icmp": proto.RxClockKernel, "udp": proto.RxClockKernel, "tcp": proto.RxClockMixed} // the target's RST has no stamp
	for _, n := range tunnelNets {
		for p, clock := range clocks {
			port := map[string]int{"icmp": 0, "udp": 33434, "tcp": 443}[p]
			for round := range rounds {
				res, err := Trace(context.Background(), env, proto.TraceParams{Host: n.target.String(), Protocol: p, Port: port, MaxHops: 30, Queries: queries}, func(proto.TraceHop) {})
				if err != nil {
					t.Fatalf("%v %s: %v", n.target, p, err)
				}
				if losses, err := checkChainTrace(res.Hops, res.Reached, []string{"", n.router.String(), n.target.String()}, queries, false); err != nil || losses != 0 || res.RxClock != clock {
					t.Errorf("%v %s, round %d: %d losses, %v, rx_clock %s: %+v", n.target, p, round, losses, err, res.RxClock, res.Hops)
					continue
				}
				for i, h := range res.Hops {
					want := float64(hopDelay.Milliseconds()) * float64(i+1)
					for _, r := range h.RTTs {
						if r < want || r > want+100 { // a guest may be slow, never early
							t.Errorf("%v %s, hop %d: %v ms, want %v and a little", n.target, p, i+1, r, want)
						}
					}
				}
			}
			mtr, err := MTR(context.Background(), env, proto.MTRParams{Host: n.target.String(), Protocol: p, Port: port, MaxHops: 30, Rounds: 3}, func(proto.MTRRound) {})
			if err != nil || len(mtr.Hops) != 3 || slices.ContainsFunc(mtr.Hops, func(h proto.MTRHop) bool { return h.Lost != 0 }) {
				t.Errorf("MTR %v %s: %+v, %v", n.target, p, mtr, err)
			}
		}
	}
}

// TestTCPRefusedByRouter: a router that answers the SYN with an ICMP error
// makes the connect fail as a RST of the target does (ECONNREFUSED). The trace
// names the router and does not say that the target was reached.
func TestTCPRefusedByRouter(t *testing.T) {
	openTunnel(t)
	guard, err := netguard.New(netguard.Options{})
	if err != nil {
		t.Fatal(err)
	}
	env := Env{Guard: guard, Resolver: net.DefaultResolver}
	for _, n := range tunnelNets {
		for what, target := range map[string]netip.Addr{"port unreachable": n.refused, "prohibited": n.prohibited} {
			for round := range 10 {
				res, err := Trace(context.Background(), env, proto.TraceParams{Host: target.String(), Protocol: "tcp", Port: 443, MaxHops: 30, Queries: 3}, func(proto.TraceHop) {})
				if err != nil {
					t.Fatalf("%v: %v", target, err)
				}
				if res.Reached || len(res.Hops) != 3 || res.Hops[2].IP != n.router.String() || res.RxClock != proto.RxClockKernel {
					t.Errorf("%s, %v, round %d: reached %v, rx_clock %s, %+v; want it to end at %v", what, target, round, res.Reached, res.RxClock, res.Hops, n.router)
				}
			}
		}
	}
}

// TestLocalNetsWithTunnel: with a VPN up, its own networks are the machine's,
// and what is reached through it is not, also after the system has made a host
// route for each address talked to.
func TestLocalNetsWithTunnel(t *testing.T) {
	ifname := openTunnel(t)
	for _, n := range tunnelNets {
		c, err := net.Dial("udp", net.JoinHostPort(n.target.String(), "9"))
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close() // the host route goes with its last user
		c.Write([]byte("x"))
	}
	out, err := exec.Command("/usr/sbin/netstat", "-rna").Output() // -a: the host routes too
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "\n"+tunnelNets[0].target.String()+" ") {
		t.Errorf("no host route to %v in the table: the test shows nothing\n%s", tunnelNets[0].target, out)
	}
	ln, err := netguard.SystemLocalNets()
	if err != nil {
		t.Fatal(err)
	}
	guard, err := netguard.New(netguard.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, own := range []string{"10.213.0.1", "10.213.0.2", "fd00:213::2", "fd00:213::99"} {
		a := netip.MustParseAddr(own)
		if !slices.ContainsFunc(ln.Prefixes, func(p netip.Prefix) bool { return p.Contains(a) }) || guard.Check(a) == nil {
			t.Errorf("%s, an address of the VPN on %s: Check %v, networks %v", own, ifname, guard.Check(a), ln.Prefixes)
		}
	}
	for _, n := range tunnelNets {
		if err := guard.Check(n.target); err != nil {
			t.Errorf("a public target behind the VPN is refused: %v", err)
		}
	}
}
