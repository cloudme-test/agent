//go:build linux

package icmpx

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"testing"
	"time"

	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"
	"golang.org/x/sys/unix"

	"go.cloud.me/test-agent/probe/rxstamp"
)

// loopback is the loopback address of family fam.
func loopback(fam int) netip.Addr {
	if fam == 6 {
		return netip.IPv6Loopback()
	}
	return netip.MustParseAddr("127.0.0.1")
}

// injectUnreachable sends, from another loopback address (127.0.0.2; ::1 for
// IPv6), a "port unreachable" to dst that quotes a TCP segment to dst whose
// ports make k, as a router's REJECT answers a SYN: one packet, made by the
// test, which the kernel hands to every raw socket.
func injectUnreachable(t *testing.T, fam int, dst netip.Addr, k Key) {
	t.Helper()
	network, from := "ip4:icmp", "127.0.0.2"
	var typ icmp.Type = ipv4.ICMPTypeDestinationUnreachable
	code := 3
	var quoted []byte
	if fam == 6 {
		network, from = "ip6:ipv6-icmp", "::1"
		typ, code = ipv6.ICMPTypeDestinationUnreachable, 4
		quoted = quotedV6(ProtoTCP, dst, ports(uint16(k.A), uint16(k.B)))
	} else {
		quoted = quotedV4(ProtoTCP, dst, ports(uint16(k.A), uint16(k.B)))
	}
	pc, err := icmp.ListenPacket(network, from)
	if err != nil {
		t.Fatalf("raw socket as %s: %v (the tests run as root with NET_RAW)", from, err)
	}
	defer pc.Close()
	b := marshal(t, icmp.Message{Type: typ, Code: code, Body: &icmp.DstUnreach{Data: quoted}})
	if _, err := pc.WriteTo(b, &net.IPAddr{IP: dst.AsSlice()}); err != nil {
		t.Fatalf("send as %s: %v", from, err)
	}
}

// hold stops the reader at one point until released.
type hold struct {
	entered chan struct{} // a value each time the reader stops
	release chan struct{}
	done    bool
}

func newHold() *hold { return &hold{entered: make(chan struct{}, 64), release: make(chan struct{})} }

func (h *hold) wait() {
	select {
	case h.entered <- struct{}{}:
	default:
	}
	<-h.release
}

// let releases the reader for good (once; on the test's goroutine).
func (h *hold) let() {
	if !h.done {
		h.done = true
		close(h.release)
	}
}

// waitUntil fails the test unless ok becomes true within 5 s.
func waitUntil(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !ok(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%s: not within 5 s", what)
		}
	}
}

// TestSyncWaitsForTheReader: on raw sockets (IPv4 and IPv6) Sync returns only
// once the reader has handed on the message the kernel had queued, both while
// the message is still in the kernel's queue (the reader is held before its
// receive: SIOCINQ says so) and while the reader has taken it but not handed
// it on (the queue is empty: the counts of receives say so); then the
// message is in its waiter's channel.
func TestSyncWaitsForTheReader(t *testing.T) {
	for _, fam := range []int{4, 6} {
		for _, point := range []string{"receive", "hand"} {
			t.Run(fmt.Sprintf("v%d held before the %s", fam, point), func(t *testing.T) {
				if fam == 6 && !hasLoopback6() {
					t.Fatal("no ::1 in this network namespace: the CI containers and the OpenWrt guests have it")
				}
				c, err := ListenRaw(fam)
				if err != nil {
					t.Fatalf("raw socket: %v (the tests run as root with NET_RAW)", err)
				}
				dst := loopback(fam)
				k := Key{ProtoTCP, 40000 + fam, 443}
				h := newHold()
				// Held before the hand: in the parser, which the reader calls after
				// the read and before the hand, and only for this test's message (a
				// router's IPv6 traffic may reach the raw socket too).
				parse := func(fam int, b []byte, from netip.Addr, at time.Time) (Packet, bool) {
					p, ok := Parse(fam, b, from, at)
					if ok && point == "hand" && p.Key() == k {
						h.wait()
					}
					return p, ok
				}
				d := newDemux(c, dst, parse)
				defer d.Close()
				defer h.let() // before Close: Close waits for a read under way
				if point == "receive" {
					d.StallReaderForTest(h.wait, nil)
				}
				ch := d.Register(k)
				injectUnreachable(t, fam, dst, k)
				if point == "receive" {
					waitUntil(t, "the message in the kernel's queue", func() bool {
						n, err := c.s.queued()
						return err == nil && n > 0
					})
				} else {
					select {
					case <-h.entered:
					case <-time.After(5 * time.Second):
						t.Fatal("the reader did not read the message within 5 s")
					}
					if n, err := c.s.queued(); err != nil || n != 0 {
						t.Fatalf("queued = %d, %v with the message read, want an empty queue", n, err)
					}
				}
				synced := make(chan error, 1)
				go func() { synced <- d.Sync(context.Background()) }()
				select {
				case err := <-synced:
					t.Fatalf("Sync returned (%v) while the reader held the message", err)
				case <-time.After(100 * time.Millisecond):
				}
				h.let()
				select {
				case err := <-synced:
					if err != nil {
						t.Fatalf("Sync = %v", err)
					}
				case <-time.After(5 * time.Second):
					t.Fatal("Sync did not return within 5 s of the reader going on")
				}
				select {
				case p := <-ch:
					if p.Kind != KindUnreachable || p.Dst != dst {
						t.Fatalf("handed on %+v", p)
					}
				default:
					t.Fatal("Sync returned before the message was handed on")
				}
			})
		}
	}
}

// TestSyncEndsWithItsContext: a Sync whose reader never gets to the message
// ends with its context, and after syncLimit at the latest.
func TestSyncEndsWithItsContext(t *testing.T) {
	c, err := ListenRaw(4)
	if err != nil {
		t.Fatalf("raw socket: %v (the tests run as root with NET_RAW)", err)
	}
	dst := loopback(4)
	d := NewDemux(c, dst)
	defer d.Close()
	h := newHold()
	defer h.let()
	d.StallReaderForTest(h.wait, nil)
	injectUnreachable(t, 4, dst, Key{ProtoTCP, 40100, 443})
	waitUntil(t, "the message in the kernel's queue", func() bool {
		n, err := c.s.queued()
		return err == nil && n > 0
	})
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := d.Sync(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Sync with a 50 ms context = %v, want context.DeadlineExceeded", err)
	}
	defer func(l time.Duration) { syncLimit = l }(syncLimit)
	syncLimit = 50 * time.Millisecond
	if err := d.Sync(context.Background()); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Sync past syncLimit = %v, want context.DeadlineExceeded", err)
	}
	syncLimit = 5 * time.Second
	h.let()
	if err := d.Sync(context.Background()); err != nil {
		t.Fatalf("Sync once the reader goes on = %v", err)
	}
}

// TestSyncByMode: a raw socket can tell (Sync on an idle one returns nil), a
// ping socket cannot (the kernel refuses SIOCINQ on it: ErrSyncUnsupported,
// and its callers fall back to waiting), on IPv4 and IPv6; a closed Demux
// gives net.ErrClosed.
func TestSyncByMode(t *testing.T) {
	for _, fam := range []int{4, 6} {
		if fam == 6 && !hasLoopback6() {
			t.Fatal("no ::1 in this network namespace: the CI containers and the OpenWrt guests have it")
		}
		raw, err := ListenRaw(fam)
		if err != nil {
			t.Fatalf("raw socket: %v (the tests run as root with NET_RAW)", err)
		}
		d := NewDemux(raw, loopback(fam))
		if err := d.Sync(context.Background()); err != nil {
			t.Fatalf("v%d raw: Sync = %v", fam, err)
		}
		d.Close()
		if err := d.Sync(context.Background()); !errors.Is(err, net.ErrClosed) {
			t.Fatalf("v%d raw: Sync after Close = %v, want net.ErrClosed", fam, err)
		}
		ping, err := Listen(fam, true)
		if err != nil {
			t.Fatalf("v%d: no ICMP socket: %v", fam, err)
		}
		if ping.Mode() != ModePing {
			ping.Close()
			t.Fatal("no ping sockets here: net.ipv4.ping_group_range excludes this group (Docker and openwrt-exec-all.sh allow every group)")
		}
		d = NewDemux(ping, loopback(fam))
		if err := d.Sync(context.Background()); !errors.Is(err, ErrSyncUnsupported) {
			d.Close()
			t.Fatalf("v%d ping socket: Sync = %v, want ErrSyncUnsupported", fam, err)
		}
		d.Close()
	}
}

// flood sends echo replies from 127.0.0.2 to 127.0.0.1, 4 every 2 ms (about
// 2000 a second, answering nothing) until the test ends: ICMP traffic that
// every raw socket gets, as on a busy node.
func flood(t *testing.T) {
	t.Helper()
	pc, err := icmp.ListenPacket("ip4:icmp", "127.0.0.2")
	if err != nil {
		t.Fatalf("raw socket as 127.0.0.2: %v (the tests run as root with NET_RAW)", err)
	}
	b := marshal(t, icmp.Message{Type: ipv4.ICMPTypeEchoReply, Body: &icmp.Echo{ID: 4242, Seq: 1, Data: []byte("flood")}})
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		tk := time.NewTicker(2 * time.Millisecond)
		defer tk.Stop()
		for {
			for range 4 {
				pc.WriteTo(b, &net.IPAddr{IP: net.IPv4(127, 0, 0, 1)})
			}
			select {
			case <-stop:
				return
			case <-tk.C:
			}
		}
	}()
	t.Cleanup(func() {
		close(stop)
		<-done
		pc.Close()
	})
}

// TestSyncUnderTraffic: while ICMP keeps coming faster than a slow reader
// (2 ms a message) reads it, the queue never drains, and Sync still returns
// soon after the reader has handed on the message the caller waits for: the
// first message stamped after Sync began comes behind it. (Waiting for an
// empty queue ran to Sync's limit here.)
func TestSyncUnderTraffic(t *testing.T) {
	defer rxstamp.Hold()() // every packet stamped on arrival, as traceprobe holds it
	c, err := ListenRaw(4)
	if err != nil {
		t.Fatalf("raw socket: %v (the tests run as root with NET_RAW)", err)
	}
	if !c.EnableRxStamps() || !c.s.(*linuxSock).arrivals.Load() {
		c.Close()
		t.Fatal("no arrival stamps on a raw socket with the holder held")
	}
	if !c.s.clockSteady() {
		c.Close()
		t.Fatal("the real-time clock watch is not armed (timerfd with TFD_TIMER_CANCEL_ON_SET, Linux 3.0)")
	}
	dst := loopback(4)
	d := NewDemux(c, dst)
	defer d.Close()
	d.StallReaderForTest(nil, func() { time.Sleep(2 * time.Millisecond) })
	k := Key{ProtoTCP, 40300, 443}
	ch := d.Register(k)
	flood(t)
	waitUntil(t, "the traffic in the kernel's queue", func() bool {
		n, err := c.s.queued()
		return err == nil && n > 0
	})
	injectUnreachable(t, 4, dst, k)
	// Sync's own 2 s would make this a bound on how fast a busy host reads the
	// backlog ahead of the message; 30 s only stops a Sync that never ends.
	restore := syncLimit
	t.Cleanup(func() { syncLimit = restore })
	syncLimit = 30 * time.Second
	if err := d.Sync(context.Background()); err != nil {
		t.Fatalf("Sync = %v, want done while the queue has not drained", err)
	}
	select {
	case p := <-ch:
		if p.Kind != KindUnreachable {
			t.Fatalf("handed on %+v", p)
		}
	default:
		t.Fatal("Sync returned before the message was handed on")
	}
}

// TestSyncDropsAreReported: a raw socket reports the messages it dropped for
// want of room (SO_RXQ_OVFL): with the smallest receive buffer and the
// reader held before its receive, a burst overflows the queue, and the first
// message queued after the reader drained it carries the drop count
// (Demux.Drops, which traceprobe's RefusedAfterDrops counts with).
func TestSyncDropsAreReported(t *testing.T) {
	c, err := ListenRaw(4)
	if err != nil {
		t.Fatalf("raw socket: %v (the tests run as root with NET_RAW)", err)
	}
	ls := c.s.(*linuxSock)
	if !ls.ovfl {
		c.Close()
		t.Fatal("the kernel refused SO_RXQ_OVFL (Linux 2.6.33)")
	}
	_ = ls.rc.Control(func(fd uintptr) { _ = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_RCVBUF, 1) })
	dst := loopback(4)
	d := NewDemux(c, dst)
	defer d.Close()
	h := newHold()
	defer h.let()
	d.StallReaderForTest(h.wait, nil)
	for i := range 20 {
		injectUnreachable(t, 4, dst, Key{ProtoTCP, 40400 + i, 443})
	}
	if n, known := d.Drops(); n != 0 {
		t.Fatalf("Drops = %d, %v before anything was read", n, known)
	}
	h.let()
	waitUntil(t, "the burst read", func() bool {
		n, err := c.s.queued()
		return err == nil && n == 0
	})
	injectUnreachable(t, 4, dst, Key{ProtoTCP, 40499, 443}) // queued after the drops: it carries their count
	waitUntil(t, "the drops reported", func() bool {
		n, known := d.Drops()
		return known && n > 0
	})
}

// TestSyncArrivalsNeedTheHolderFirst: a socket's stamps count as arrivals
// (which Sync and rxstamp.Adjust rely on) only when the kernel was stamping on
// arrival before the socket was opened, not merely by the time it asked for
// stamps: a packet queued in between is stamped when read.
func TestSyncArrivalsNeedTheHolderFirst(t *testing.T) {
	release := rxstamp.Hold()
	defer release()
	held, err := ListenRaw(4) // opened with the holder held
	if err != nil {
		t.Fatalf("raw socket: %v (the tests run as root with NET_RAW)", err)
	}
	defer held.Close()
	if !held.s.(*linuxSock).onAtOpen || !held.EnableRxStamps() || !held.s.(*linuxSock).arrivals.Load() {
		t.Fatal("a socket opened with the holder held: its stamps are not taken for arrivals")
	}
	early, err := ListenRaw(4)
	if err != nil {
		t.Fatalf("raw socket: %v", err)
	}
	defer early.Close()
	ls := early.s.(*linuxSock)
	ls.onAtOpen = false // as if opened before anything held the kernel's stamping on
	if !early.EnableRxStamps() {
		t.Fatal("the kernel refused receive stamps")
	}
	if ls.arrivals.Load() {
		t.Fatal("a socket opened before the stamping was on: its stamps are taken for arrivals")
	}
}

// TestSyncClockOffsetChange: a socket's stamps stop counting for Sync once the
// real-time clock's offset from the monotonic clock moved since the socket was
// opened, either way, as a setting of the clock does, even before the kernel
// tells the timerfd; the offset as it was keeps them.
func TestSyncClockOffsetChange(t *testing.T) {
	for _, c := range []struct {
		name   string
		moved  time.Duration
		steady bool
	}{
		{"unchanged", 0, true},
		{"within the slack", offsetSlack / 2, true},
		{"set back 5 ms", -5 * time.Millisecond, false},
		{"set ahead 5 ms", 5 * time.Millisecond, false},
	} {
		c0, err := ListenRaw(4)
		if err != nil {
			t.Fatalf("raw socket: %v (the tests run as root with NET_RAW)", err)
		}
		ls := c0.s.(*linuxSock)
		ls.offset = func() int64 { return ls.offset0 + int64(c.moved) }
		got := ls.clockSteady()
		again := ls.clockSteady()
		c0.Close()
		if got != c.steady || again != c.steady {
			t.Errorf("%s: clockSteady = %v, then %v; want %v", c.name, got, again, c.steady)
		}
	}
}
