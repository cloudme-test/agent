package icmpx

import (
	"context"
	"errors"
	"net"
	"time"
)

// ErrSyncUnsupported is what Sync returns (wrapped) when the socket cannot
// tell whether the kernel still holds a message for it: a ping socket (the
// kernel's ping sockets answer SIOCINQ with ENOTTY: ping_prot and pingv6_prot
// have no ioctl), and every socket outside Linux and macOS. The caller then
// has to wait as it did before Sync existed.
var ErrSyncUnsupported = errors.New("icmpx: the socket cannot tell whether a message is queued for it")

// syncLimit bounds every Sync, whatever its context says (a variable for the
// tests).
var syncLimit = 2 * time.Second

// Sync returns once every message the kernel had queued on the socket when
// Sync was called has been read and handed to its waiter (the channel of
// Register), or dropped as answering nothing. A caller that saw an error the
// kernel raised on receiving an ICMP packet, such as a connect that failed
// with ECONNREFUSED or EHOSTUNREACH, calls Sync and then looks at its
// channel without waiting: if the packet is not there, it did not come.
// Before v1.5 the caller waited a fixed grace for the reader; a reader the
// scheduler held up longer (a busy router, an Android phone, a host cgroup
// throttles) let a router's refusal pass for the target's own.
//
// Why the packet is queued by the time the error shows: Linux hands an
// incoming ICMP packet to every raw ICMP socket before the ICMP layer acts on
// it. For IPv4, ip_protocol_deliver_rcu (net/ipv4/ip_input.c) calls
// raw_local_deliver(skb, IPPROTO_ICMP) — raw_rcv, raw_rcv_skb, then
// sock_queue_rcv_skb_reason puts the copy on this socket's receive queue
// directly, with no backlog — and only then the protocol handler icmp_rcv,
// whose icmp_unreach calls icmp_socket_deliver (net/ipv4/icmp.c):
// raw_icmp_error for raw sockets of the quoted protocol, then the quoted
// protocol's err_handler, tcp_v4_err or udp_err, which sets the socket's error
// (tcp_done_with_error in SYN_SENT) and wakes whoever waits on it. For IPv6,
// ip6_protocol_deliver_rcu (net/ipv6/ip6_input.c) likewise calls
// raw6_local_deliver(skb, IPPROTO_ICMPV6) before icmpv6_rcv, whose
// icmpv6_notify calls tcp_v6_err (then raw6_icmp_error, which concerns raw
// sockets of the quoted protocol, not this one). It all runs in one softirq on
// one CPU, so once a connect has failed on such a packet, the packet has been
// on this socket's queue (taking the queue's lock), and SIOCINQ, which takes
// that lock too, sees it or sees that a receive has taken it. A copy the
// socket dropped (its receive buffer full, an ICMP filter) never comes; Sync
// does not wait for it. Ping sockets never see ICMP errors about TCP or UDP:
// icmp_socket_deliver gives an error to the err_handler of the protocol it
// quotes, so only errors that quote ICMP get to icmp_err and ping_err, which
// acts only for the ping socket whose echo request is quoted (ping_lookup)
// and puts nothing on its receive queue. A caller that needs such errors uses
// a raw socket.
//
// How Sync knows: SIOCINQ (FIONREAD) on a raw socket (raw_ioctl, rawv6_ioctl)
// is the length of the first message in the receive queue, not the bytes
// queued in all: skb_peek(&sk->sk_receive_queue)->len, 0 when the queue is
// empty. Every ICMP message is at least 8 bytes (an IPv4 raw socket's also
// carry their IP header), so 0 means empty. An empty queue is not enough: the
// reader may have taken the message and not yet handed it on, and a reader
// that is held up is the very case Sync is for. So the reader counts its
// receives, begun just before each recvmsg and ended once the message it took
// was handed on (or it took none). The message Sync waits for left the queue
// in a receive begun before the queue was seen empty; Sync reads the counters
// after that, begun first: when ended has caught up with that begun, the
// receive that took the message, and every one before it, has ended.
//
// A queue that never drains (a node that keeps receiving ICMP, other
// traceroutes and pings, faster than a held-up reader reads it) would keep
// that waiting until ctx ends. So Sync is also done once the reader has
// handed on a message that arrived after Sync began: the queue is first in,
// first out, and the message the caller waits for was queued before its
// connect failed, so before Sync began; one that arrived later stands behind
// it. "Arrived" is the kernel's receive stamp (SO_TIMESTAMPNS), taken in the
// same softirq before the packet is queued, on CLOCK_REALTIME, and Sync
// compares it with time.Now's reading of that clock when it began; it uses
// stamps only from a socket that sees every packet stamped on arrival (the
// rxstamp holder: else the kernel stamps a message when it is read), and
// strictly later ones. The real-time clock can be set: forward between the
// two events only raises the bar (a later message must carry a later
// stamp), and so does a step back after Sync began; but a step back before
// Sync began, after a message ahead of ours was stamped, would let that
// message pass for a later one and end Sync before ours was handed on. So
// Sync uses stamps only while the socket's watch has seen no setting of the
// clock at all, and never when it cannot watch: a timerfd with
// TFD_TIMER_CANCEL_ON_SET and the real-time clock's offset from the
// monotonic one, both taken before the socket was opened (the kernel may tell
// timerfds after it changed the time); slewing (NTP's adjtime) keeps the
// clock's order. Until either condition holds Sync waits for the
// reader to end a receive and looks again, until ctx ends.
//
// macOS tells the connecting socket first and queues the packet a moment
// later (errorLead, sock_darwin.go). There Sync lets that moment pass before it
// looks, and only messages that arrived after it count as later ones. The queue's
// length is SO_NREAD's, and the stamps come from a clock nobody sets.
//
// Sync returns nil when that is so; ctx's error when ctx ended first, and
// context.DeadlineExceeded after syncLimit (2 s) at most; net.ErrClosed once
// the Demux is closed; an error wrapping ErrSyncUnsupported, at once, when the
// socket cannot tell (a Linux ping socket; and outside Linux and macOS).
func (d *Demux) Sync(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, syncLimit)
	defer cancel()
	if errorLead > 0 {
		lead := time.NewTimer(errorLead)
		defer lead.Stop()
		select {
		case <-lead.C:
		case <-d.done:
			return net.ErrClosed
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	began := arrivalClock(time.Now()) // the receive stamps' clock (see above)
	d.syncers.Add(1)
	defer d.syncers.Add(-1)
	for {
		d.tickMu.Lock()
		tick := d.tick // before looking: a receive that ends after the look closes it
		d.tickMu.Unlock()
		n, err := d.c.s.queued()
		if err != nil {
			select {
			case <-d.done:
				return net.ErrClosed
			default:
			}
			return err
		}
		if n == 0 {
			begun := d.begun.Load()
			if d.ended.Load() >= begun {
				return nil
			}
		}
		if d.arrivalHanded.Load() > began && d.c.s.clockSteady() {
			return nil // a message that arrived after Sync began has been handed on
		}
		select {
		case <-tick:
		case <-d.done:
			return net.ErrClosed
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// receiveBegins is readHooks.begin: the reader is about to take a message
// from the kernel's queue.
func (d *Demux) receiveBegins() {
	if h := d.stall.Load(); h != nil && h.beforeReceive != nil {
		h.beforeReceive()
	}
	d.begun.Add(1)
}

// receiveEnded is readHooks.none, and what the reader does once it has handed
// a message on: the receive begun last has ended.
func (d *Demux) receiveEnded() {
	d.ended.Add(1)
	if d.syncers.Load() == 0 {
		return
	}
	d.tickMu.Lock()
	close(d.tick)
	d.tick = make(chan struct{})
	d.tickMu.Unlock()
}

// stallHooks are StallReaderForTest's.
type stallHooks struct{ beforeReceive, beforeHand func() }

// StallReaderForTest is for tests only; the agent never calls it. It makes
// d's reader call beforeReceive just before each receive from the socket
// (while a message that arrived stays in the kernel's queue) and beforeHand
// after it has read a message and before it hands it on (while the message
// is out of the queue but not yet with its waiter); a nil function leaves its
// point alone, two nils remove the hooks. They stand for a reader the
// scheduler holds up on a busy node. Outside Linux beforeReceive runs before
// a read that may then wait for its message.
func (d *Demux) StallReaderForTest(beforeReceive, beforeHand func()) {
	if beforeReceive == nil && beforeHand == nil {
		d.stall.Store(nil)
		return
	}
	d.stall.Store(&stallHooks{beforeReceive, beforeHand})
}
