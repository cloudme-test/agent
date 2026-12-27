//go:build darwin

package icmpx

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"testing"
	"time"

	"go.cloud.me/test-agent/egress"
	"golang.org/x/sys/unix"
)

func openDemux(t *testing.T, fam int, ping, stamps bool) *Demux {
	t.Helper()
	c, err := Listen(fam, ping)
	if err != nil {
		t.Fatalf("no ICMPv%d socket for an ordinary account: %v", fam, err)
	}
	if stamps && !c.EnableRxStamps() {
		c.Close()
		t.Fatal("the kernel refused receive stamps")
	}
	d := NewDemux(c, loopback(fam))
	t.Cleanup(func() { d.Close() })
	return d
}

// provokeUnreachable sends a UDP datagram to a closed port of the loopback
// address, which the system answers with "port unreachable", and returns the
// key of that answer once register has been called with it.
func provokeUnreachable(t *testing.T, fam int, register func(Key)) {
	t.Helper()
	l, err := net.ListenUDP("udp", &net.UDPAddr{IP: loopback(fam).AsSlice()})
	if err != nil {
		t.Fatal(err)
	}
	closed := l.LocalAddr().(*net.UDPAddr)
	l.Close()
	c, err := net.DialUDP("udp", nil, closed)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	register(Key{ProtoUDP, c.LocalAddr().(*net.UDPAddr).Port, closed.Port})
	if _, err := c.Write([]byte("probe")); err != nil {
		t.Fatal(err)
	}
}

// TestEchoStampIsTheArrival: an echo reply carries the time it reached the
// socket, however late it is read, and a socket without stamps says so.
func TestEchoStampIsTheArrival(t *testing.T) {
	const late = 60 * time.Millisecond
	for _, fam := range []int{4, 6} {
		for _, stamps := range []bool{true, false} {
			t.Run(fmt.Sprintf("v%d stamps=%v", fam, stamps), func(t *testing.T) {
				d := openDemux(t, fam, true, stamps)
				if p, _, ok := echoStamped(t, d, 1, 2*time.Second); !ok || p.Kernel != stamps {
					t.Fatalf("%+v %v", p, ok)
				}
				d.StallReaderForTest(func() { time.Sleep(late) }, nil) // each read comes late
				for seq := 2; seq <= 4; seq++ {
					p, sent, ok := echoStamped(t, d, seq, 5*time.Second)
					if !ok || p.Kind != KindEchoReply || p.Kernel != stamps || p.At.Before(sent) || p.At.After(p.UserAt) {
						t.Fatalf("reply %d: %+v %v (sent %v)", seq, p, ok, sent)
					}
					rtt, kernel := p.RTT(sent)
					if kernel != stamps || !stamps && rtt != p.UserAt.Sub(sent) {
						t.Fatalf("reply %d: RTT %v kernel %v", seq, rtt, kernel)
					}
					if wait := p.UserAt.Sub(p.At); stamps && p.UserAt.Sub(sent) > late && wait < late/2 {
						t.Errorf("reply %d: read %v after the send, its stamp only %v before that", seq, p.UserAt.Sub(sent), wait)
					}
				}
			})
		}
	}
}

// TestPingsAreToldApart: macOS gives every ICMP socket the replies to every
// ping on the machine. Two pings of the same address with the same sequence
// numbers each take their own reply only.
func TestPingsAreToldApart(t *testing.T) {
	for _, fam := range []int{4, 6} {
		a, b := openDemux(t, fam, true, true), openDemux(t, fam, true, true)
		if a.Conn().Mode() != ModeRaw || a.EchoKey(1) == b.EchoKey(1) {
			t.Fatalf("v%d: mode %v, keys %v %v", fam, a.Conn().Mode(), a.EchoKey(1), b.EchoKey(1))
		}
		waiting := b.Register(b.EchoKey(1))
		if _, _, ok := echoStamped(t, a, 1, 2*time.Second); !ok {
			t.Fatalf("v%d: no reply to the first ping", fam)
		}
		select {
		case p := <-waiting:
			t.Fatalf("v%d: the second ping took the first one's reply: %+v", fam, p)
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// TestErrorsQuotingUDP: the socket gets ICMP errors for the probes of other
// protocols, which traceroute reads, stamped too.
func TestErrorsQuotingUDP(t *testing.T) {
	for _, fam := range []int{4, 6} {
		d := openDemux(t, fam, false, true)
		var ch <-chan Packet
		provokeUnreachable(t, fam, func(k Key) { ch = d.Register(k) })
		select {
		case p := <-ch:
			if p.Kind != KindUnreachable || !p.Kernel || p.From != loopback(fam) || p.Dst != loopback(fam) {
				t.Fatalf("v%d: %+v", fam, p)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("v%d: no port unreachable", fam)
		}
	}
}

// TestSyncWaitsForTheReader is sync_linux_test.go's, with an ICMP error an
// ordinary account can cause.
func TestSyncWaitsForTheReader(t *testing.T) {
	for _, fam := range []int{4, 6} {
		for _, point := range []string{"receive", "hand"} {
			t.Run(fmt.Sprintf("v%d held before the %s", fam, point), func(t *testing.T) {
				d := openDemux(t, fam, false, true)
				h := newHold()
				defer h.let() // before Close: Close waits for a read under way
				if point == "receive" {
					d.StallReaderForTest(h.wait, nil)
				} else {
					d.StallReaderForTest(nil, h.wait)
				}
				var ch <-chan Packet
				provokeUnreachable(t, fam, func(k Key) { ch = d.Register(k) })
				select {
				case <-h.entered:
				case <-time.After(5 * time.Second):
					t.Fatal("the reader did not get to the message within 5 s")
				}
				synced := make(chan error, 1)
				go func() { synced <- d.Sync(context.Background()) }()
				select {
				case err := <-synced:
					t.Fatalf("Sync returned (%v) while the reader held the message", err)
				case <-time.After(errorLead + 100*time.Millisecond):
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
					if p.Kind != KindUnreachable {
						t.Fatalf("handed on %+v", p)
					}
				default:
					t.Fatal("Sync returned before the message was handed on")
				}
			})
		}
	}
}

// TestSyncAllowsForTheErrorFirst: the packet of an ICMP error comes a moment
// after the error the caller saw. One that arrives shortly after Sync was
// called is still waited for; with an idle socket Sync ends soon after that
// moment, and at once when the socket is closed.
func TestSyncAllowsForTheErrorFirst(t *testing.T) {
	d := openDemux(t, 4, false, true)
	synced := make(chan error, 1)
	go func() { synced <- d.Sync(context.Background()) }()
	time.Sleep(errorLead / 5)
	var ch <-chan Packet
	provokeUnreachable(t, 4, func(k Key) { ch = d.Register(k) })
	if err := <-synced; err != nil {
		t.Fatalf("Sync = %v", err)
	}
	select {
	case <-ch:
	default:
		t.Fatal("Sync did not wait for the packet that came after the error")
	}
	ctx, cancel := context.WithTimeout(context.Background(), errorLead/5)
	defer cancel()
	if err := d.Sync(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Sync with a context shorter than the moment = %v", err)
	}
	d.Close()
	start := time.Now()
	if err := d.Sync(context.Background()); !errors.Is(err, net.ErrClosed) || time.Since(start) >= errorLead {
		t.Fatalf("Sync after Close = %v after %v", err, time.Since(start))
	}
}

// TestReceiveBuffer: a burst of ICMP while the reader is held up is not lost.
// The system's own 8 KiB hold some 50 small messages.
func TestReceiveBuffer(t *testing.T) {
	d := openDemux(t, 4, false, true)
	var size int
	if err := d.c.s.(*darwinSock).rc.Control(func(fd uintptr) {
		size, _ = unix.GetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_RCVBUF)
	}); err != nil || size < receiveBuffer {
		t.Fatalf("receive buffer %d, %v; want %d", size, err, receiveBuffer)
	}
	h := newHold()
	defer h.let()
	d.StallReaderForTest(h.wait, nil)
	const n = 200
	var chs []<-chan Packet
	for seq := 1; seq <= n; seq++ {
		chs = append(chs, d.Register(d.EchoKey(seq)))
		if _, err := d.SendEcho(seq, 0, make([]byte, 56)); err != nil {
			t.Fatal(err)
		}
		if seq%20 == 0 {
			time.Sleep(time.Millisecond)
		}
	}
	h.let()
	got := 0
	end := time.After(5 * time.Second)
	for _, ch := range chs {
		select {
		case <-ch:
			got++
		case <-end:
			t.Fatalf("%d of %d replies after a held-up reader", got, n)
		}
	}
}

// TestTTL: a probe with a small TTL to the loopback address is answered: the
// TTL is taken by the socket for both families.
func TestTTL(t *testing.T) {
	for _, fam := range []int{4, 6} {
		d := openDemux(t, fam, false, true)
		ch := d.Register(d.EchoKey(9))
		if _, err := d.SendEcho(9, 1, nil); err != nil {
			t.Fatalf("v%d: %v", fam, err)
		}
		select {
		case p := <-ch:
			if p.From != loopback(fam) || p.From == (netip.Addr{}) {
				t.Fatalf("v%d: %+v", fam, p)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("v%d: no answer", fam)
		}
	}
}

// With the option to use the Mac's own line both ICMP sockets are bound to its
// interface before anything is sent, and without a line there is none. Without the
// option they are not bound.
func TestTheICMPSocketIsBound(t *testing.T) {
	bound := func(fam int) int {
		t.Helper()
		s, err := listenSock(fam, "")
		if err != nil {
			t.Fatal(err)
		}
		defer s.close()
		n := -1
		if err := s.(*darwinSock).rc.Control(func(fd uintptr) {
			if fam == 6 {
				n, err = unix.GetsockoptInt(int(fd), unix.IPPROTO_IPV6, unix.IPV6_BOUND_IF)
			} else {
				n, err = unix.GetsockoptInt(int(fd), unix.IPPROTO_IP, unix.IP_BOUND_IF)
			}
		}); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if a, b := bound(4), bound(6); a != 0 || b != 0 {
		t.Errorf("without the option: bound to %d and %d", a, b)
	}
	t.Cleanup(func() { egress.UseForTest(nil) })
	if err := egress.Use("1", nil); err != nil {
		t.Fatal(err)
	}
	l, err := egress.Current()
	if err != nil {
		t.Skip(err)
	}
	if a, b := bound(4), bound(6); a != l.Index || b != l.Index {
		t.Errorf("bound to %d and %d, want %d", a, b, l.Index)
	}
	egress.UseForTest(func() (egress.Line, error) { return egress.Line{}, errors.New("gone") })
	var none *egress.NoLineError
	if _, err := listenSock(4, ""); !errors.As(err, &none) {
		t.Errorf("without a line: %v", err)
	}
}
