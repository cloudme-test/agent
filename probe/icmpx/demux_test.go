package icmpx

import (
	"fmt"
	"net"
	"net/netip"
	"sync"
	"testing"
	"time"

	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"

	"go.cloud.me/test-agent/probe/rxstamp"
)

// The tests in this file feed a Demux echo replies that loopback never
// produces: copies of one reply, replies out of order, late ones, replies of
// other pingers, and ICMP errors from routers, in IPv4 and in IPv6. What they
// hold the Demux to (icmpx.go):
//   - hand gives a packet to the waiter registered under its key and to no
//     other; an echo reply's key is its identifier and sequence number
//     (Packet.Key, EchoKey), with the identifier left out on a ping socket,
//     whose kernel replaces it and delivers only the socket's own replies; an
//     ICMP error's key is that of the echo request it quotes (parseQuoted);
//   - a waiter gets one packet, the first (Register: a channel of one; hand
//     drops a packet that finds it full, "duplicate"), and a duplicate never
//     holds the reader up;
//   - a packet for a key nobody has registered, or no longer has
//     (Unregister: the probe has its sample, or gave up and was counted
//     lost), and one that does not concern the target (an echo reply from
//     another host, an error quoting a packet to another host), are dropped.
//
// pingprobe's echo works this way: Register(EchoKey(seq)), send, take one
// packet or time out, Unregister; runCount keeps all the probes of a run in
// flight at once.
//
// feedSock gives the reader exactly the messages a test feeds it, in that
// order, and flush tells when all of them have been handed on: no network,
// no clock, no sleeping.

// fedMsg is one message feedSock's reader returns.
type fedMsg struct {
	b    []byte
	from netip.Addr
	at   time.Time // receive time; the tests tell copies of one reply apart by it
}

// feedSock is a socket whose reader gets the messages the test feeds it,
// one by one through an unbuffered channel. The reader asks for the next
// message only once hand has returned for the last one, so when flush has
// passed it one more message, every message fed before is in its waiter's
// channel or was dropped.
type feedSock struct {
	in     chan fedMsg
	hooks  readHooks
	once   sync.Once
	closed chan struct{}
}

func newFeedSock() *feedSock { return &feedSock{in: make(chan fedMsg), closed: make(chan struct{})} }

func (s *feedSock) writeTo([]byte, net.Addr) error { return nil }
func (s *feedSock) setTTL(int, int) error          { return nil }
func (s *feedSock) read(b []byte) (int, netip.Addr, time.Time, time.Time, bool, error) {
	s.hooks.begins()
	select {
	case m := <-s.in:
		return copy(b, m.b), m.from, m.at, m.at, false, nil
	case <-s.closed:
		s.hooks.tookNone()
		return 0, netip.Addr{}, time.Time{}, time.Time{}, false, net.ErrClosed
	}
}
func (s *feedSock) hook(h readHooks)               { s.hooks = h; h.parked() }
func (s *feedSock) queued() (int, error)           { return 0, ErrSyncUnsupported }
func (s *feedSock) lastRead() readInfo             { return readInfo{} }
func (s *feedSock) clockSteady() bool              { return false }
func (s *feedSock) enableStamps(rxstamp.Mode) bool { return false }
func (s *feedSock) close() error {
	s.once.Do(func() { close(s.closed) })
	return nil
}

// fedStuck bounds the waits on the reader. It only keeps a broken Demux, one
// whose reader blocks handing a packet on, from hanging the test; no outcome
// depends on how long anything takes.
const fedStuck = 10 * time.Second

// feed passes m to the reader.
func (s *feedSock) feed(t *testing.T, m fedMsg) {
	t.Helper()
	select {
	case s.in <- m:
	case <-time.After(fedStuck):
		t.Fatalf("the reader took no message in %v: it is stuck handing the last one on", fedStuck)
	}
}

// flush returns once the reader has handed on or dropped every message fed
// before: it feeds one more, without a sender, which hand drops at once.
func (s *feedSock) flush(t *testing.T) {
	t.Helper()
	s.feed(t, fedMsg{})
}

// fedFamily is an address family the tests run in: the Demux's target (the
// address the guard checked), a host the Demux never sends to, and a router
// on the way to the target.
type fedFamily struct {
	name                  string
	fam                   int
	target, other, router netip.Addr
}

var fedFamilies = []fedFamily{
	{"IPv4", 4, netip.MustParseAddr("192.0.2.1"), netip.MustParseAddr("198.51.100.7"), netip.MustParseAddr("203.0.113.5")},
	{"IPv6", 6, netip.MustParseAddr("2001:db8::1"), netip.MustParseAddr("2001:db8:7::7"), netip.MustParseAddr("2001:db8:5::5")},
}

var fedT0 = time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)

// fedAt is the receive time of a fed message, n ms after fedT0.
func fedAt(n int) time.Time { return fedT0.Add(time.Duration(n) * time.Millisecond) }

// fedDemux is a Demux on a feedSock of family f and mode whose Conn sends the
// echo identifier id. It is closed when the test ends.
func fedDemux(t *testing.T, f fedFamily, mode Mode, id int) (*Demux, *feedSock) {
	t.Helper()
	s := newFeedSock()
	c := newConn(s, f.fam, mode)
	c.id = id
	d := NewDemux(c, f.target)
	t.Cleanup(func() {
		closed := make(chan struct{})
		go func() { d.Close(); close(closed) }()
		select {
		case <-closed:
		case <-time.After(fedStuck):
			t.Errorf("Close did not return in %v: the reader is stuck handing a packet on", fedStuck)
		}
	})
	return d, s
}

// fedReply is an echo reply of family f with identifier id and sequence number
// seq from from, received n ms after fedT0.
func fedReply(t *testing.T, f fedFamily, from netip.Addr, id, seq, n int) fedMsg {
	t.Helper()
	var typ icmp.Type = ipv4.ICMPTypeEchoReply
	if f.fam == 6 {
		typ = ipv6.ICMPTypeEchoReply
	}
	b := marshal(t, icmp.Message{Type: typ, Body: &icmp.Echo{ID: id, Seq: seq, Data: []byte("cmt-demux")}})
	return fedMsg{b: b, from: from, at: fedAt(n)}
}

// fedError is an ICMP error of family f and kind (KindUnreachable: host
// unreachable; KindTimeExceeded) from from that quotes an echo request to dst
// with identifier id and sequence number seq, received n ms after fedT0.
func fedError(t *testing.T, f fedFamily, kind Kind, from, dst netip.Addr, id, seq, n int) fedMsg {
	t.Helper()
	var m icmp.Message
	switch {
	case f.fam == 4 && kind == KindUnreachable:
		m = icmp.Message{Type: ipv4.ICMPTypeDestinationUnreachable, Code: 1, Body: &icmp.DstUnreach{Data: quotedV4(ProtoICMP, dst, echoHdr(uint16(id), uint16(seq)))}}
	case f.fam == 4:
		m = icmp.Message{Type: ipv4.ICMPTypeTimeExceeded, Body: &icmp.TimeExceeded{Data: quotedV4(ProtoICMP, dst, echoHdr(uint16(id), uint16(seq)))}}
	case kind == KindUnreachable:
		m = icmp.Message{Type: ipv6.ICMPTypeDestinationUnreachable, Code: 3, Body: &icmp.DstUnreach{Data: quotedV6(ProtoICMPv6, dst, echoHdr6(uint16(id), uint16(seq)))}}
	default:
		m = icmp.Message{Type: ipv6.ICMPTypeTimeExceeded, Body: &icmp.TimeExceeded{Data: quotedV6(ProtoICMPv6, dst, echoHdr6(uint16(id), uint16(seq)))}}
	}
	return fedMsg{b: marshal(t, m), from: from, at: fedAt(n)}
}

// fedWaiting takes the packet in ch if there is one, without waiting: after
// a flush the reader has put there all it ever will.
func fedWaiting(ch <-chan Packet) (Packet, bool) {
	select {
	case p := <-ch:
		return p, true
	default:
		return Packet{}, false
	}
}

func fedShow(p Packet) string {
	return fmt.Sprintf("kind %d id %#x seq %d from %s received at +%v", p.Kind, p.ID, p.Seq, p.From, p.At.Sub(fedT0))
}

// wantPacket reports an error unless ch holds exactly one packet: one of kind
// for sequence number seq, received n ms after fedT0 (and from from, when
// from is valid).
func wantPacket(t *testing.T, what string, ch <-chan Packet, kind Kind, from netip.Addr, seq, n int) {
	t.Helper()
	p, ok := fedWaiting(ch)
	if !ok {
		t.Errorf("%s: no packet, want kind %d seq %d received at +%dms", what, kind, seq, n)
		return
	}
	if p.Kind != kind || p.Seq != seq || !p.At.Equal(fedAt(n)) || (from.IsValid() && p.From != from) {
		t.Errorf("%s: got %s, want kind %d seq %d received at +%dms", what, fedShow(p), kind, seq, n)
	}
	if q, ok := fedWaiting(ch); ok {
		t.Errorf("%s: a second packet (%s) after the first: a probe takes one", what, fedShow(q))
	}
}

// wantOne reports an error unless ch holds exactly one packet: the echo
// reply with sequence number seq received n ms after fedT0.
func wantOne(t *testing.T, what string, ch <-chan Packet, seq, n int) {
	t.Helper()
	wantPacket(t, what, ch, KindEchoReply, netip.Addr{}, seq, n)
}

// wantNone reports an error if ch holds a packet.
func wantNone(t *testing.T, what string, ch <-chan Packet) {
	t.Helper()
	if p, ok := fedWaiting(ch); ok {
		t.Errorf("%s: got %s, want nothing", what, fedShow(p))
	}
}

// TestDemuxDuplicateReplyCountsOnce: copies of one echo reply (a network that
// duplicates packets) reach its probe once, as the first copy; they neither
// go to the next probe's waiter nor hold the reader up for the replies behind
// them. Once the probe has its sample and has unregistered, as pingprobe's
// echo does, a copy that comes later reaches no one.
func TestDemuxDuplicateReplyCountsOnce(t *testing.T) {
	for _, f := range fedFamilies {
		t.Run(f.name, func(t *testing.T) {
			const id = 0x4d2
			d, s := fedDemux(t, f, ModeRaw, id)
			k1, k2 := d.EchoKey(1), d.EchoKey(2)
			ch1, ch2 := d.Register(k1), d.Register(k2)
			s.feed(t, fedReply(t, f, f.target, id, 1, 10))
			s.feed(t, fedReply(t, f, f.target, id, 1, 11)) // copies of the same reply
			s.feed(t, fedReply(t, f, f.target, id, 1, 12))
			s.flush(t)
			wantOne(t, "dup/probe 1 takes the first copy", ch1, 1, 10)
			wantNone(t, "dup/probe 2 after probe 1's copies", ch2)

			d.Unregister(k1) // probe 1 has its sample
			s.feed(t, fedReply(t, f, f.target, id, 1, 13))
			s.feed(t, fedReply(t, f, f.target, id, 2, 20))
			s.flush(t)
			wantNone(t, "dup/probe 1 after it unregistered", ch1)
			wantOne(t, "dup/probe 2 takes its own reply", ch2, 2, 20)
		})
	}
}

// TestDemuxOutOfOrderRepliesFindTheirProbes: replies that come back in
// another order than their requests went out (runCount keeps every probe of
// a run in flight) each reach the probe of their own sequence number.
func TestDemuxOutOfOrderRepliesFindTheirProbes(t *testing.T) {
	for _, f := range fedFamilies {
		t.Run(f.name, func(t *testing.T) {
			const id = 0x4d2
			d, s := fedDemux(t, f, ModeRaw, id)
			chs := map[int]<-chan Packet{}
			for seq := 1; seq <= 4; seq++ {
				chs[seq] = d.Register(d.EchoKey(seq))
			}
			arrivals := []struct{ seq, n int }{{3, 10}, {1, 11}, {4, 12}, {2, 13}}
			for _, a := range arrivals {
				s.feed(t, fedReply(t, f, f.target, id, a.seq, a.n))
			}
			s.flush(t)
			for _, a := range arrivals {
				wantOne(t, fmt.Sprintf("order/probe %d", a.seq), chs[a.seq], a.seq, a.n)
			}
		})
	}
}

// TestDemuxLateReplyAfterTimeout: the reply of a probe that timed out and
// unregistered (pingprobe's echo returned core.Lost) reaches no one: not the
// forgotten waiter, which would make the lost sample an answer, and not the
// probe registered after it, which would take it for its own.
func TestDemuxLateReplyAfterTimeout(t *testing.T) {
	for _, f := range fedFamilies {
		t.Run(f.name, func(t *testing.T) {
			const id = 0x4d2
			d, s := fedDemux(t, f, ModeRaw, id)
			k1 := d.EchoKey(1)
			ch1 := d.Register(k1)
			d.Unregister(k1) // probe 1 timed out: lost
			ch2 := d.Register(d.EchoKey(2))
			s.feed(t, fedReply(t, f, f.target, id, 1, 10)) // probe 1's reply, too late
			s.flush(t)
			wantNone(t, "late/probe 1, lost before its reply came", ch1)
			wantNone(t, "late/probe 2, before its own reply", ch2)
			s.feed(t, fedReply(t, f, f.target, id, 2, 20))
			s.flush(t)
			wantOne(t, "late/probe 2 takes its own reply", ch2, 2, 20)
		})
	}
}

// TestDemuxDropsOtherStreams: a raw socket sees every ICMP packet the host
// receives, so a Demux on one gets the echo replies of other pingers too
// (another process, another Demux) and replies from hosts it never sent to.
// It takes only the replies that carry its own identifier and come from its
// target. On a ping socket the kernel replaces the identifier and delivers
// only the socket's own replies (package comment, EchoKey): there the Demux
// ignores the identifier, by design, and still drops other hosts' replies.
func TestDemuxDropsOtherStreams(t *testing.T) {
	for _, f := range fedFamilies {
		t.Run(f.name, func(t *testing.T) {
			const idA, idB, idOther = 0x1111, 0x2222, 0x3333
			a, sa := fedDemux(t, f, ModeRaw, idA)
			b, sb := fedDemux(t, f, ModeRaw, idB)
			cha, chb := a.Register(a.EchoKey(7)), b.Register(b.EchoKey(7))
			// Two raw sockets see the same packets.
			both := func(m fedMsg) { sa.feed(t, m); sb.feed(t, m) }
			both(fedReply(t, f, f.target, idB, 7, 10))     // B's reply
			both(fedReply(t, f, f.target, idOther, 7, 11)) // another process pinging the same target
			both(fedReply(t, f, f.other, idA, 7, 12))      // from another host, with A's identifier
			both(fedReply(t, f, f.other, idB, 7, 13))      // ... and with B's
			sa.flush(t)
			sb.flush(t)
			wantNone(t, "other/A, after replies of B, another process and another host", cha)
			wantOne(t, "other/B takes its reply", chb, 7, 10)
			both(fedReply(t, f, f.target, idA, 7, 20)) // A's reply
			sa.flush(t)
			sb.flush(t)
			wantOne(t, "other/A takes its reply", cha, 7, 20)
			wantNone(t, "other/B after A's reply", chb)

			p, sp := fedDemux(t, f, ModePing, idA)
			chp := p.Register(p.EchoKey(7))
			sp.feed(t, fedReply(t, f, f.other, idOther, 7, 30))
			sp.flush(t)
			wantNone(t, "other/ping socket, a reply from another host", chp)
			sp.feed(t, fedReply(t, f, f.target, idOther, 7, 31)) // the identifier the kernel chose, not the Conn's
			sp.flush(t)
			wantOne(t, "other/ping socket takes its reply with the kernel's identifier", chp, 7, 31)
		})
	}
}

// TestDemuxICMPErrorGoesToTheProbeItQuotes: an ICMP error (a router's
// "unreachable", a "time exceeded") answers the probe whose echo request it
// quotes: Parse gives it the quoted identifier, sequence number and
// destination (parseQuoted), so hand keys it as that probe's reply and checks
// the quoted destination, not the router that sent it, against the target.
// It is that probe's one packet, as a reply would be (pingprobe's echo then
// counts the probe lost, and an "unreachable" towards the reason
// host_unreachable); a reply after it is a duplicate. Errors about another
// pinger's echo, or about an echo to another host, are dropped. Raw sockets
// only: a ping socket's queue never holds ICMP errors (Sync's comment). This
// is also the path of traceroute's and MTR's ICMP probes (traceprobe's
// icmpProber: echo requests with a TTL, answered by time exceeded).
func TestDemuxICMPErrorGoesToTheProbeItQuotes(t *testing.T) {
	for _, f := range fedFamilies {
		t.Run(f.name, func(t *testing.T) {
			const id, idOther = 0x4d2, 0x3333
			d, s := fedDemux(t, f, ModeRaw, id)
			ch1, ch2 := d.Register(d.EchoKey(1)), d.Register(d.EchoKey(2))
			s.feed(t, fedError(t, f, KindUnreachable, f.router, f.target, idOther, 2, 10)) // about another pinger's echo
			s.feed(t, fedError(t, f, KindUnreachable, f.router, f.other, id, 2, 11))       // about an echo to another host
			s.feed(t, fedError(t, f, KindUnreachable, f.router, f.target, id, 2, 12))      // about probe 2
			s.feed(t, fedReply(t, f, f.target, id, 2, 13))                                 // probe 2's reply, after that
			s.feed(t, fedError(t, f, KindTimeExceeded, f.router, f.target, id, 1, 14))     // about probe 1
			s.flush(t)
			wantPacket(t, "error/probe 2 takes the unreachable about it, from the router", ch2, KindUnreachable, f.router, 2, 12)
			wantPacket(t, "error/probe 1 takes the time exceeded about it, from the router", ch1, KindTimeExceeded, f.router, 1, 14)
		})
	}
}

// fedQuoting is an ICMP "destination unreachable" of family f from from that
// quotes an ICMP message of type typ to dst whose bytes 4 to 8 are id and
// seq: where an echo request has its identifier and sequence number.
func fedQuoting(t *testing.T, f fedFamily, from, dst netip.Addr, typ byte, id, seq, n int) fedMsg {
	t.Helper()
	h := echoHdr(uint16(id), uint16(seq))
	h[0] = typ
	var m icmp.Message
	if f.fam == 6 {
		m = icmp.Message{Type: ipv6.ICMPTypeDestinationUnreachable, Code: 3, Body: &icmp.DstUnreach{Data: quotedV6(ProtoICMPv6, dst, h)}}
	} else {
		m = icmp.Message{Type: ipv4.ICMPTypeDestinationUnreachable, Code: 1, Body: &icmp.DstUnreach{Data: quotedV4(ProtoICMP, dst, h)}}
	}
	return fedMsg{b: marshal(t, m), from: from, at: fedAt(n)}
}

// TestDemuxErrorQuotingNoEchoRequestIsDropped: only an echo request is a
// probe of ours, so only an ICMP error that quotes an echo request answers
// one. An error about another ICMP message to the target whose bytes 4 to 8
// happen to be a probe's identifier and sequence number is dropped: an echo
// reply (the target pinged this node, and a router refused the node's reply
// to it), or, for IPv6, a neighbor solicitation (here one whose reserved
// field the test sets to the probe's identifier and sequence number). Until
// v1.5 parseQuoted read those bytes whatever the quoted type was, and gave
// such an error to the probe.
func TestDemuxErrorQuotingNoEchoRequestIsDropped(t *testing.T) {
	for _, c := range []struct {
		name string
		f    fedFamily
		typ  byte
	}{
		{"IPv4/echo reply", fedFamilies[0], byte(ipv4.ICMPTypeEchoReply)},
		{"IPv6/echo reply", fedFamilies[1], byte(ipv6.ICMPTypeEchoReply)},
		{"IPv6/neighbor solicitation", fedFamilies[1], byte(ipv6.ICMPTypeNeighborSolicitation)},
	} {
		t.Run(c.name, func(t *testing.T) {
			const id = 0x4d2
			f := c.f
			d, s := fedDemux(t, f, ModeRaw, id)
			ch := d.Register(d.EchoKey(1))
			s.feed(t, fedQuoting(t, f, f.router, f.target, c.typ, id, 1, 10))
			s.flush(t)
			wantNone(t, "an error that quotes no echo request", ch)
			s.feed(t, fedError(t, f, KindUnreachable, f.router, f.target, id, 1, 20)) // one that quotes the probe's echo request
			s.flush(t)
			wantPacket(t, "the error about the probe", ch, KindUnreachable, f.router, 1, 20)
		})
	}
}
