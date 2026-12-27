// Package traceprobe implements traceroute and MTR over ICMP, UDP and TCP.
// Every protocol reads the ICMP answers (Time Exceeded, Destination
// Unreachable, Echo Reply) from a raw socket (capability raw_socket): Linux asks
// CAP_NET_RAW for it, macOS nothing.
//
// An RTT ends at the kernel's receive stamp of the ICMP answer where the
// kernel gives one (package rxstamp), as PING's do: a busy node then does not
// add its scheduling delay. The target's own answer to a TCP probe ends the
// connect instead, which has no stamp, so that RTT is the agent's time. The
// results say which in rx_clock.
package traceprobe

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"os"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"

	"go.cloud.me/test-agent/netguard"
	"go.cloud.me/test-agent/probe/core"
	"go.cloud.me/test-agent/probe/icmpx"
	"go.cloud.me/test-agent/probe/rxstamp"
	"go.cloud.me/test-agent/proto"
)

// Env is what traceroute and MTR need from the executor.
type Env struct {
	Guard    netguard.Checker
	Resolver netguard.Resolver
	Family   netguard.Family
	// ProbeTimeout is how long one probe waits for its answer; 0 = 1 s.
	ProbeTimeout time.Duration
	// Window is how many TTLs traceroute probes at once; 0 = 8.
	Window int
	// RoundInterval is the MTR round period; 0 = 1 s (tests use less).
	RoundInterval time.Duration
}

func (e Env) probeTimeout() time.Duration {
	if e.ProbeTimeout > 0 {
		return e.ProbeTimeout
	}
	return time.Second
}

func (e Env) window() int {
	if e.Window > 0 {
		return e.Window
	}
	return 8
}

func (e Env) roundInterval() time.Duration {
	if e.RoundInterval > 0 {
		return e.RoundInterval
	}
	return time.Second
}

// reply is the answer to one probe.
type reply struct {
	from    netip.Addr // zero when lost
	rtt     float64    // ms, core.Lost when lost
	kernel  bool       // rtt ends at the kernel's receive stamp of the answer
	reached bool       // the destination itself answered
	stop    bool       // a router reported the destination unreachable
	// err is set when the guard refused the probe's own connection (the
	// dialer's Control re-check): a *netguard.BlockedError. It ends the whole
	// trace instead of counting as one lost probe.
	err error
}

func lost() reply { return reply{rtt: core.Lost} }

// lostOrBlocked is the reply for a probe whose socket could not be set up or
// connected: lost, unless the guard refused it, which must reach the caller.
func lostOrBlocked(err error) reply {
	r := lost()
	if netguard.IsBlocked(err) {
		r.err = err
	}
	return r
}

// prober sends one probe with a given TTL and waits for its answer.
type prober interface {
	probe(ctx context.Context, ttl int, timeout time.Duration) reply
	close()
}

// hideLocalHops wraps pr so that a reply from an address the guard refuses,
// other than the destination (checked before the first probe), comes without
// its address: the node's routers and LAN, its own subnets and gateways, the
// center blocklist with the node's own public IPv4 and IPv6 /64 must not reach
// whoever ordered the test. The reply still counts as answered, with its RTT,
// so the hop keeps its TTL and times.
func hideLocalHops(pr prober, guard netguard.Checker, dst netip.Addr) prober {
	return hidingProber{pr, guard, dst}
}

type hidingProber struct {
	prober
	guard netguard.Checker
	dst   netip.Addr
}

func (h hidingProber) probe(ctx context.Context, ttl int, timeout time.Duration) reply {
	r := h.prober.probe(ctx, ttl, timeout)
	if r.from.IsValid() && r.from != h.dst && h.guard.Check(r.from) != nil {
		r.from = netip.Addr{}
	}
	return r
}

// newProber opens the raw ICMP socket, with the kernel's receive stamps on,
// and returns the prober for protocol.
func newProber(protocol string, dst netip.Addr, port int, guard netguard.Checker) (prober, error) {
	fam := 4
	if dst.Is6() {
		fam = 6
	}
	release := rxstamp.Hold() // stamping on before the socket's first packet, and between tasks
	c, err := icmpx.ListenRaw(fam)
	if err != nil {
		release()
		return nil, core.Fail(proto.StatusFailed, proto.CodeUnsupported, err)
	}
	c.EnableRxStamps() // refused: the answers keep the read time (rx_clock user)
	d := icmpx.NewDemux(c, dst)
	base := baseProber{d: d, dst: dst, port: port, guard: guard, release: release}
	switch protocol {
	case "udp":
		return &udpProber{base}, nil
	case "tcp":
		return &tcpProber{baseProber: base}, nil
	default:
		return &icmpProber{baseProber: base}, nil
	}
}

type baseProber struct {
	d       *icmpx.Demux
	dst     netip.Addr
	port    int
	guard   netguard.Checker
	release func() // of rxstamp.Hold
}

// close closes the socket and lets the kernel's stamping go (rxstamp.Hold).
func (b *baseProber) close() {
	defer b.release() // also when Close raises a panic of the reader again
	b.d.Close()
}

// fromPacket turns an ICMP answer into a reply.
func (b *baseProber) fromPacket(p icmpx.Packet, sent time.Time) reply {
	rtt, kernel := p.RTT(sent)
	r := reply{from: p.From, rtt: core.Ms(rtt), kernel: kernel}
	switch p.Kind {
	case icmpx.KindEchoReply:
		r.reached = true
	case icmpx.KindUnreachable:
		if p.From == b.dst {
			r.reached = true // e.g. UDP port unreachable from the target
		} else {
			r.stop = true
		}
	}
	return r
}

func (b *baseProber) wait(ctx context.Context, ch <-chan icmpx.Packet, sent time.Time, timeout time.Duration) reply {
	t := time.NewTimer(timeout)
	defer t.Stop()
	select {
	case p := <-ch:
		return b.fromPacket(p, sent)
	case <-t.C:
		return lost()
	case <-ctx.Done():
		return lost()
	}
}

type icmpProber struct {
	baseProber
	seq atomic.Int32
}

var payload = []byte("CloudMeTest-trace-probe-0123456789")

func (p *icmpProber) probe(ctx context.Context, ttl int, timeout time.Duration) reply {
	seq := int(p.seq.Add(1))
	k := p.d.EchoKey(seq)
	ch := p.d.Register(k)
	defer p.d.Unregister(k)
	sent, err := p.d.SendEcho(seq, ttl, payload) // the Demux only sends to the checked destination
	if err != nil {
		return lost()
	}
	return p.wait(ctx, ch, sent, timeout)
}

type udpProber struct{ baseProber }

func (p *udpProber) probe(ctx context.Context, ttl int, timeout time.Duration) reply {
	ap := netip.AddrPortFrom(p.dst, uint16(p.port))
	c, err := netguard.Dialer(p.guard).DialContext(ctx, "udp", ap.String())
	if err != nil {
		return lostOrBlocked(err) // the dialer's re-check may have refused
	}
	defer c.Close()
	if err := setTTL(c, p.dst, ttl); err != nil {
		return lost()
	}
	lport := c.LocalAddr().(*net.UDPAddr).Port
	k := icmpx.Key{Proto: icmpx.ProtoUDP, A: lport, B: p.port}
	ch := p.d.Register(k)
	defer p.d.Unregister(k)
	sent := time.Now()
	if _, err := c.Write(payload); err != nil {
		return lost()
	}
	return p.wait(ctx, ch, sent, timeout)
}

func setTTL(c net.Conn, dst netip.Addr, ttl int) error {
	if dst.Is6() {
		return ipv6.NewConn(c).SetHopLimit(ttl)
	}
	return ipv4.NewConn(c).SetTTL(ttl)
}

// claims are the local ports of the TCP probes under way whose key is registered
// (claim), those of all tests: every raw socket is given every ICMP message, so a
// probe with the port another test's probe has just had would take its answer.
var claims = struct {
	sync.Mutex
	ports map[int]bool
}{ports: map[int]bool{}}

type tcpProber struct {
	baseProber

	// beforeClaim (tests only; nil otherwise) runs in the Control hook with
	// the local port the kernel gave the probe, before the probe claims it.
	beforeClaim func(lport int)
	// afterRegister (tests only; nil otherwise) runs in the Control hook once
	// the probe's key is registered, with the probe's local port, before the
	// kernel sends the SYN.
	afterRegister func(lport int)
	// sync (tests only; nil otherwise) replaces the Demux's Sync in settle.
	sync func(ctx context.Context) error
	// drops (tests only; nil otherwise) replaces the Demux's Drops.
	drops func() (uint32, bool)
}

var syncCapped, refusedAfterDrops atomic.Int64

// SyncCapped counts, since the agent started, the TCP probes whose connect
// was refused (ECONNREFUSED) and that took the refusal for the target's own
// RST because no ICMP packet had been handed on when their Sync ran out of
// time (settle): the verdicts that may be wrong, a router's refusal still
// waiting in a queue the reader did not get through. The agent logs it as
// cmt_icmp_sync_capped_total with every self-measurement
// (cmd/cloudme-test-agent, agent.Config.LogCounters).
func SyncCapped() int64 { return syncCapped.Load() }

// RefusedAfterDrops counts the refused TCP probes taken for the target's RST
// without an ICMP packet while the raw socket had dropped messages for want
// of room since their SYN (icmpx.Demux.Drops): the refusal's packet may have
// been one of them. A drop shows only with a message queued after it, so a
// drop right before the verdict may go uncounted. Logged as
// cmt_icmp_refused_after_drops_total.
func RefusedAfterDrops() int64 { return refusedAfterDrops.Load() }

// dropsNow is the Demux's drop count (Drops), or the test's.
func (p *tcpProber) dropsNow() (uint32, bool) {
	if p.drops != nil {
		return p.drops()
	}
	return p.d.Drops()
}

// claim reserves the local port of one TCP probe from before its key is
// registered until after it is unregistered, and reports false when an
// earlier probe still holds it. The kernel frees a connecting socket's port
// the moment the connect fails, which can be before the probe has read the
// ICMP answer and unregistered; a probe that then binds the same port would
// register the very same key, and the earlier probe's Unregister would delete
// the new probe's waiter (icmpx keeps one waiter per key), losing its answer.
// A probe that gets a port still held dials again for another (errPortHeld)
// rather than wait: the earlier probe may settle until its own deadline
// (settle), and the wait would run out the later probe's time (before v1.5 it
// waited at most icmpGrace).
func (p *tcpProber) claim(port int) bool {
	claims.Lock()
	defer claims.Unlock()
	if claims.ports[port] {
		return false
	}
	claims.ports[port] = true
	return true
}

// release ends a claim, after the key was unregistered.
func (p *tcpProber) release(port int) {
	claims.Lock()
	delete(claims.ports, port)
	claims.Unlock()
}

// errPortHeld fails a dial whose local port an earlier probe still holds
// (claim); the probe then dials again, up to portTries times in all.
var errPortHeld = errors.New("traceprobe: the local port is still held by an earlier probe")

const portTries = 8

// icmpGrace is how long a TCP probe whose connect failed waits for the ICMP
// error that caused the failure when the Demux cannot say whether it has
// handed every queued packet on (settle; icmpx.ErrSyncUnsupported), and the
// least time settle allows Sync after the failure.
const icmpGrace = 100 * time.Millisecond

// probe sends a SYN with the given TTL by connecting a TCP socket whose TTL
// was set (and whose port was bound) in the dialer's Control hook, before the
// kernel sends the SYN. A completed handshake or a RST means the destination
// was reached; an ICMP Time Exceeded names the router at this TTL.
func (p *tcpProber) probe(ctx context.Context, ttl int, timeout time.Duration) reply {
	ap := netip.AddrPortFrom(p.dst, uint16(p.port))
	dctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	type registration struct {
		key   icmpx.Key
		ch    <-chan icmpx.Packet
		sent  time.Time // the end of the Control hook: the SYN leaves right after
		drops uint32    // the raw socket's drop count before the SYN (dropsNow)
	}
	ready := make(chan registration, 1)
	d := netguard.Dialer(p.guard)
	open := d.Control // the guard's check, and the socket's way out
	d.Control = func(network, address string, rc syscall.RawConn) error {
		if err := open(network, address, rc); err != nil {
			return err
		}
		lport, err := prepareSYN(rc, p.dst.Is6(), ttl)
		if err != nil {
			return err
		}
		k := icmpx.Key{Proto: icmpx.ProtoTCP, A: lport, B: p.port}
		if p.beforeClaim != nil {
			p.beforeClaim(lport)
		}
		if !p.claim(lport) { // released by the deferred unregister below
			return errPortHeld // the socket is closed, and its port with it: dial again
		}
		ch := p.d.Register(k) // registered before connect() sends the SYN
		if p.afterRegister != nil {
			p.afterRegister(lport)
		}
		drops, _ := p.dropsNow()
		// The RTT starts here, not before the socket was prepared.
		ready <- registration{k, ch, time.Now(), drops}
		return nil
	}
	type dialResult struct {
		err error
		at  time.Time
	}
	done := make(chan dialResult, 1)
	var pan core.Panics
	sent := time.Now() // until the Control hook reports when the SYN left
	go func() {
		r := dialResult{err: errors.New("traceprobe: TCP probe panicked")}
		pan.Do(func() {
			for try := 1; ; try++ {
				c, err := d.DialContext(dctx, "tcp", ap.String())
				if errors.Is(err, errPortHeld) && try < portTries && dctx.Err() == nil {
					continue // no SYN was sent; the next socket gets another port
				}
				r = dialResult{err, time.Now()}
				if c != nil {
					c.Close()
				}
				return
			}
		})
		done <- r
	}()
	var reg *registration
	defer func() {
		if reg == nil {
			select {
			case r := <-ready:
				reg = &r
			default:
			}
		}
		if reg != nil {
			p.d.Unregister(reg.key)
			p.release(reg.key.A)
		}
	}()
	readyCh := ready
	var pkts <-chan icmpx.Packet
	for {
		select {
		case r := <-readyCh:
			reg, readyCh, pkts, sent = &r, nil, r.ch, r.sent
		case pk := <-pkts:
			return p.fromPacket(pk, sent)
		case r := <-done:
			pan.Rethrow() // a panic in the dial (or its Control hook) surfaces on the probe's goroutine
			if netguard.IsBlocked(r.err) {
				// The Control hook's re-check refused: no SYN was sent. This ends the
				// trace; it is not a lost probe.
				return lostOrBlocked(r.err)
			}
			if reg == nil {
				select {
				case x := <-ready: // a hook that registered did so before the dial ended
					reg, pkts, sent = &x, x.ch, x.sent
				default:
				}
			}
			// The target's SYN-ACK or reset ends the connect: the agent's time, no
			// kernel stamp (rx_clock mixed or user).
			reached := reply{from: p.dst, rtt: core.Ms(r.at.Sub(sent)), reached: true}
			if r.err == nil {
				return reached // the handshake completed
			}
			// The dial failed. The system fails a connecting socket on any ICMP error,
			// Time Exceeded included, and puts that packet on the raw socket just before
			// it does, or on macOS just after (icmpx.Demux.Sync), but the Demux reader may
			// hand it on well after this goroutine saw the dial error: settle waits for that.
			//
			// ECONNREFUSED is such a failure too. Only a RST from the target
			// reaches it; an ICMP port unreachable (an on-path firewall's REJECT
			// rule, or the target's own) turns into the same error, and the packet
			// names who sent it. So a refusal reaches the target only if no ICMP
			// packet came; a packet is judged by fromPacket.
			refused := errors.Is(r.err, syscall.ECONNREFUSED)
			if pkts == nil {
				if refused {
					return reached
				}
				return lost() // the Control hook never registered (the socket could not be prepared)
			}
			if endedByItsContext(r.err) {
				// The probe ran out of time, or the trace ended: no ICMP packet ended
				// the connect, so none is due. One already handed on still counts.
				select {
				case pk := <-pkts:
					return p.fromPacket(pk, sent)
				default:
					return lost()
				}
			}
			pk, got, timedOut := p.settle(ctx, dctx, pkts, r.at)
			switch {
			case got:
				return p.fromPacket(pk, sent)
			case ctx.Err() != nil:
				return lost()
			case refused:
				// A genuine RST: no ICMP packet came. Unless the packet was not seen:
				// count the verdicts that may be wrong.
				if timedOut {
					syncCapped.Add(1)
				}
				if d, ok := p.dropsNow(); ok && d > reg.drops {
					refusedAfterDrops.Add(1)
				}
				return reached
			}
			return lost()
		}
	}
}

// endedByItsContext reports whether a dial ended because its context did:
// context.DeadlineExceeded or context.Canceled, and os.ErrDeadlineExceeded.
// Go also sets the connecting socket's write deadline to the context's
// deadline (netFD.connect), and when the poller's timer fires before the
// context's own, connect returns that "i/o timeout", which is not
// context.DeadlineExceeded (seen on a CI host under load).
func endedByItsContext(err error) bool {
	return errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) ||
		errors.Is(err, os.ErrDeadlineExceeded)
}

// settle waits, for a probe whose connect failed at failed with an error of
// its own (not its context's), until the ICMP packet that may have caused
// the failure has been handed to pkts, and returns it (got) or reports that
// none came. It asks the Demux to hand on what the kernel had queued
// (Demux.Sync) and looks at pkts once that is done. Sync may take until the
// later of the probe's own deadline (dctx's) and icmpGrace after the
// failure, and at most 2 s (Sync's own bound); it ends early when ctx ends.
// So a probe ends by the same bound as before v1.5 at worst (a failure just
// before its deadline, then the grace), but one that failed early may now
// wait up to its deadline where the grace was 100 ms, when the reader cannot
// hand on what was queued before that. No other probe waits for it (claim).
// A Sync that ran out of time counts as no packet; timedOut reports it
// (SyncCapped). When the Demux cannot tell (icmpx.ErrSyncUnsupported: a Linux
// ping socket) the probe waits icmpGrace for the packet as it did before
// v1.5.
func (p *tcpProber) settle(ctx, dctx context.Context, pkts <-chan icmpx.Packet, failed time.Time) (pk icmpx.Packet, got, timedOut bool) {
	deadline := failed.Add(icmpGrace)
	if d, ok := dctx.Deadline(); ok && d.After(deadline) {
		deadline = d
	}
	sctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel() // also stops a Sync still under way
	sync := p.sync
	if sync == nil {
		sync = p.d.Sync
	}
	synced := make(chan error, 1)
	go func() { synced <- sync(sctx) }()
	select {
	case pk := <-pkts:
		return pk, true, false
	case <-ctx.Done():
		return icmpx.Packet{}, false, false
	case err := <-synced:
		if !errors.Is(err, icmpx.ErrSyncUnsupported) {
			// Synced (nil), or out of time: whatever the reader has handed on is
			// in pkts by now.
			select {
			case pk := <-pkts:
				return pk, true, false
			default:
				return icmpx.Packet{}, false, errors.Is(err, context.DeadlineExceeded)
			}
		}
	}
	t := time.NewTimer(icmpGrace)
	defer t.Stop()
	select {
	case pk := <-pkts:
		return pk, true, false
	case <-t.C:
	case <-ctx.Done():
	}
	return icmpx.Packet{}, false, false
}
