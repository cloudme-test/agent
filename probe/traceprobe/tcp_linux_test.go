//go:build linux

package traceprobe

import (
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"net/netip"
	"os"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"

	"go.cloud.me/test-agent/netguard/netguardtest"
	"go.cloud.me/test-agent/probe/core"
	"go.cloud.me/test-agent/probe/icmpx"
	"go.cloud.me/test-agent/proto"
)

// sendUnreachable sends, as from, an ICMP "destination unreachable" with
// code (3: port unreachable, the default; 1: host unreachable) to 127.0.0.1
// that quotes a TCP segment from 127.0.0.1 to 127.0.0.1 whose first 8 bytes
// (the ports and the sequence number) are seg, as a firewall with a REJECT
// rule answers a SYN. The kernel fails the connect (ECONNREFUSED for code 3,
// EHOSTUNREACH for 1) only if the sequence number is the SYN's: tcp_v4_err
// ignores an error that quotes a sequence number outside what the socket
// has sent (LINUX_MIB_OUTOFWINDOWICMPS).
func sendUnreachable(t *testing.T, from netip.Addr, code int, seg []byte) {
	t.Helper()
	pc, err := icmp.ListenPacket("ip4:icmp", from.String())
	if err != nil {
		t.Errorf("raw socket as %v: %v", from, err)
		return
	}
	defer pc.Close()
	quoted := make([]byte, 28) // the original IP header and the first 8 bytes of the TCP header
	quoted[0] = 0x45
	binary.BigEndian.PutUint16(quoted[2:], 40)
	quoted[8] = 1 // TTL
	quoted[9] = 6 // TCP
	copy(quoted[12:16], lo.AsSlice())
	copy(quoted[16:20], lo.AsSlice())
	copy(quoted[20:28], seg[:8])
	if code == 0 {
		code = 3
	}
	b, err := (&icmp.Message{Type: ipv4.ICMPTypeDestinationUnreachable, Code: code, Body: &icmp.DstUnreach{Data: quoted}}).Marshal(nil)
	if err != nil {
		t.Errorf("marshal: %v", err)
		return
	}
	if _, err := pc.WriteTo(b, &net.IPAddr{IP: lo.AsSlice()}); err != nil {
		t.Errorf("send as %v: %v", from, err)
	}
}

// silentPort is a loopback TCP port whose SYNs get no answer at all: a
// listener with a backlog of 0 whose accept queue already holds a connection.
// Linux drops a SYN for a listener whose accept queue is full
// (sk_acceptq_is_full in tcp_conn_request), without a RST, so a connect to it
// stays in SYN_SENT until something else ends it. The connection that fills
// the queue may itself be dropped (a kernel that counts a backlog of 0 as
// full already, without SYN cookies); the port is silent either way, which a
// last connect checks.
func silentPort(t *testing.T) int {
	t.Helper()
	fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Bind(fd, &syscall.SockaddrInet4{Addr: [4]byte{127, 0, 0, 1}}); err != nil {
		syscall.Close(fd)
		t.Fatal(err)
	}
	if err := syscall.Listen(fd, 0); err != nil {
		syscall.Close(fd)
		t.Fatal(err)
	}
	f := os.NewFile(uintptr(fd), "silent listener")
	ln, err := net.FileListener(f)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	addr := ln.Addr().String()
	if c, err := net.DialTimeout("tcp4", addr, 2*time.Second); err == nil { // fills the accept queue (never accepted)
		t.Cleanup(func() { c.Close() })
	}
	if c, err := net.DialTimeout("tcp4", addr, 200*time.Millisecond); err == nil {
		c.Close()
		t.Fatal("a connect to the full listener succeeded: the kernel did not drop its SYN")
	} else if ne, ok := err.(net.Error); !ok || !ne.Timeout() {
		t.Fatalf("a connect to the full listener = %v, want no answer (a timeout)", err)
	}
	return ln.Addr().(*net.TCPAddr).Port
}

// refuser answers the SYNs of a prober's probes as a router's REJECT rule
// does. A raw TCP socket gets its copy of each SYN to 127.0.0.1:port (Linux
// hands raw sockets an incoming segment before TCP drops it at the full
// listener: raw_local_deliver, then tcp_v4_rcv); for a SYN from a local port
// a probe registered (expect) it sends an ICMP port unreachable from `from`
// that quotes the SYN, sequence number and all, and the kernel fails the
// connect with ECONNREFUSED.
type refuser struct {
	t      *testing.T
	from   netip.Addr
	port   int
	code   int    // of the ICMP answer (sendUnreachable)
	before func() // called just before each answer is sent; nil for none
	c      net.PacketConn
	done   chan struct{}
	mu     sync.Mutex
	ports  map[int]bool
}

func startRefuser(t *testing.T, from netip.Addr, port, code int, before func()) *refuser {
	t.Helper()
	c, err := net.ListenPacket("ip4:tcp", lo.String())
	if err != nil {
		t.Fatalf("raw TCP socket: %v (the tests run as root with NET_RAW)", err)
	}
	r := &refuser{t: t, from: from, port: port, code: code, before: before, c: c, done: make(chan struct{}), ports: make(map[int]bool)}
	go r.run()
	t.Cleanup(r.stop)
	return r
}

// expect has the SYNs from lport answered.
func (r *refuser) expect(lport int) {
	r.mu.Lock()
	r.ports[lport] = true
	r.mu.Unlock()
}

func (r *refuser) run() {
	defer close(r.done)
	b := make([]byte, 1500)
	for {
		n, _, err := r.c.ReadFrom(b) // the TCP segment: the IPv4 header is stripped
		if err != nil {
			return // closed
		}
		if n < 20 || int(binary.BigEndian.Uint16(b[2:4])) != r.port || b[13]&0x12 != 0x02 {
			continue // not a SYN (a SYN-ACK has 0x10 too) to the port
		}
		r.mu.Lock()
		ok := r.ports[int(binary.BigEndian.Uint16(b[0:2]))]
		r.mu.Unlock()
		if ok {
			if r.before != nil {
				r.before()
			}
			sendUnreachable(r.t, r.from, r.code, b[:8])
		}
	}
}

// stop ends the answers (also from t.Cleanup; twice is fine).
func (r *refuser) stop() {
	r.c.Close()
	<-r.done
}

// refusingProber is a TCP prober for a silent loopback port (silentPort) whose
// every SYN is answered by an ICMP port unreachable from `from` (refuser), as
// an on-path firewall's REJECT rule answers it: in SYN_SENT the kernel turns
// that ICMP error into ECONNREFUSED, the same error a RST from the target
// gives, while the packet that names the sender sits in the raw socket. The
// target answers nothing, as on a real path where the SYN does not get past
// the router: the ICMP packet is what ends the connect. (An earlier version
// used a closed port, whose RST failed the connect at once, and sent an ICMP
// packet that quoted sequence number 0, which the kernel ignores, from a
// goroutine 10 ms after the Control hook; on a busy CI host it came after the
// probe's icmpGrace, which then judged the loopback RST alone: "reached" from
// 127.0.0.1.) wait must be called after the probes ended.
func refusingProber(t *testing.T, from netip.Addr, port int) (p *tcpProber, wait func()) {
	t.Helper()
	pr, err := newProber("tcp", lo, port, netguardtest.Loopback(t, lo))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pr.close)
	r := startRefuser(t, from, port, 0, nil)
	p = pr.(*tcpProber)
	p.afterRegister = r.expect // before connect() sends the SYN
	return p, r.stop
}

// TestTCPRefusedByRouterNamesTheRouter: a connect refused because an on-path
// router answered the SYN with ICMP port unreachable is that router's hop and
// stops the trace there; it must not be reported as the target answering.
// ECONNREFUSED alone cannot tell it from the target's RST, the ICMP packet can.
func TestTCPRefusedByRouterNamesTheRouter(t *testing.T) {
	router := netip.MustParseAddr("127.0.0.2")
	port := silentPort(t)
	p, wait := refusingProber(t, router, port)
	for i := 0; i < 3; i++ {
		r := p.probe(context.Background(), 1, time.Second)
		if r.from != router || !r.stop || r.reached || r.rtt < 0 {
			t.Fatalf("probe %d = %+v, want the router %v with stop and not reached", i, r, router)
		}
	}
	res, err := traceVia(context.Background(), loEnv(t), p, lo, proto.TraceParams{Host: "127.0.0.1", Protocol: "tcp", Port: port, MaxHops: 30, Queries: 2}, func(proto.TraceHop) {})
	wait()
	if err != nil || res.Reached || len(res.Hops) != 1 || res.Hops[0].IP != router.String() {
		t.Fatalf("trace = %+v, %v; want one hop from the router, not reached", res, err)
	}
	valid(t, "result-trace.json", res)
}

// TestTCPRefusedByTargetICMPIsReached: the target itself refusing with ICMP
// port unreachable (its own firewall) reaches it.
func TestTCPRefusedByTargetICMPIsReached(t *testing.T) {
	port := silentPort(t)
	p, wait := refusingProber(t, lo, port)
	r := p.probe(context.Background(), 1, time.Second)
	wait()
	if r.from != lo || !r.reached || r.stop || r.rtt < 0 {
		t.Fatalf("probe = %+v, want the target reached", r)
	}
}

// TestTCPRefusedByRSTIsReached: a genuine RST from the target (no ICMP packet)
// still reaches it, and the RTT is the dial's, not the wait for an ICMP packet:
// with the settle made to take a known extra 100 ms after Sync, the RTT fits in
// the probe's time less those 100 ms, however slow the host (an earlier version
// asked for at most 50 ms, a wall-clock bound a busy host can break).
func TestTCPRefusedByRSTIsReached(t *testing.T) {
	pr, err := newProber("tcp", lo, closedPort(t, "tcp"), netguardtest.Loopback(t, lo))
	if err != nil {
		t.Fatal(err)
	}
	defer pr.close()
	p := pr.(*tcpProber)
	const wait = 100 * time.Millisecond
	p.sync = func(ctx context.Context) error {
		err := p.d.Sync(ctx)
		time.Sleep(wait) // the settle ends at least this long after the dial did
		return err
	}
	start := time.Now()
	r := p.probe(context.Background(), 1, time.Second)
	took := time.Since(start)
	if r.from != lo || !r.reached || r.stop || r.rtt < 0 || r.rtt > core.Ms(took-wait) {
		t.Fatalf("probe = %+v after %v, want the target reached with an RTT within %v (the probe's time less the %v of settling)", r, took, took-wait, wait)
	}
}

// TestTCPProbeRTTStartsAtTheSYN: the RTT of a TCP probe runs from the moment
// the SYN can leave, the end of the dialer's Control hook, not from before
// the socket was prepared: a probe whose local port is still claimed by an
// earlier one waits there (until that probe has settled), and that wait is no
// network time. So the RTT fits between the end of that wait and the probe's
// return, however late the scheduler runs the dial on a busy host (an earlier
// version of the test asked for under 40 ms, and a loopback handshake took
// 613 ms on a loaded CI host); one counted from before the wait holds its
// 80 ms too.
func TestTCPProbeRTTStartsAtTheSYN(t *testing.T) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	pr, err := newProber("tcp", lo, l.Addr().(*net.TCPAddr).Port, netguardtest.Loopback(t, lo))
	if err != nil {
		t.Fatal(err)
	}
	defer pr.close()
	p := pr.(*tcpProber)
	const setup = 80 * time.Millisecond
	var setupDone time.Time // read after the probe: the hook runs before the dial it ends reports
	p.afterRegister = func(int) {
		time.Sleep(setup) // stands for the wait in claim
		setupDone = time.Now()
	}
	r := p.probe(context.Background(), 64, time.Second)
	span := time.Since(setupDone)
	if !r.reached || r.rtt < 0 || r.rtt > core.Ms(span) {
		t.Fatalf("probe = %+v, want an RTT within the %v from the end of the %v of setup to the probe's return", r, span, setup)
	}
}

// readerGate holds a Demux reader at one point (StallReaderForTest) from
// the moment it is shut until a while after openAfter.
type readerGate struct {
	mu  sync.Mutex
	cur *gateHold // nil: the reader goes on
}

type gateHold struct {
	ch   chan struct{}
	once sync.Once
}

func (h *gateHold) release() { h.once.Do(func() { close(h.ch) }) }

func (g *readerGate) shut() {
	g.mu.Lock()
	g.cur = &gateHold{ch: make(chan struct{})}
	g.mu.Unlock()
}

// openAfter opens the gate shut now, d from now.
func (g *readerGate) openAfter(d time.Duration) {
	g.mu.Lock()
	h := g.cur
	g.mu.Unlock()
	if h == nil {
		return
	}
	time.AfterFunc(d, func() {
		g.mu.Lock()
		if g.cur == h {
			g.cur = nil
		}
		g.mu.Unlock()
		h.release()
	})
}

// open opens it at once (the end of the test: closing the Demux waits for
// a reader held here).
func (g *readerGate) open() {
	g.mu.Lock()
	h := g.cur
	g.cur = nil
	g.mu.Unlock()
	if h != nil {
		h.release()
	}
}

func (g *readerGate) wait() {
	g.mu.Lock()
	h := g.cur
	g.mu.Unlock()
	if h != nil {
		<-h.ch
	}
}

// TestTCPStalledReaderStillNamesTheRouter: a router's ICMP refusal still names
// the router and stops the trace when the Demux reader hands the packet on
// 200 ms late, as on a busy node, wherever the reader is held: before its
// receive (the packet waits in the kernel's queue) or between the read and the hand.
// Before v1.5 the probe waited a fixed icmpGrace (100 ms) after the refusal
// and then took it for the target's own RST: reached, from the target. The
// reader is held from the probe's registration (before its SYN) until 200 ms
// after the router answered, so the answer always waits that long, and other
// ICMP traffic the raw socket gets meanwhile (go test runs packages in
// parallel, icmpx's echoes among them) waits once with it instead of 200 ms a
// packet, which would leave the reader behind for good.
func TestTCPStalledReaderStillNamesTheRouter(t *testing.T) {
	router := netip.MustParseAddr("127.0.0.2")
	const stall = 200 * time.Millisecond
	for _, point := range []string{"receive", "hand"} {
		t.Run("held before the "+point, func(t *testing.T) {
			port := silentPort(t)
			pr, err := newProber("tcp", lo, port, netguardtest.Loopback(t, lo))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(pr.close)
			var gate readerGate
			t.Cleanup(gate.open) // runs before pr.close
			r := startRefuser(t, router, port, 0, func() { gate.openAfter(stall) })
			p := pr.(*tcpProber)
			p.afterRegister = func(lport int) {
				gate.shut()
				r.expect(lport)
			}
			if point == "receive" {
				p.d.StallReaderForTest(gate.wait, nil)
			} else {
				p.d.StallReaderForTest(nil, gate.wait)
			}
			for i := 0; i < 2; i++ {
				start := time.Now()
				res := p.probe(context.Background(), 1, 3*time.Second)
				if res.from != router || !res.stop || res.reached || res.rtt < 0 {
					t.Fatalf("probe %d = %+v, want the router %v with stop and not reached", i, res, router)
				}
				if took := time.Since(start); took < stall {
					t.Fatalf("probe %d took %v: the reader was not held for %v", i, took, stall)
				}
			}
		})
	}
}

// TestTCPSettleFallsBackToTheGrace: where the Demux cannot tell whether it
// has handed on what the kernel queued (icmpx.ErrSyncUnsupported: a ping
// socket, not Linux), a TCP probe whose connect was refused waits icmpGrace
// for an ICMP packet, as before v1.5, and only then takes the refusal for the
// target's RST. With Sync it asks once and needs no grace.
func TestTCPSettleFallsBackToTheGrace(t *testing.T) {
	pr, err := newProber("tcp", lo, closedPort(t, "tcp"), netguardtest.Loopback(t, lo))
	if err != nil {
		t.Fatal(err)
	}
	defer pr.close()
	p := pr.(*tcpProber)
	var calls atomic.Int32
	p.sync = func(context.Context) error {
		calls.Add(1)
		return fmt.Errorf("test: %w", icmpx.ErrSyncUnsupported)
	}
	start := time.Now()
	r := p.probe(context.Background(), 1, time.Second)
	// The grace starts after the dial ended, so the RTT, the dial's, fits in the
	// probe's time less the grace whatever the scheduler does.
	if took := time.Since(start); r.from != lo || !r.reached || r.stop || took < icmpGrace || r.rtt < 0 ||
		r.rtt > core.Ms(took-icmpGrace) || calls.Load() != 1 {
		t.Fatalf("probe = %+v after %v (%d Syncs), want the target reached after the %v grace, its RTT without it", r, took, calls.Load(), icmpGrace)
	}
	calls.Store(0)
	p.sync = func(ctx context.Context) error {
		calls.Add(1)
		return p.d.Sync(ctx)
	}
	start = time.Now()
	r = p.probe(context.Background(), 1, time.Second)
	if took := time.Since(start); r.from != lo || !r.reached || r.stop || r.rtt < 0 || r.rtt > core.Ms(took) || calls.Load() != 1 {
		t.Fatalf("probe with Sync = %+v after %v (%d Syncs), want the target reached after one Sync", r, took, calls.Load())
	}
}

// TestTCPSettleOnlyAfterAConnectError: a TCP probe that runs out of time
// (nothing answered its SYN) asks the Demux for nothing: no ICMP packet ended
// its connect, so none is due.
func TestTCPSettleOnlyAfterAConnectError(t *testing.T) {
	pr, err := newProber("tcp", lo, silentPort(t), netguardtest.Loopback(t, lo))
	if err != nil {
		t.Fatal(err)
	}
	defer pr.close()
	p := pr.(*tcpProber)
	var calls atomic.Int32
	p.sync = func(ctx context.Context) error {
		calls.Add(1)
		return p.d.Sync(ctx)
	}
	r := p.probe(context.Background(), 1, 200*time.Millisecond)
	if r.from.IsValid() || r.reached || r.stop || r.rtt >= 0 || calls.Load() != 0 {
		t.Fatalf("probe = %+v (%d Syncs), want lost without a Sync", r, calls.Load())
	}
}

// floodICMP sends echo replies from 127.0.0.3 to 127.0.0.1, 4 every 2 ms
// (about 2000 a second, answering no probe) until the test ends: the ICMP
// traffic of a busy node, which every raw socket gets.
func floodICMP(t *testing.T) {
	t.Helper()
	pc, err := icmp.ListenPacket("ip4:icmp", "127.0.0.3")
	if err != nil {
		t.Fatalf("raw socket as 127.0.0.3: %v (the tests run as root with NET_RAW)", err)
	}
	b, err := (&icmp.Message{Type: ipv4.ICMPTypeEchoReply, Body: &icmp.Echo{ID: 4243, Seq: 1, Data: []byte("flood")}}).Marshal(nil)
	if err != nil {
		t.Fatal(err)
	}
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		tk := time.NewTicker(2 * time.Millisecond)
		defer tk.Stop()
		for {
			for range 4 {
				pc.WriteTo(b, &net.IPAddr{IP: lo.AsSlice()})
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

// TestTCPSettleUnderICMPTraffic: while the node keeps getting ICMP faster than
// a slow reader (2 ms a message) hands it on, so the raw socket's queue never
// drains, a refused probe is still judged right and does not wait until its
// deadline: a router's refusal names the router, and a genuine RST reaches the
// target with a Sync that finished (it is done once a message stamped after it
// began is handed on), not one that ran out of time. Waiting for an empty
// queue ran to the end every time.
func TestTCPSettleUnderICMPTraffic(t *testing.T) {
	router := netip.MustParseAddr("127.0.0.2")
	for _, c := range []struct {
		name   string
		refuse bool // a router's ICMP refusal; else the target's RST
	}{{"router refusal", true}, {"target RST", false}} {
		t.Run(c.name, func(t *testing.T) {
			var port int
			var p *tcpProber
			if c.refuse {
				port = silentPort(t)
				p, _ = refusingProber(t, router, port) // the refuser stops at the test's end
			} else {
				port = closedPort(t, "tcp")
				pr, err := newProber("tcp", lo, port, netguardtest.Loopback(t, lo))
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(pr.close)
				p = pr.(*tcpProber)
			}
			p.d.StallReaderForTest(nil, func() { time.Sleep(2 * time.Millisecond) })
			var syncErrs []error
			var mu sync.Mutex
			p.sync = func(ctx context.Context) error {
				err := p.d.Sync(ctx)
				mu.Lock()
				syncErrs = append(syncErrs, err)
				mu.Unlock()
				return err
			}
			floodICMP(t)
			r := p.probe(context.Background(), 1, 3*time.Second)
			mu.Lock()
			defer mu.Unlock()
			if c.refuse {
				if r.from != router || !r.stop || r.reached {
					t.Fatalf("probe = %+v, want the router %v with stop", r, router)
				}
				return
			}
			if r.from != lo || !r.reached || r.stop || len(syncErrs) != 1 || syncErrs[0] != nil {
				t.Fatalf("probe = %+v, Syncs %v; want the target reached after one Sync that finished", r, syncErrs)
			}
		})
	}
}

// TestTCPProbeDoesNotWaitForAHeldPort: a TCP probe whose kernel-chosen local
// port an earlier probe still holds (that probe is settling, which may last
// until its own deadline) dials again for another port at once, and reaches
// the target in its own time. Before, it waited for the earlier probe in the
// Control hook: here, held past its timeout, it was lost.
func TestTCPProbeDoesNotWaitForAHeldPort(t *testing.T) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	pr, err := newProber("tcp", lo, l.Addr().(*net.TCPAddr).Port, netguardtest.Loopback(t, lo))
	if err != nil {
		t.Fatal(err)
	}
	defer pr.close()
	p := pr.(*tcpProber)
	const timeout = 3 * time.Second // the probe's own time; the earlier probe holds the port twice as long
	var held atomic.Int32
	p.beforeClaim = func(lport int) {
		if held.CompareAndSwap(0, int32(lport)) {
			p.claim(lport) // an earlier probe still settling holds the first port the kernel gives
			time.AfterFunc(2*timeout, func() { p.release(lport) })
		}
	}
	r := p.probe(context.Background(), 64, timeout)
	if !r.reached || r.from != lo || r.rtt < 0 || held.Load() == 0 {
		t.Fatalf("probe = %+v (held port %d), want the target reached on another port", r, held.Load())
	}
}

// TestTCPCountsRefusalsItCouldNotCheck: SyncCapped counts a refused probe
// taken for the target's RST because its Sync ran out of time without a
// packet, and only that: not one whose Sync finished, not one that got its
// packet, not one refused otherwise (host unreachable is no RST).
// RefusedAfterDrops counts a refused probe taken for the RST while the raw
// socket dropped messages since the probe's SYN, and not without drops or
// when the socket does not report them.
func TestTCPCountsRefusalsItCouldNotCheck(t *testing.T) {
	router := netip.MustParseAddr("127.0.0.2")
	type counts struct{ capped, drops int64 }
	now := func() counts { return counts{SyncCapped(), RefusedAfterDrops()} }
	for _, c := range []struct {
		name  string
		setup func(t *testing.T) *tcpProber
		sync  error // what Sync returns, after the real Sync (nil: the real answer)
		drops []uint32
		known bool
		want  counts
		from  netip.Addr // the reply's sender: lo for the target, else a router
	}{
		{name: "RST, Sync out of time", setup: rstProber, sync: context.DeadlineExceeded, want: counts{1, 0}, from: lo},
		{name: "RST, Sync done", setup: rstProber, want: counts{0, 0}, from: lo},
		{name: "RST, drops since the SYN", setup: rstProber, drops: []uint32{3, 4}, known: true, want: counts{0, 1}, from: lo},
		{name: "RST, no drops since the SYN", setup: rstProber, drops: []uint32{3, 3}, known: true, want: counts{0, 0}, from: lo},
		{name: "RST, drops not reported", setup: rstProber, drops: []uint32{0, 9}, known: false, want: counts{0, 0}, from: lo},
		{name: "a router's refusal, out of time after its packet", setup: func(t *testing.T) *tcpProber {
			p, _ := refusingProber(t, router, silentPort(t))
			return p
		}, sync: context.DeadlineExceeded, want: counts{0, 0}, from: router},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := c.setup(t)
			if c.sync != nil {
				p.sync = func(ctx context.Context) error {
					p.d.Sync(ctx) // the packet, if any, is handed on
					return c.sync
				}
			}
			if c.drops != nil {
				var n atomic.Int32
				p.drops = func() (uint32, bool) { // the first call is before the SYN
					return c.drops[min(int(n.Add(1))-1, len(c.drops)-1)], c.known
				}
			}
			before := now()
			r := p.probe(context.Background(), 1, time.Second)
			got := now()
			got.capped -= before.capped
			got.drops -= before.drops
			if r.from != c.from || got != c.want {
				t.Fatalf("probe = %+v, counted %+v; want from %v, counted %+v", r, got, c.from, c.want)
			}
		})
	}
	t.Run("host unreachable, Sync out of time", func(t *testing.T) {
		port := silentPort(t)
		pr, err := newProber("tcp", lo, port, netguardtest.Loopback(t, lo))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(pr.close)
		p := pr.(*tcpProber)
		hold := make(chan struct{})
		t.Cleanup(func() { close(hold) })              // before pr.close: Close waits for the reader
		p.d.StallReaderForTest(nil, func() { <-hold }) // the packet stays unhanded
		r := startRefuser(t, router, port, 1, nil)
		p.afterRegister = r.expect
		p.sync = func(context.Context) error { return context.DeadlineExceeded }
		before := now()
		res := p.probe(context.Background(), 1, time.Second)
		if got := now(); res.reached || res.from.IsValid() || got != before {
			t.Fatalf("probe = %+v, counted %+v; want lost and nothing counted (no RST to misjudge)", res, counts{got.capped - before.capped, got.drops - before.drops})
		}
	})
}

// rstProber is a TCP prober for a closed loopback port: every SYN gets the
// target's RST.
func rstProber(t *testing.T) *tcpProber {
	pr, err := newProber("tcp", lo, closedPort(t, "tcp"), netguardtest.Loopback(t, lo))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pr.close)
	return pr.(*tcpProber)
}
