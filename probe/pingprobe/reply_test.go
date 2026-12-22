//go:build linux

package pingprobe

import (
	"context"
	"encoding/binary"
	"net"
	"net/netip"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"

	"go.cloud.me/test-agent/probe/core"
	"go.cloud.me/test-agent/probe/icmpx"
	"go.cloud.me/test-agent/proto"
)

// Replies that come back out of order or too late, at pingprobe's layer. The
// Demux side, copies, other pingers' replies and ICMP errors included, in IPv4
// and IPv6, is icmpx's demux_test.go.
//
// Linux only (a build line, not a file name suffix): TestPingEchoTimeoutIsLost
// and TestPingUnreachableIsLostAndCounted need a raw socket that reads with
// Linux's recvmsg, where StallReaderForTest holds the reader before every
// receive, and the latter Linux's delivery of a packet to every raw socket.

// gatedEcho answers probe seq with 100·seq once the test opens its gate, and
// says so on answered first, so the test decides in which order runCount's
// probes finish.
type gatedEcho struct {
	gate     map[int]chan struct{}
	answered chan int // room for every probe: a probe never waits on it
}

func (g *gatedEcho) echo(_ context.Context, seq int, _ time.Duration) float64 {
	<-g.gate[seq]
	g.answered <- seq
	return float64(100 * seq)
}

// TestRunCountPutsEachAnswerInItsProbesSlot: runCount keeps all its probes in
// flight, so their answers can come back in any order (replies out of order,
// a probe that waits out its timeout while later ones are answered); each
// still lands in its own probe's slot, rtts[i] for probe i+1, not in the order
// the answers came. Here the last probe is answered first. The echoer is a
// fake, so this holds for IPv4 and IPv6 alike; that the Demux gives each reply
// to the probe of its sequence number in both is icmpx's
// TestDemuxOutOfOrderRepliesFindTheirProbes.
func TestRunCountPutsEachAnswerInItsProbesSlot(t *testing.T) {
	const n = 4
	g := &gatedEcho{gate: map[int]chan struct{}{}, answered: make(chan int, n)}
	opened := map[int]bool{}
	for seq := 1; seq <= n; seq++ {
		g.gate[seq] = make(chan struct{})
	}
	// A test that fails half-way still lets every probe, and runCount, end.
	t.Cleanup(func() {
		for seq := 1; seq <= n; seq++ {
			if !opened[seq] {
				close(g.gate[seq])
			}
		}
	})
	done := make(chan []float64, 1)
	go func() { done <- runCount(context.Background(), g, n, 0, time.Second) }()
	for seq := n; seq >= 1; seq-- {
		close(g.gate[seq])
		opened[seq] = true
		select {
		case got := <-g.answered:
			if got != seq {
				t.Fatalf("probe %d answered, only probe %d's gate is open", got, seq)
			}
		case <-time.After(10 * time.Second): // only against a hang
			t.Fatalf("probe %d never answered: runCount did not send it without waiting for the earlier ones", seq)
		}
	}
	rtts := <-done
	want := []float64{100, 200, 300, 400}
	if len(rtts) != n {
		t.Fatalf("rtts = %v, want %v", rtts, want)
	}
	for i := range want {
		if rtts[i] != want[i] {
			t.Fatalf("rtts = %v, want %v: each answer in the slot of its probe", rtts, want)
		}
	}
}

// TestPingEchoTimeoutIsLost: a PING probe whose reply does not come within its
// timeout is lost (-1), at exactly that timeout, and the reply that comes
// after it does not make the probe an answer; to 127.0.0.1 and to ::1.
//
// A ping cannot run in a synctest bubble as a whole: the Demux's reader waits
// on the socket, which never blocks durably, so the bubble's clock would never
// move. Here only the probe runs in the bubble, on its clock, and the reader
// runs outside it, held by icmpx's StallReaderForTest from before the probe is
// sent until the bubble is done, at both its points: before each receive, and
// after a receive before it hands the message on. A raw socket gets every
// ICMP packet of the host (other tests' pings among them), and one of those
// may have woken the reader and begun its receive before the hold was set;
// the second point holds whatever that receive took. So the loopback reply
// is queued or held but cannot reach the probe before its timeout, whatever
// the host's speed, and nothing is handed to the probe's channel, which
// belongs to the bubble, from outside it. The probe unregisters that channel
// before the bubble ends, and the reader goes on only after.
func TestPingEchoTimeoutIsLost(t *testing.T) {
	for _, c := range []struct {
		name string
		fam  int
		dst  netip.Addr
	}{
		{"IPv4", 4, lo},
		{"IPv6", 6, netip.IPv6Loopback()},
	} {
		t.Run(c.name, func(t *testing.T) {
			conn, err := icmpx.ListenRaw(c.fam)
			if err != nil {
				t.Fatalf("raw ICMPv%d socket: %v (the CI container has NET_RAW and ::1)", c.fam, err)
			}
			d := icmpx.NewDemux(conn, c.dst)
			e := &icmpEcho{d: d, dst: c.dst, payload: []byte("cmt-late-reply"), release: func() {}}
			t.Cleanup(e.close)
			release := make(chan struct{})
			var once sync.Once
			letGo := func() { once.Do(func() { close(release) }) }
			t.Cleanup(letGo) // runs before e.close, which would wait for a reader held here
			wait := func() { <-release }
			d.StallReaderForTest(wait, wait)

			var rtts []float64
			synctest.Test(t, func(t *testing.T) {
				// The probe waits PingReplyTimeout of the bubble's clock; the run's
				// context would end only an hour later.
				ctx, cancel := context.WithTimeout(t.Context(), time.Hour)
				defer cancel()
				start := time.Now()
				rtts = runCount(ctx, e, 1, time.Second, PingReplyTimeout)
				if took := time.Since(start); took != PingReplyTimeout {
					t.Errorf("the probe ended after %v of the bubble's clock, want its timeout, %v", took, PingReplyTimeout)
				}
			})
			if len(rtts) != 1 || rtts[0] != core.Lost {
				t.Fatalf("rtts = %v, want [%v]: a probe not answered within its timeout is lost", rtts, core.Lost)
			}

			// The reply was there, only late: once the reader goes on it comes, to
			// a waiter the test registers now (the probe's own was unregistered
			// when it gave up; that a late reply reaches neither it nor the next
			// probe is icmpx's TestDemuxLateReplyAfterTimeout).
			late := d.Register(d.EchoKey(1))
			letGo()
			select {
			case p := <-late:
				if p.Kind != icmpx.KindEchoReply || p.Seq != 1 {
					t.Fatalf("late packet %+v, want the echo reply to probe 1", p)
				}
			case <-time.After(10 * time.Second): // only against a hang: the reply has been queued since the probe
				t.Fatal("no reply to probe 1 after its timeout either: the test held back no late reply")
			}
		})
	}
}

// sendEchoUnreachable sends, as from, an ICMP "destination unreachable" to dst
// that quotes an echo request to dst with identifier id and sequence number
// seq, as a router on the way answers a probe it cannot forward: one packet,
// made by the test, which the kernel hands to every raw ICMP socket of its
// family (as icmpx's injectUnreachable).
func sendEchoUnreachable(t *testing.T, fam int, from, dst netip.Addr, id, seq int) {
	t.Helper()
	echo := make([]byte, 8) // the first 8 bytes of the echo request
	binary.BigEndian.PutUint16(echo[4:6], uint16(id))
	binary.BigEndian.PutUint16(echo[6:8], uint16(seq))
	network := "ip4:icmp"
	var typ icmp.Type = ipv4.ICMPTypeDestinationUnreachable
	code := 1 // host unreachable
	var quoted []byte
	if fam == 6 {
		network, typ, code = "ip6:ipv6-icmp", ipv6.ICMPTypeDestinationUnreachable, 3 // address unreachable
		echo[0] = byte(ipv6.ICMPTypeEchoRequest)
		quoted = make([]byte, 40, 48) // IPv6 header
		quoted[0] = 0x60
		binary.BigEndian.PutUint16(quoted[4:6], 8)
		quoted[6], quoted[7] = 58, 1 // ICMPv6, hop limit
		s16, d16 := dst.As16(), dst.As16()
		copy(quoted[8:24], s16[:])
		copy(quoted[24:40], d16[:])
	} else {
		echo[0] = byte(ipv4.ICMPTypeEcho)
		quoted = make([]byte, 20, 28) // IPv4 header
		quoted[0] = 0x45
		binary.BigEndian.PutUint16(quoted[2:4], 28)
		quoted[8], quoted[9] = 1, 1 // TTL, ICMP
		d4 := dst.As4()
		copy(quoted[12:16], d4[:])
		copy(quoted[16:20], d4[:])
	}
	quoted = append(quoted, echo...)
	pc, err := icmp.ListenPacket(network, from.String())
	if err != nil {
		t.Fatalf("raw socket as %s: %v (the tests run as root with NET_RAW)", from, err)
	}
	defer pc.Close()
	b, err := (&icmp.Message{Type: typ, Code: code, Body: &icmp.DstUnreach{Data: quoted}}).Marshal(nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pc.WriteTo(b, &net.IPAddr{IP: dst.AsSlice()}); err != nil {
		t.Fatalf("send as %s: %v", from, err)
	}
}

// overhear reads the raw socket l of family fam until it has received a
// message for which match is true, given who sent it and to which address.
// The deadline only keeps a test whose packet never comes from hanging;
// nothing depends on how long it takes.
func overhear(t *testing.T, l *icmp.PacketConn, fam int, what string, match func(b []byte, from, to netip.Addr) bool) {
	t.Helper()
	if err := l.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	read := func(b []byte) (int, net.IP, net.Addr, error) {
		n, cm, src, err := l.IPv4PacketConn().ReadFrom(b)
		if cm == nil {
			return n, nil, src, err
		}
		return n, cm.Dst, src, err
	}
	if fam == 6 {
		read = func(b []byte) (int, net.IP, net.Addr, error) {
			n, cm, src, err := l.IPv6PacketConn().ReadFrom(b)
			if cm == nil {
				return n, nil, src, err
			}
			return n, cm.Dst, src, err
		}
		if err := l.IPv6PacketConn().SetControlMessage(ipv6.FlagDst, true); err != nil {
			t.Fatal(err)
		}
	} else if err := l.IPv4PacketConn().SetControlMessage(ipv4.FlagDst, true); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 1500)
	for {
		n, dst, a, err := read(buf)
		if err != nil {
			t.Fatalf("waiting for %s: %v", what, err)
		}
		var from, to netip.Addr
		if ip, ok := a.(*net.IPAddr); ok {
			from, _ = netip.AddrFromSlice(ip.IP)
			from = from.Unmap()
		}
		if dst != nil {
			to, _ = netip.AddrFromSlice(dst)
			to = to.Unmap()
		}
		if match(buf[:n], from, to) {
			return
		}
	}
}

// TestPingUnreachableIsLostAndCounted: a PING probe answered by an ICMP
// "destination unreachable" that quotes its echo request is lost (-1), and
// counted as unreachable: a run whose every probe was answered so fails with
// the reason host_unreachable (noReply); to 127.0.0.1 and to ::1.
//
// Loopback answers every echo request itself, so the test puts the
// unreachable in the Demux's queue ahead of that reply, with no clock:
//  1. The reader is held at both of its points (StallReaderForTest), as in
//     TestPingEchoTimeoutIsLost.
//  2. The test sends, from another loopback address (::1 for IPv6), an
//     unreachable that quotes an echo request to the target with the Conn's
//     identifier and sequence number 1 (the run's first probe), and waits
//     until a raw socket of its own, opened before the Demux's, has received
//     it. Linux hands an incoming ICMP packet to every raw socket of its
//     protocol in one pass of the same softirq, before the ICMP layer acts on
//     it (raw_local_deliver, raw6_local_deliver; Demux.Sync relies on the same
//     thing), and that pass walks the sockets newest first (raw_hash_sk adds
//     each at the head of its list): so the Demux's socket, opened after the
//     test's, already has the unreachable queued.
//  3. The probe runs (runCount, a timeout of an hour that only keeps a broken
//     probe from hanging the test). The test's raw socket then receives the
//     probe's echo request, which the probe sends after it has registered its
//     waiter.
//  4. The reader goes on. Its queue is first in, first out: the unreachable
//     reaches the probe before the loopback reply, which then finds no waiter.
//
// The Demux's socket is held while all this happens; were the host to receive
// more ICMP in that time than the socket's receive buffer holds, the kernel
// would drop packets and the test could fail falsely. A test container's
// loopback sees a few packets in that time, far from it.
func TestPingUnreachableIsLostAndCounted(t *testing.T) {
	for _, c := range []struct {
		name      string
		fam       int
		dst, from netip.Addr
		listen    string
		proto     int
	}{
		{"IPv4", 4, lo, netip.MustParseAddr("127.0.0.2"), "ip4:icmp", 1},
		{"IPv6", 6, netip.IPv6Loopback(), netip.IPv6Loopback(), "ip6:ipv6-icmp", 58},
	} {
		t.Run(c.name, func(t *testing.T) {
			bystander, err := icmp.ListenPacket(c.listen, "")
			if err != nil {
				t.Fatalf("raw ICMPv%d socket: %v (the CI container has NET_RAW and ::1)", c.fam, err)
			}
			t.Cleanup(func() { bystander.Close() })
			conn, err := icmpx.ListenRaw(c.fam) // after the bystander: the newer socket gets each packet first
			if err != nil {
				t.Fatalf("raw ICMPv%d socket: %v", c.fam, err)
			}
			d := icmpx.NewDemux(conn, c.dst)
			e := &icmpEcho{d: d, dst: c.dst, payload: []byte("cmt-unreachable"), release: func() {}}
			t.Cleanup(e.close)
			release := make(chan struct{})
			var once sync.Once
			letGo := func() { once.Do(func() { close(release) }) }
			t.Cleanup(letGo) // runs before e.close, which would wait for a reader held here
			wait := func() { <-release }
			d.StallReaderForTest(wait, wait)

			id := conn.ID()
			sendEchoUnreachable(t, c.fam, c.from, c.dst, id, 1)
			overhear(t, bystander, c.fam, "the unreachable", func(b []byte, from, to netip.Addr) bool {
				p, ok := icmpx.Parse(c.fam, b, from, time.Time{})
				return ok && to == c.dst && p.Kind == icmpx.KindUnreachable && p.ID == id && p.Seq == 1 && p.Dst == c.dst
			})

			ran := make(chan []float64, 1)
			// t.Context ends when the test does, also when it fails half-way: the
			// probe then gives up at once instead of after its hour.
			go func() { ran <- runCount(t.Context(), e, 1, time.Second, time.Hour) }()
			overhear(t, bystander, c.fam, "the probe's echo request", func(b []byte, _, to netip.Addr) bool {
				m, err := icmp.ParseMessage(c.proto, b)
				if err != nil || to != c.dst || (m.Type != ipv4.ICMPTypeEcho && m.Type != ipv6.ICMPTypeEchoRequest) {
					return false
				}
				echo, ok := m.Body.(*icmp.Echo)
				return ok && echo.ID == id && echo.Seq == 1
			})
			letGo()
			var rtts []float64
			select {
			case rtts = <-ran:
			case <-time.After(10 * time.Second): // only against a hang
				t.Fatal("the probe got neither the unreachable nor its reply")
			}
			if len(rtts) != 1 || rtts[0] != core.Lost {
				t.Fatalf("rtts = %v, want [%v]: a probe answered by an unreachable is lost", rtts, core.Lost)
			}
			if n := e.unreachable.Load(); n != 1 {
				t.Fatalf("%d probes counted as unreachable, want 1", n)
			}
			st, code, reason := core.Explain(context.Background(), e.noReply(1), proto.CodeInternal)
			if st != proto.StatusFailed || code != proto.CodeTimeout || reason != proto.ReasonHostUnreachable {
				t.Fatalf("a run whose one probe was unreachable: %s/%s/%q, want failed/timeout/%q", st, code, reason, proto.ReasonHostUnreachable)
			}
		})
	}
}
