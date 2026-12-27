// Package icmpx sends ICMP echo requests and receives the replies and ICMP
// errors that PING, traceroute and MTR need.
//
// Two socket kinds exist on Linux:
//   - the unprivileged ping socket (SOCK_DGRAM, IPPROTO_ICMP), allowed when the
//     process group is inside net.ipv4.ping_group_range; the kernel rewrites
//     the echo identifier and delivers only this socket's echo replies;
//   - the raw socket, which needs CAP_NET_RAW and sees every ICMP packet,
//     including Time Exceeded and Destination Unreachable for UDP and TCP
//     probes. Traceroute and MTR need it.
//
// macOS has a single kind, open to every account: opened as the first, it
// behaves as the second (sock_darwin.go), and Mode reports ModeRaw.
//
// Echo requests are sent only through a Demux, which is bound to the one
// target the guard checked.
//
// The agent opens them itself and reads them with recvmsg, so
// a Conn can ask for the kernel's receive stamp of every answer
// (EnableRxStamps, package rxstamp): PING, traceroute and MTR use it (the
// latter two since agent 1.3), a saturated node then no longer adds the
// netpoller's wake-up delay to their RTTs.
package icmpx

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"

	"go.cloud.me/test-agent/probe/core"
	"go.cloud.me/test-agent/probe/rxstamp"
)

// Mode is the kind of ICMP socket.
type Mode int

const (
	ModePing Mode = iota + 1 // unprivileged ping socket
	ModeRaw                  // raw socket (Linux: CAP_NET_RAW)
)

// IANA protocol numbers used in keys and quoted headers.
const (
	ProtoICMP   = 1
	ProtoTCP    = 6
	ProtoUDP    = 17
	ProtoICMPv6 = 58
)

// Conn is an ICMP socket for one address family (4 or 6).
type Conn struct {
	s    sock
	fam  int
	mode Mode
	id   int // see takeID

	freeID sync.Once
	mu     sync.Mutex // serializes TTL changes with the write they apply to
}

// sock is the socket under a Conn (sock_linux.go, sock_other.go).
type sock interface {
	writeTo(b []byte, to net.Addr) error
	setTTL(fam, ttl int) error
	// read reads one ICMP message (without an IP header) into b. at is the
	// receive time to use, userAt the time the read returned; kernel says
	// whether at comes from the kernel's stamp (else at == userAt).
	read(b []byte) (n int, from netip.Addr, at, userAt time.Time, kernel bool, err error)
	// hook sets the calls read makes for its Demux (readHooks). It is set
	// before the reader starts.
	hook(h readHooks)
	// queued is the length of the next message in the kernel's receive queue,
	// 0 when the queue is empty (Demux.Sync); an error wrapping
	// ErrSyncUnsupported when the socket cannot tell.
	queued() (int, error)
	// lastRead is what the message the last read returned carried (the
	// reader's goroutine only).
	lastRead() readInfo
	// clockSteady reports whether the clock of the arrival stamps was never set
	// since the socket opened, so they and arrivalClock compare in event order
	// (Demux.Sync); false when the socket cannot tell.
	clockSteady() bool
	enableStamps(m rxstamp.Mode) bool
	close() error
}

// readInfo is what a message carried besides its bytes (sock.lastRead).
type readInfo struct {
	// arrival is the kernel's stamp of when the message arrived, in
	// arrivalClock's nanoseconds; 0 when the stamp is missing or may be the
	// read's own time (the socket does not see every packet stamped on
	// arrival).
	arrival int64
	// drops is the socket's count of messages dropped for want of room, as of
	// when this one was queued (SO_RXQ_OVFL); dropsKnown says whether the
	// socket reports it.
	drops      uint32
	dropsKnown bool
}

// readHooks are what a socket's read tells its Demux. Every call is made on
// the reader's goroutine.
type readHooks struct {
	// park: read is about to wait for a message (NewDemux returns once it
	// first does); a socket that cannot tell calls it once, at once.
	park func()
	// begin: read is about to take a message from the kernel's queue, if one
	// is there (a recvmsg); from here on a message that leaves the queue has
	// not been handed on yet (Demux.Sync).
	begin func()
	// none: the receive begun last took no message (the queue was empty, it
	// was interrupted, or it failed). A receive that took one ends when the
	// Demux has handed the message on.
	none func()
}

// The calls of readHooks for a socket's read; an unset one does nothing.
func (h readHooks) parked() {
	if h.park != nil {
		h.park()
	}
}

func (h readHooks) begins() {
	if h.begin != nil {
		h.begin()
	}
}

func (h readHooks) tookNone() {
	if h.none != nil {
		h.none()
	}
}

func networks(fam int) (ping, raw string, err error) {
	switch fam {
	case 4:
		return "udp4", "ip4:icmp", nil
	case 6:
		return "udp6", "ip6:ipv6-icmp", nil
	}
	return "", "", fmt.Errorf("icmpx: bad family %d", fam)
}

// Listen opens a ping socket when allowPing is set and the kernel permits it,
// otherwise a raw socket (macOS: see pingMode).
func Listen(fam int, allowPing bool) (*Conn, error) {
	ping, raw, err := networks(fam)
	if err != nil {
		return nil, err
	}
	if allowPing {
		if s, err := listenSock(fam, ping); err == nil {
			return newConn(s, fam, pingMode), nil
		}
	}
	s, err := listenSock(fam, raw)
	if err != nil {
		return nil, fmt.Errorf("icmpx: open ICMPv%d socket: %w", fam, err)
	}
	return newConn(s, fam, ModeRaw), nil
}

// ListenRaw opens a raw socket (on Linux it needs CAP_NET_RAW).
func ListenRaw(fam int) (*Conn, error) { return Listen(fam, false) }

func newConn(s sock, fam int, mode Mode) *Conn {
	return &Conn{s: s, fam: fam, mode: mode, id: takeID(rand.IntN)}
}

// ids are the echo identifiers of the open Conns. Every raw socket, and on a Mac
// every ICMP socket, is given every reply: two Conns with one identifier would
// take each other's for theirs.
var ids = struct {
	sync.Mutex
	used map[int]bool
}{used: map[int]bool{}}

// takeID returns an identifier no open Conn has, by random numbers below n.
func takeID(random func(n int) int) int {
	ids.Lock()
	defer ids.Unlock()
	id := 1 + random(0xfffe)
	for range 0xfffe {
		if !ids.used[id] {
			break
		}
		id = 1 + id%0xfffe // the next one; there are never as many Conns as that
	}
	ids.used[id] = true
	return id
}

// EnableRxStamps asks the kernel to stamp every message this Conn receives
// and reports whether it agreed (see package rxstamp). Then a Packet's
// At is the kernel's receive time where the message carried a stamp. Call it
// before NewDemux.
func (c *Conn) EnableRxStamps() bool { return c.s.enableStamps(rxstamp.Auto) }

// Mode reports the socket kind.
func (c *Conn) Mode() Mode { return c.mode }

// Family reports 4 or 6.
func (c *Conn) Family() int { return c.fam }

// ID is the echo identifier this Conn sends (the kernel replaces it on ping sockets).
func (c *Conn) ID() int { return c.id }

// Close closes the socket.
func (c *Conn) Close() error {
	err := c.s.close()
	c.freeID.Do(func() {
		ids.Lock()
		delete(ids.used, c.id)
		ids.Unlock()
	})
	return err
}

// sendEcho sends one echo request to dst. Only Demux.SendEcho calls it, with
// the Demux's checked target. ttl > 0 sets the IPv4 TTL / IPv6 hop limit for
// this packet. It returns the send time (monotonic).
func (c *Conn) sendEcho(dst netip.Addr, seq, ttl int, payload []byte) (time.Time, error) {
	var typ icmp.Type = ipv4.ICMPTypeEcho
	if c.fam == 6 {
		typ = ipv6.ICMPTypeEchoRequest
	}
	b, err := (&icmp.Message{Type: typ, Body: &icmp.Echo{ID: c.id, Seq: seq & 0xffff, Data: payload}}).Marshal(nil)
	if err != nil {
		return time.Time{}, err
	}
	var to net.Addr = &net.IPAddr{IP: dst.AsSlice()}
	if c.mode == ModePing {
		to = &net.UDPAddr{IP: dst.AsSlice()}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if ttl > 0 {
		if err := c.s.setTTL(c.fam, ttl); err != nil {
			return time.Time{}, err
		}
	}
	at := time.Now()
	err = c.s.writeTo(b, to)
	if err != nil && c.mode == ModePing && errors.Is(err, syscall.EPERM) {
		// OpenWrt 19.07 (kernel 4.14) refused ping-socket sends with EPERM for a few
		// seconds now and then under rapid echoes; one retry rides such a burst out.
		pingEPERMRetries.Add(1)
		time.Sleep(epermRetryAfter)
		at = time.Now()
		err = c.s.writeTo(b, to)
	}
	return at, err
}

// epermRetryAfter is the wait before the one retry of a ping-socket send
// refused with EPERM.
const epermRetryAfter = 50 * time.Millisecond

var pingEPERMRetries atomic.Int64

// PingEPERMRetries counts the ping-socket sends retried after EPERM since
// the agent started.
func PingEPERMRetries() int64 { return pingEPERMRetries.Load() }

// Kind classifies a received ICMP message.
type Kind int

const (
	KindEchoReply Kind = iota + 1
	KindTimeExceeded
	KindUnreachable
)

// Packet is one parsed ICMP message that answers a probe.
type Packet struct {
	Kind Kind
	From netip.Addr // sender of the ICMP message
	// At is the receive time (monotonic): the kernel's stamp when Kernel is
	// set (EnableRxStamps), else UserAt, when the read returned. A user of At
	// falls back to UserAt should At ever be before its send time (RTT).
	At     time.Time
	UserAt time.Time
	Kernel bool
	// Probe identity: for an echo reply its ID and Seq; for an ICMP error the
	// probe quoted inside it (Proto, Dst and either ID/Seq or the ports).
	Proto            int
	Dst              netip.Addr
	ID, Seq          int
	SrcPort, DstPort int
}

// RTT is the round trip of the probe p answers, sent at sent: to the kernel's
// receive stamp when p has one (kernel), else to the read. A stamp before the
// send cannot be right and counts as none.
func (p Packet) RTT(sent time.Time) (rtt time.Duration, kernel bool) {
	at, kernel := p.At, p.Kernel
	if at.Before(sent) {
		at, kernel = p.UserAt, false
	}
	return at.Sub(sent), kernel
}

// Key identifies the probe a packet answers.
type Key struct{ Proto, A, B int }

// Key returns the probe key of p.
func (p Packet) Key() Key {
	switch p.Proto {
	case ProtoTCP, ProtoUDP:
		return Key{p.Proto, p.SrcPort, p.DstPort}
	}
	return Key{p.Proto, p.ID, p.Seq}
}

// Parse decodes an ICMP message of family fam received from from at time at.
// It returns false for messages that answer no probe (echo requests, other types).
func Parse(fam int, b []byte, from netip.Addr, at time.Time) (Packet, bool) {
	proto := ProtoICMP
	if fam == 6 {
		proto = ProtoICMPv6
	}
	m, err := icmp.ParseMessage(proto, b)
	if err != nil {
		return Packet{}, false
	}
	p := Packet{From: from, At: at}
	var quoted []byte
	switch m.Type {
	case ipv4.ICMPTypeEchoReply, ipv6.ICMPTypeEchoReply:
		e, ok := m.Body.(*icmp.Echo)
		if !ok {
			return Packet{}, false
		}
		p.Kind, p.Proto, p.ID, p.Seq, p.Dst = KindEchoReply, proto, e.ID, e.Seq, from
		return p, true
	case ipv4.ICMPTypeTimeExceeded, ipv6.ICMPTypeTimeExceeded:
		body, ok := m.Body.(*icmp.TimeExceeded)
		if !ok {
			return Packet{}, false
		}
		p.Kind, quoted = KindTimeExceeded, body.Data
	case ipv4.ICMPTypeDestinationUnreachable, ipv6.ICMPTypeDestinationUnreachable:
		body, ok := m.Body.(*icmp.DstUnreach)
		if !ok {
			return Packet{}, false
		}
		p.Kind, quoted = KindUnreachable, body.Data
	default:
		return Packet{}, false
	}
	if !parseQuoted(fam, quoted, &p) {
		return Packet{}, false
	}
	return p, true
}

// ipv6Fragment is the number of IPv6's fragment header.
const ipv6Fragment = 44

// parseQuoted reads the original IP header and the first 8 bytes of its
// payload, which every ICMP error quotes.
func parseQuoted(fam int, d []byte, p *Packet) bool {
	var payload []byte
	if fam == 4 {
		if len(d) < 20 || d[0]>>4 != 4 {
			return false
		}
		ihl := int(d[0]&0x0f) * 4
		if ihl < 20 || len(d) < ihl+8 {
			return false
		}
		p.Proto = int(d[9])
		p.Dst = netip.AddrFrom4([4]byte(d[16:20]))
		payload = d[ihl:]
	} else {
		if len(d) < 48 || d[0]>>4 != 6 {
			return false
		}
		p.Proto = int(d[6])
		p.Dst = netip.AddrFrom16([16]byte(d[24:40]))
		payload = d[40:]
		if p.Proto == ipv6Fragment {
			// The first piece of a request that was too long for the way: the probe's
			// header follows that of the fragment. The others hold none.
			if len(payload) < 16 || binary.BigEndian.Uint16(payload[2:4])&0xfff8 != 0 {
				return false
			}
			p.Proto, payload = int(payload[0]), payload[8:]
		}
	}
	switch p.Proto {
	case ProtoICMP, ProtoICMPv6:
		// Only an echo request is a probe (sendEcho): an error that quotes any
		// other ICMP message (an echo reply, a neighbor solicitation, ...)
		// answers none, whatever its bytes 4 to 8 hold (v1.5).
		echoRequest := byte(ipv4.ICMPTypeEcho)
		if fam == 6 {
			echoRequest = byte(ipv6.ICMPTypeEchoRequest)
		}
		if payload[0] != echoRequest {
			return false
		}
		p.ID = int(binary.BigEndian.Uint16(payload[4:6]))
		p.Seq = int(binary.BigEndian.Uint16(payload[6:8]))
	case ProtoTCP, ProtoUDP:
		p.SrcPort = int(binary.BigEndian.Uint16(payload[0:2]))
		p.DstPort = int(binary.BigEndian.Uint16(payload[2:4]))
	default:
		return false
	}
	return true
}

// Demux reads a Conn in the background and hands each packet that concerns
// target to the waiter registered under its key. It also sends the echo
// requests, always to target.
type Demux struct {
	c      *Conn
	target netip.Addr
	parse  func(fam int, b []byte, from netip.Addr, at time.Time) (Packet, bool)
	pan    core.Panics

	mu      sync.Mutex
	waiters map[Key]chan Packet
	done    chan struct{}

	// The reader's receives, for Sync (sync.go): begun counts those started,
	// ended those that took no message or whose message was handed on. The
	// reader makes one at a time, so begun is ended or ended+1.
	begun, ended atomic.Uint64
	syncers      atomic.Int32  // Syncs waiting; the reader ticks only for them
	tickMu       sync.Mutex    // guards tick
	tick         chan struct{} // closed (and replaced) when a receive ends while a Sync waits
	stall        atomic.Pointer[stallHooks]
	// arrivalHanded is the latest arrival stamp (readInfo.arrival) of a message
	// the reader has handed on; written by the reader only.
	arrivalHanded atomic.Int64
	// dropsSeen is the highest drop count a message carried (Drops).
	dropsSeen  atomic.Uint32
	dropsKnown atomic.Bool
}

// NewDemux starts reading c. target must be the address the guard checked.
// Close the Demux, not the Conn.
func NewDemux(c *Conn, target netip.Addr) *Demux { return newDemux(c, target, Parse) }

// newDemux lets tests replace the parser.
//
// It returns once the reader waits for its first message (at most
// parkWait): a reply that arrived while a read was already under way would
// carry a kernel stamp later than the start of that read, which Use cannot
// tell from a stamp the read made up, and would lose its stamp.
func newDemux(c *Conn, target netip.Addr, parse func(int, []byte, netip.Addr, time.Time) (Packet, bool)) *Demux {
	d := &Demux{c: c, target: target, parse: parse, waiters: make(map[Key]chan Packet), done: make(chan struct{}),
		tick: make(chan struct{})}
	parked := make(chan struct{})
	var once sync.Once
	c.s.hook(readHooks{
		park:  func() { once.Do(func() { close(parked) }) },
		begin: d.receiveBegins,
		none:  d.receiveEnded,
	})
	go d.read()
	t := time.NewTimer(parkWait)
	defer t.Stop()
	select {
	case <-parked:
	case <-d.done:
	case <-t.C:
	}
	return d
}

// parkWait bounds how long NewDemux waits for its reader to wait.
const parkWait = 100 * time.Millisecond

// Target is the only address this Demux sends to.
func (d *Demux) Target() netip.Addr { return d.target }

// Conn returns the underlying socket (for Mode, Family and ID).
func (d *Demux) Conn() *Conn { return d.c }

// SendEcho sends one echo request with sequence number seq to the target.
// ttl > 0 sets the TTL / hop limit of this packet.
func (d *Demux) SendEcho(seq, ttl int, payload []byte) (time.Time, error) {
	return d.c.sendEcho(d.target, seq, ttl, payload)
}

// EchoKey is the key of an echo request with sequence seq sent on this Conn.
// Ping sockets rewrite the identifier, so it is ignored there.
func (d *Demux) EchoKey(seq int) Key {
	proto := ProtoICMP
	if d.c.fam == 6 {
		proto = ProtoICMPv6
	}
	id := d.c.id
	if d.c.mode == ModePing {
		id = 0
	}
	return Key{proto, id, seq & 0xffff}
}

// Register returns a channel that receives the first packet for k.
func (d *Demux) Register(k Key) <-chan Packet {
	ch := make(chan Packet, 1)
	d.mu.Lock()
	d.waiters[k] = ch
	d.mu.Unlock()
	return ch
}

// Unregister forgets k.
func (d *Demux) Unregister(k Key) {
	d.mu.Lock()
	delete(d.waiters, k)
	d.mu.Unlock()
}

// Close stops reading and closes the socket. A panic caught on the reader
// goroutine is raised again here, on the caller's goroutine.
func (d *Demux) Close() error {
	err := d.c.Close()
	<-d.done
	d.pan.Rethrow()
	return err
}

func (d *Demux) read() {
	defer close(d.done)
	defer d.pan.Catch() // runs before close(d.done)
	buf := make([]byte, 1500)
	for {
		// A read that returns an error has ended its receive itself (readHooks.none).
		n, src, at, userAt, kernel, err := d.c.s.read(buf)
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			time.Sleep(10 * time.Millisecond) // transient error; do not spin
			continue
		}
		info := d.c.s.lastRead()
		if h := d.stall.Load(); h != nil && h.beforeHand != nil {
			h.beforeHand()
		}
		d.hand(buf[:n], src, at, userAt, kernel)
		if info.dropsKnown {
			d.dropsKnown.Store(true)
			if info.drops > d.dropsSeen.Load() {
				d.dropsSeen.Store(info.drops)
			}
		}
		if info.arrival > d.arrivalHanded.Load() { // before the receive ends: a Sync woken by its end sees it
			d.arrivalHanded.Store(info.arrival)
		}
		d.receiveEnded()
	}
}

// Drops is the highest count of messages the socket had dropped for want of
// room that a message read since carried (SO_RXQ_OVFL), and whether the
// socket reports it. A drop shows only with a message queued after it, so
// it can lag; it never goes down.
func (d *Demux) Drops() (uint32, bool) { return d.dropsSeen.Load(), d.dropsKnown.Load() }

// hand passes one message read from the socket to the waiter of its key.
func (d *Demux) hand(b []byte, src netip.Addr, at, userAt time.Time, kernel bool) {
	if !src.IsValid() {
		return
	}
	p, ok := d.parse(d.c.fam, b, src, at)
	if !ok || p.Dst != d.target {
		return
	}
	p.UserAt, p.Kernel = userAt, kernel
	k := p.Key()
	if p.Kind == KindEchoReply && d.c.mode == ModePing {
		k.A = 0
	}
	d.mu.Lock()
	ch := d.waiters[k]
	d.mu.Unlock()
	if ch != nil {
		select {
		case ch <- p:
		default: // the waiter already has its answer (duplicate)
		}
	}
}
