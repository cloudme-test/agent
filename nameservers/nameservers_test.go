package nameservers

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/miekg/dns"

	"go.cloud.me/test-agent/netguard"
	"go.cloud.me/test-agent/proto"
)

// quick is the pace of the tests: a fifth of the real one.
var quick = pace{
	rounds:   []time.Duration{0, 200 * time.Millisecond, 300 * time.Millisecond, 400 * time.Millisecond, 600 * time.Millisecond, 800 * time.Millisecond},
	patience: time.Second, whole: 2 * time.Second, spare: 500 * time.Millisecond, behind: 100 * time.Millisecond, hold: 500 * time.Millisecond,
	grace: 50 * time.Millisecond, connect: 300 * time.Millisecond,
	routine: time.Hour, outAgain: 100 * time.Millisecond, refill: time.Hour,
}

// fake is a name server. do gets each question and its number at this server, over all
// names; what it returns is sent, nil: nothing is.
type fake struct {
	addr string // what the Keeper believes it to be
	do   func(n int, w dns.ResponseWriter, q *dns.Msg) *dns.Msg
	n    atomic.Int32
	real string
	// pieces, when set, is the pause between the four pieces of an answer over TCP.
	pieces time.Duration
	mu     sync.Mutex
	seen   []string // type and port of each question
}

func (f *fake) ServeDNS(w dns.ResponseWriter, q *dns.Msg) {
	n := int(f.n.Add(1))
	f.mu.Lock()
	f.seen = append(f.seen, dns.TypeToString[q.Question[0].Qtype]+" "+w.RemoteAddr().Network()+" "+w.RemoteAddr().String())
	f.mu.Unlock()
	if m := f.do(n, w, q); m != nil {
		_ = w.WriteMsg(m)
	}
}

func (f *fake) questions() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.seen)
}

// answer is a good answer to q with address a (AAAA: none, unless a is one).
func answer(q *dns.Msg, a string) *dns.Msg {
	m := new(dns.Msg)
	m.SetReply(q)
	m.RecursionAvailable = true
	ip, h := netip.MustParseAddr(a), dns.RR_Header{Name: q.Question[0].Name, Class: dns.ClassINET, Ttl: 60}
	switch {
	case q.Question[0].Qtype == dns.TypeA && ip.Is4():
		h.Rrtype = dns.TypeA
		m.Answer = []dns.RR{&dns.A{Hdr: h, A: ip.AsSlice()}}
	case q.Question[0].Qtype == dns.TypeAAAA && ip.Is6():
		h.Rrtype = dns.TypeAAAA
		m.Answer = []dns.RR{&dns.AAAA{Hdr: h, AAAA: ip.AsSlice()}}
	}
	return m
}

func code(q *dns.Msg, rcode int) *dns.Msg {
	m := new(dns.Msg)
	m.SetRcode(q, rcode)
	m.RecursionAvailable = true
	return m
}

func says(a string) func(int, dns.ResponseWriter, *dns.Msg) *dns.Msg {
	return func(_ int, _ dns.ResponseWriter, q *dns.Msg) *dns.Msg { return answer(q, a) }
}

func silent(int, dns.ResponseWriter, *dns.Msg) *dns.Msg { return nil }

// late answers each question after d.
func late(d time.Duration, a string) func(int, dns.ResponseWriter, *dns.Msg) *dns.Msg {
	return func(_ int, _ dns.ResponseWriter, q *dns.Msg) *dns.Msg { time.Sleep(d); return answer(q, a) }
}

// pieceListener makes every write go out in four pieces.
type pieceListener struct {
	net.Listener
	pause time.Duration
}

func (l pieceListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	return pieceConn{c, l.pause}, err
}

type pieceConn struct {
	net.Conn
	pause time.Duration
}

func (c pieceConn) Write(b []byte) (int, error) {
	n := 0
	for i := range 4 {
		if i > 0 {
			time.Sleep(c.pause)
		}
		m, err := c.Conn.Write(b[len(b)*i/4 : len(b)*(i+1)/4])
		if n += m; err != nil {
			return n, err
		}
	}
	return n, nil
}

// keeper starts the fakes and returns a Keeper that has them as its servers, in this
// order. Their addresses are public ones by default: 192.0.2.1, .2, .3.
func keeper(t *testing.T, change func(*Options), fakes ...*fake) *Keeper {
	t.Helper()
	to := map[string]string{}
	var list []netip.AddrPort
	for i, f := range fakes {
		if f.addr == "" {
			f.addr = fmt.Sprintf("192.0.2.%d:53", i+1)
		}
		var pc net.PacketConn
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		for range 20 { // until a port is free for both
			if err != nil {
				t.Fatal(err)
			}
			if pc, err = net.ListenPacket("udp", ln.Addr().String()); err == nil {
				break
			}
			ln.Close()
			ln, err = net.Listen("tcp", "127.0.0.1:0")
		}
		tcp := ln
		if f.pieces > 0 {
			tcp = pieceListener{ln, f.pieces}
		}
		for _, s := range []*dns.Server{{PacketConn: pc, Handler: f}, {Listener: tcp, Handler: f}} {
			up := make(chan struct{})
			s.NotifyStartedFunc = func() { close(up) }
			go func() { _ = s.ActivateAndServe() }()
			<-up
			t.Cleanup(func() { _ = s.Shutdown() })
		}
		f.real = pc.LocalAddr().String()
		to[f.addr] = f.real
		list = append(list, netip.MustParseAddrPort(f.addr))
	}
	o := Options{Lookups: func() []netip.AddrPort { return list }, Name: "own.example", pace: quick,
		Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
			at, ok := to[address]
			if !ok {
				return nil, fmt.Errorf("asked %s, which is no server of this node", address)
			}
			return (&net.Dialer{}).DialContext(ctx, network, at)
		}}
	if change != nil {
		change(&o)
	}
	return New(o)
}

type result struct {
	addrs []netip.Addr
	err   error
	took  time.Duration
	Timing
}

// lookup looks name up as a probe does and settles the time at once after it.
func lookup(t *testing.T, k *Keeper, name string, fam netguard.Family) result {
	t.Helper()
	ctx, l := Watch(t.Context())
	start := time.Now()
	r := result{}
	_, err := netguard.Resolve(ctx, all{}, resolverFunc(func(ctx context.Context, network, host string) (a []netip.Addr, err error) {
		a, err = netguard.PublicNames(k).LookupNetIP(ctx, network, host)
		r.addrs, r.took = a, time.Since(start)
		return a, err
	}), name, fam)
	r.err, r.Timing = err, l.Settle()
	return r
}

type all struct{}

func (all) Check(netip.Addr) error { return nil }

type resolverFunc func(ctx context.Context, network, host string) ([]netip.Addr, error)

func (f resolverFunc) LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error) {
	return f(ctx, network, host)
}

// between fails unless d is at least a and less than b.
func between(t *testing.T, what string, d, a, b time.Duration) {
	t.Helper()
	if d < a || d >= b {
		t.Errorf("%s: %v, want %v to %v", what, d.Round(time.Millisecond), a, b)
	}
}

const ms = time.Millisecond

func good(t *testing.T, r result, addr string) {
	t.Helper()
	if r.err != nil || !slices.Contains(r.addrs, netip.MustParseAddr(addr)) {
		t.Fatalf("got %v, %v; want %s", r.addrs, r.err, addr)
	}
}

// A healthy node asks exactly what it asked before: A and AAAA once, the first server.
func TestHealthy(t *testing.T) {
	a, b := &fake{do: says("198.51.100.1")}, &fake{do: says("198.51.100.2")}
	k := keeper(t, nil, a, b)
	r := lookup(t, k, "x.example", 0)
	good(t, r, "198.51.100.1")
	if r.Timing != (Timing{}) || a.n.Load() != 2 || b.n.Load() != 0 {
		t.Fatalf("%+v; %d and %d questions, want 2 and 0", r, a.n.Load(), b.n.Load())
	}
}

// The first of two servers is dead. The first lookup costs one round, and says that it
// was waiting; after a check there is none.
func TestFirstServerDead(t *testing.T) {
	a, b := &fake{do: silent}, &fake{do: late(20*ms, "198.51.100.2")}
	k := keeper(t, nil, a, b)
	if d, known := k.State(); known {
		t.Errorf("a state before anything is known: %+v", d)
	}
	r := lookup(t, k, "x.example", 0)
	good(t, r, "198.51.100.2")
	between(t, "the first lookup", r.took, 200*ms, 350*ms)
	if r.Clock != ClockUnsure || r.Waited != 0 {
		t.Errorf("before any check nobody knows that the first server is not just slow: %+v", r.Timing)
	}
	k.check(t.Context(), nil)
	d, _ := k.State()
	if s := d.Servers[0]; s.State != proto.DNSStateSilent || !k.Status()[0].LeftOut || s.Lost != 3 || !d.WellFormed() {
		t.Fatalf("%+v", d)
	}
	if s := d.Servers[1]; s.State != proto.DNSStateOK || k.Status()[1].LeftOut || s.Ms < 20 {
		t.Fatalf("%+v", d)
	}
	before := a.n.Load()
	r = lookup(t, k, "y.example", 0)
	good(t, r, "198.51.100.2")
	between(t, "the next lookup", r.took, 20*ms, 150*ms)
	if r.Timing != (Timing{}) || a.n.Load() != before {
		t.Errorf("%+v, and the dead server was asked %d times", r.Timing, a.n.Load()-before)
	}
	if all, ask := k.ForTests(); len(all) != 2 || len(ask) != 1 || ask[0].String() != b.addr {
		t.Errorf("a DNS test would ask %v of %v", ask, all)
	}
}

// The first question of each type is lost: the waiting for it is taken out, and it
// counts as lost, for the server is there.
func TestWaitingIsTakenOut(t *testing.T) {
	// The second question of each type is answered, after 30 ms: the first was lost.
	var mu sync.Mutex
	asked := map[string]int{}
	var came, went time.Time // the last of the second questions, and the last answer to one
	b := &fake{do: func(_ int, _ dns.ResponseWriter, q *dns.Msg) *dns.Msg {
		mu.Lock()
		k := q.Question[0].String()
		asked[k]++
		n := asked[k]
		if n == 2 {
			came = time.Now()
		}
		mu.Unlock()
		if n == 1 {
			return nil
		}
		time.Sleep(30 * ms)
		if n == 2 {
			mu.Lock()
			went = time.Now()
			mu.Unlock()
		}
		return answer(q, "198.51.100.2")
	}}
	k := keeper(t, nil, b)
	start := time.Now()
	r := lookup(t, k, "x.example", 0)
	good(t, r, "198.51.100.2")
	mu.Lock()
	untilAsked, untilAnswered := came.Sub(start), went.Sub(start)
	mu.Unlock()
	between(t, "the lookup", r.took, 230*ms, untilAnswered+50*ms)
	if r.Clock != ClockAnswer {
		t.Fatalf("%+v", r.Timing)
	}
	// The second question went out after its round, and before the server had it. What is left
	// is the answer's own time.
	between(t, "the waiting", r.Waited, 200*ms, untilAsked+ms)
	if own := r.took - r.Waited; own < 30*ms {
		t.Errorf("the answer's own time: %v, the server alone took 30 ms", own)
	}
	time.Sleep(k.o.pace.patience + 100*ms)
	want := int64(4)
	if r.took >= k.o.pace.rounds[2] { // the computer stood still: one more round was due
		want = int64(b.n.Load())
	}
	if d := k.Status(); d[0].Lost != 2 || d[0].Asked != want {
		t.Errorf("%+v, want %d asked", d, want)
	}
}

// A server that is slow and answers every open question at the same moment, the last
// one first, is shown as slow as it was, whenever the answer comes.
func TestSlowIsNotSilent(t *testing.T) {
	for _, d := range []time.Duration{190 * ms, 210 * ms, 240 * ms, 410 * ms, 500 * ms} {
		t.Run(d.String(), func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			type open struct {
				w dns.ResponseWriter
				q *dns.Msg
			}
			waits, ready := map[string][]open{}, map[string]bool{}
			f := &fake{do: func(_ int, w dns.ResponseWriter, q *dns.Msg) *dns.Msg {
				mu.Lock()
				defer mu.Unlock()
				name := q.Question[0].String()
				if ready[name] {
					return answer(q, "198.51.100.1")
				}
				waits[name] = append(waits[name], open{w, q})
				if len(waits[name]) == 1 {
					time.AfterFunc(d, func() {
						mu.Lock()
						defer mu.Unlock()
						ready[name] = true
						for _, o := range slices.Backward(waits[name]) {
							_ = o.w.WriteMsg(answer(o.q, "198.51.100.1"))
						}
					})
				}
				return nil
			}}
			k := keeper(t, nil, f)
			r := lookup(t, k, "x.example", 0)
			good(t, r, "198.51.100.1")
			between(t, "the lookup", r.took, d, d+80*ms)
			if r.Timing != (Timing{}) {
				t.Errorf("a slow server's time is cut: %+v", r.Timing)
			}
			time.Sleep(k.o.pace.patience + 100*ms)
			if s := k.Status(); s[0].Lost != 0 {
				t.Errorf("a slow server's questions count as lost: %+v", s)
			}
		})
	}
}

// at answers A and AAAA at these times after the first question; a negative one: never.
func at(a, aaaa time.Duration) func(int, dns.ResponseWriter, *dns.Msg) *dns.Msg {
	var once sync.Once
	var start time.Time
	return func(_ int, _ dns.ResponseWriter, q *dns.Msg) *dns.Msg {
		once.Do(func() { start = time.Now() })
		d, addr := a, "198.51.100.1"
		if q.Question[0].Qtype == dns.TypeAAAA {
			d, addr = aaaa, "2001:db8::1"
		}
		if d < 0 {
			return nil
		}
		time.Sleep(time.Until(start.Add(d)))
		return answer(q, addr)
	}
}

// A server that needs about as long as a question gets whose answer is not needed any
// more, or longer: both answers come at about the same time and both are taken, in either
// order and for a test of either family. Nothing counts as lost.
func TestBothAnswersOfASlowServer(t *testing.T) {
	spare := quick.spare
	for _, fam := range []netguard.Family{0, 4, 6} {
		for _, d := range []time.Duration{spare - 20*ms, spare, spare + 20*ms, spare + 200*ms} {
			for name, times := range map[string][2]time.Duration{"together": {d, d}, "A first": {d, d + 40*ms}, "AAAA first": {d + 40*ms, d}} {
				t.Run(fmt.Sprintf("family %d, %v, %s", fam, d, name), func(t *testing.T) {
					t.Parallel()
					k := keeper(t, nil, &fake{do: at(times[0], times[1])})
					r := lookup(t, k, "x.example", fam)
					if r.err != nil || len(r.addrs) != 2 {
						t.Errorf("addresses %v, %v", r.addrs, r.err)
					}
					time.Sleep(k.o.pace.patience + 100*ms)
					if s := k.Status(); s[0].Lost != 0 {
						t.Errorf("a slow server's questions count as lost: %+v", s)
					}
				})
			}
		}
	}
}

// refuses is a guard that lets no IPv6 address through.
type refuses struct{}

func (refuses) Check(a netip.Addr) error {
	if a.Is6() {
		return &netguard.BlockedError{IP: a, Reason: netguard.ReasonPrivate}
	}
	return nil
}

// A name with one address the guard refuses is refused as a whole, also when a slow server
// gives that address last.
func TestSlowServerAndTheGuard(t *testing.T) {
	d := quick.spare + 100*ms
	for name, do := range map[string]func(int, dns.ResponseWriter, *dns.Msg) *dns.Msg{"together": at(d, d), "the refused one last": at(d, d+40*ms)} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			k := keeper(t, nil, &fake{do: do})
			if a, err := netguard.Resolve(t.Context(), refuses{}, netguard.PublicNames(k), "x.example", 0); !netguard.IsBlocked(err) {
				t.Errorf("%v, %v: want it refused", a, err)
			}
		})
	}
}

// An answer that is not needed and does not come holds the lookup for pace.behind after the
// other one, however that one arrives, and never beyond the whole time.
func TestNeverAnsweredBesideALateOne(t *testing.T) {
	late := quick.spare + 200*ms
	cut := at(late, -1)
	for _, c := range []struct {
		name     string
		f        *fake
		from, to time.Duration
	}{
		{"late", &fake{do: at(late, -1)}, late + quick.behind, late + quick.behind + 100*ms},
		{"in pieces over TCP", &fake{pieces: 60 * ms, do: func(n int, w dns.ResponseWriter, q *dns.Msg) *dns.Msg {
			m := cut(n, w, q)
			if m != nil && w.RemoteAddr().Network() == "udp" {
				m.Answer, m.Truncated = nil, true
			}
			return m
		}}, late + 180*ms, late + 180*ms + 90*ms}, // four pieces, and no pace.behind after the last one
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := lookup(t, keeper(t, nil, c.f), "x.example", 0)
			good(t, r, "198.51.100.1")
			between(t, "the lookup", r.took, c.from, c.to)
		})
	}
}

// How long the question has that is not needed any more, by when the needed one had its
// answer (both from the start): pace.spare in all, or pace.behind after that answer when
// this is later, and never more than the whole time.
func TestLimit(t *testing.T) {
	k := keeper(t, nil, &fake{do: silent})
	start := time.Now()
	for had, want := range map[time.Duration]time.Duration{
		50 * ms: quick.spare, quick.spare - quick.behind: quick.spare, quick.spare: quick.spare + quick.behind,
		quick.spare + 300*ms: quick.spare + 300*ms + quick.behind, quick.whole - 20*ms: quick.whole, quick.whole: quick.whole,
	} {
		for _, fam := range []netguard.Family{0, 4, 6} {
			needed, other := dns.TypeA, dns.TypeAAAA
			if fam == 6 {
				needed, other = other, needed
			}
			l := newLook()
			l.k, l.family = k, fam
			q := &question{typ: other, start: start}
			l.questions[needed] = &question{typ: needed, start: start, had: start.Add(had), end: start.Add(had + time.Minute), enough: true}
			l.questions[other] = q
			if got := l.limit(q).Sub(start); got != want {
				t.Errorf("family %d, the answer after %v: %v, want %v", fam, had, got, want)
			}
			if got := l.limit(l.questions[needed]).Sub(start); got != quick.whole {
				t.Errorf("family %d: the needed question has %v", fam, got)
			}
			l.questions[needed].enough = false // it has no address
			if got := l.limit(q).Sub(start); got != quick.whole {
				t.Errorf("family %d: %v beside an answer without an address", fam, got)
			}
		}
	}
}

// Sockets that are closed because too many are open have not lost anything, and nobody can
// say what the time before was.
func TestTooManySockets(t *testing.T) {
	var mu sync.Mutex
	asked := map[string]int{}
	second := map[string]chan struct{}{} // closed when the second asking has its answer
	k := keeper(t, nil, &fake{do: func(_ int, w dns.ResponseWriter, q *dns.Msg) *dns.Msg {
		name := q.Question[0].String()
		mu.Lock()
		asked[name]++
		n := asked[name]
		if n == 1 {
			second[name] = make(chan struct{})
		}
		answered := second[name]
		mu.Unlock()
		switch n {
		case 1: // after the second one, whenever that comes
			select {
			case <-answered:
				time.Sleep(200 * ms)
			case <-time.After(3 * time.Second):
			}
		case 2:
			_ = w.WriteMsg(answer(q, "198.51.100.1"))
			close(answered)
			return nil
		}
		return answer(q, "198.51.100.1")
	}})
	k.open.Add(maxLate + 1)
	r := lookup(t, k, "x.example", 0)
	good(t, r, "198.51.100.1")
	if r.Clock != ClockUnsure || r.Waited != 0 {
		t.Errorf("%+v", r.Timing)
	}
	time.Sleep(k.o.pace.patience + 100*ms)
	if s := k.Status(); s[0].Lost != 0 {
		t.Errorf("%+v", s)
	}
}

// Every asking has a port and a number of its own; at a forwarder it is the same port
// again, and what waiting there was cannot be told.
func TestPortsOfAskings(t *testing.T) {
	for addr, same := range map[string]bool{"192.0.2.1:53": false, "192.168.1.1:53": true, "127.0.0.53:53": true, "[fe80::1%eth0]:53": true} {
		t.Run(addr, func(t *testing.T) {
			t.Parallel()
			f := &fake{addr: addr, do: func(_ int, _ dns.ResponseWriter, q *dns.Msg) *dns.Msg { return answer(q, "198.51.100.1") }}
			ok := f.do
			var a atomic.Int32
			f.do = func(n int, w dns.ResponseWriter, q *dns.Msg) *dns.Msg {
				if q.Question[0].Qtype == dns.TypeA && a.Add(1) == 1 {
					return nil
				}
				return ok(n, w, q)
			}
			k := keeper(t, nil, f)
			r := lookup(t, k, "x.example", 0)
			good(t, r, "198.51.100.1")
			var ports []string
			for _, s := range f.questions() {
				if strings.HasPrefix(s, "A ") {
					ports = append(ports, s)
				}
			}
			if len(ports) != 2 || (ports[0] == ports[1]) != same {
				t.Errorf("the A questions came from %v", ports)
			}
			if want := map[bool]string{false: ClockAnswer, true: ClockUnsure}[same]; r.Clock != want {
				t.Errorf("%+v, want %s", r.Timing, want)
			}
		})
	}
}

// An error is the server's trouble: the next one is asked at once. That there is no such
// name, or no address, is an answer, and nobody else is asked.
func TestErrorsAndAnswers(t *testing.T) {
	for _, c := range []struct {
		name  string
		first func(q *dns.Msg) *dns.Msg
		moves bool
	}{
		{"SERVFAIL", func(q *dns.Msg) *dns.Msg { return code(q, dns.RcodeServerFailure) }, true},
		{"REFUSED", func(q *dns.Msg) *dns.Msg { return code(q, dns.RcodeRefused) }, true},
		{"a referral without a word", func(q *dns.Msg) *dns.Msg { m := code(q, 0); m.RecursionAvailable = false; return m }, true},
		{"no such name", func(q *dns.Msg) *dns.Msg { return code(q, dns.RcodeNameError) }, false},
		{"no address", func(q *dns.Msg) *dns.Msg { return code(q, 0) }, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			a := &fake{do: func(_ int, _ dns.ResponseWriter, q *dns.Msg) *dns.Msg { return c.first(q) }}
			b := &fake{do: says("198.51.100.2")}
			r := lookup(t, keeper(t, nil, a, b), "x.example", 0)
			between(t, "the lookup", r.took, 0, 150*ms)
			var de *net.DNSError
			if c.moves {
				good(t, r, "198.51.100.2")
			} else if !errors.As(r.err, &de) || !de.IsNotFound || b.n.Load() != 0 {
				t.Errorf("%v, and the second server got %d questions", r.err, b.n.Load())
			}
		})
	}
}

// All answer with errors: the same end as without this package, and no endless asking.
func TestAllErrors(t *testing.T) {
	a := &fake{do: func(_ int, _ dns.ResponseWriter, q *dns.Msg) *dns.Msg { return code(q, dns.RcodeServerFailure) }}
	r := lookup(t, keeper(t, nil, a), "x.example", 0)
	var de *net.DNSError
	if !errors.As(r.err, &de) || de.IsNotFound || de.IsTimeout || !strings.Contains(r.err.Error(), "server misbehaving") {
		t.Errorf("%v", r.err)
	}
	if n := a.n.Load(); n > 4 {
		t.Errorf("%d questions, Go alone asks 4", n)
	}
	between(t, "the lookup", r.took, 0, 150*ms)
}

// The first asking is lost and the second one answered with an error: nobody waits for
// the first any longer.
func TestErrorAtTheSecondAsking(t *testing.T) {
	var said atomic.Pointer[time.Time] // when the last error of the second asking went out
	a := &fake{do: func(n int, w dns.ResponseWriter, q *dns.Msg) *dns.Msg {
		if n <= 2 {
			return nil
		}
		if n <= 4 {
			now := time.Now()
			said.Store(&now)
		}
		return code(q, dns.RcodeServerFailure)
	}}
	k := keeper(t, nil, a)
	start := time.Now()
	r := lookup(t, k, "x.example", 0)
	if r.err == nil || !strings.Contains(r.err.Error(), "server misbehaving") {
		t.Errorf("%v", r.err)
	}
	at := said.Load()
	if at == nil {
		t.Fatal("no second asking was answered")
	}
	between(t, "the lookup", r.took, 200*ms, at.Sub(start)+100*ms)
}

// "No such name" of the second server counts when the first has had its time: it may be
// the only one that knows the name.
func TestNoSuchNameOfTheSecond(t *testing.T) {
	no := &fake{do: func(_ int, _ dns.ResponseWriter, q *dns.Msg) *dns.Msg { return code(q, dns.RcodeNameError) }}
	r := lookup(t, keeper(t, nil, &fake{do: late(300*ms, "198.51.100.1")}, no), "intern.example", 0)
	good(t, r, "198.51.100.1")
	no = &fake{do: no.do}
	r = lookup(t, keeper(t, nil, &fake{do: silent}, no), "x.example", 0)
	var de *net.DNSError
	if !errors.As(r.err, &de) || !de.IsNotFound {
		t.Errorf("%v", r.err)
	}
	between(t, "the lookup with a dead first server", r.took, 450*ms, 700*ms)
	no = &fake{do: no.do}
	r = lookup(t, keeper(t, nil, &fake{do: func(_ int, _ dns.ResponseWriter, q *dns.Msg) *dns.Msg {
		time.Sleep(280 * ms)
		return code(q, dns.RcodeServerFailure)
	}}, no), "x.example", 0)
	if !errors.As(r.err, &de) || !de.IsNotFound {
		t.Errorf("%v", r.err)
	}
	between(t, "the lookup when the first server fails", r.took, 270*ms, 420*ms)
}

// A router that drops every AAAA question: the IPv4 address is there, and the lookup
// does not wait for Go's four times five seconds. An IPv6 test does wait.
func TestOneFamilyNeverAnswered(t *testing.T) {
	drop := func(typ uint16, a string) *fake {
		return &fake{do: func(_ int, _ dns.ResponseWriter, q *dns.Msg) *dns.Msg {
			if q.Question[0].Qtype == typ {
				return nil
			}
			return answer(q, a)
		}}
	}
	t.Run("AAAA", func(t *testing.T) {
		t.Parallel()
		k := keeper(t, nil, drop(dns.TypeAAAA, "198.51.100.1"))
		r := lookup(t, k, "x.example", 0)
		good(t, r, "198.51.100.1")
		between(t, "the lookup", r.took, 450*ms, 700*ms)
		if r.Clock != ClockUnsure || r.Waited != 0 { // it may be the name's own servers
			t.Errorf("%+v of %v", r.Timing, r.took)
		}
		k.check(t.Context(), nil)
		if d, _ := k.State(); d.Servers[0].State != proto.DNSStateOK {
			t.Errorf("%+v", d)
		}
	})
	t.Run("AAAA, by a server that is known to be silent", func(t *testing.T) {
		t.Parallel()
		k := keeper(t, nil, drop(dns.TypeAAAA, "198.51.100.1"))
		k.mu.Lock()
		k.sync()
		k.servers[0].silent = true
		k.mu.Unlock()
		if r := lookup(t, k, "x.example", 0); r.Clock != ClockAnswer || r.took-r.Waited > 100*ms {
			t.Errorf("%+v of %v", r.Timing, r.took)
		}
	})
	t.Run("AAAA answered with an error", func(t *testing.T) {
		t.Parallel()
		r := lookup(t, keeper(t, nil, &fake{do: func(_ int, _ dns.ResponseWriter, q *dns.Msg) *dns.Msg {
			if q.Question[0].Qtype == dns.TypeAAAA {
				time.Sleep(50 * ms)
				return code(q, dns.RcodeServerFailure)
			}
			return answer(q, "198.51.100.1")
		}}), "x.example", 0)
		good(t, r, "198.51.100.1")
		if r.Timing != (Timing{}) {
			t.Errorf("%+v of %v", r.Timing, r.took)
		}
	})
	t.Run("A, for an IPv6 test", func(t *testing.T) {
		t.Parallel()
		r := lookup(t, keeper(t, nil, drop(dns.TypeA, "2001:db8::1")), "x.example", 6)
		good(t, r, "2001:db8::1")
		between(t, "the lookup", r.took, 450*ms, 700*ms)
	})
	t.Run("AAAA, for an IPv6 test", func(t *testing.T) {
		t.Parallel()
		r := lookup(t, keeper(t, nil, drop(dns.TypeAAAA, "198.51.100.1")), "x.example", 6)
		if r.err == nil {
			t.Error("an IPv6 test without an IPv6 address")
		}
		between(t, "the lookup", r.took, 1900*ms, 2400*ms)
	})
}

// All are silent: the same error as Go's own, a timeout, and within the whole time.
func TestAllSilent(t *testing.T) {
	k := keeper(t, nil, &fake{do: silent}, &fake{do: silent}, &fake{do: silent})
	k.check(t.Context(), nil)
	for _, s := range k.Status() {
		if s.LeftOut || s.State != proto.DNSStateSilent {
			t.Errorf("%+v: none is left out when all are silent", s)
		}
	}
	r := lookup(t, k, "x.example", 0)
	var de *net.DNSError
	if !errors.As(r.err, &de) || !de.IsTimeout {
		t.Errorf("%v", r.err)
	}
	if strings.Contains(r.err.Error(), "192.0.2.") {
		t.Errorf("the error names a server of this node: %v", r.err)
	}
	between(t, "the lookup", r.took, 1900*ms, 2400*ms)
	if all, ask := k.ForTests(); len(all) != 3 || len(ask) != 3 {
		t.Errorf("a DNS test would ask %v of %v", ask, all)
	}
}

// Names of tests come from anybody. One whose own servers are silent, which the second
// server answers with an error, does not push the first server out.
func TestNamesCannotPushAServerOut(t *testing.T) {
	a := &fake{do: func(_ int, _ dns.ResponseWriter, q *dns.Msg) *dns.Msg {
		if strings.Contains(q.Question[0].Name, "bad") {
			return nil
		}
		return answer(q, "198.51.100.1")
	}}
	b := &fake{do: func(_ int, _ dns.ResponseWriter, q *dns.Msg) *dns.Msg {
		if strings.Contains(q.Question[0].Name, "bad") {
			return code(q, dns.RcodeServerFailure)
		}
		return answer(q, "198.51.100.2")
	}}
	k := keeper(t, nil, a, b)
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	go k.Run(ctx)
	var wg sync.WaitGroup
	for i := range 6 {
		wg.Go(func() { lookup(t, k, fmt.Sprintf("bad%d.example", i), 0) })
	}
	wg.Wait()
	time.Sleep(200 * ms)
	d, _ := k.State()
	if s := d.Servers[0]; len(k.out()) != 0 || s.State != proto.DNSStateOK || s.Lost != 0 {
		t.Fatalf("%+v", d)
	}
	good(t, lookup(t, k, "x.example", 0), "198.51.100.1")
}

// A server that comes back is used again, after two answers in a row.
func TestServerComesBack(t *testing.T) {
	for _, phone := range []bool{false, true} {
		t.Run(fmt.Sprint("no timer: ", phone), func(t *testing.T) {
			t.Parallel()
			var up atomic.Bool
			a := &fake{do: func(_ int, _ dns.ResponseWriter, q *dns.Msg) *dns.Msg {
				if !up.Load() {
					return nil
				}
				return answer(q, "198.51.100.1")
			}}
			k := keeper(t, func(o *Options) { o.NoTimer = phone }, a, &fake{do: says("198.51.100.2")})
			ctx, stop := context.WithCancel(t.Context())
			defer stop()
			go k.Run(ctx)
			until(t, "it is left out", func() bool { return len(k.out()) == 1 })
			if phone {
				n := a.n.Load()
				time.Sleep(4 * k.o.pace.outAgain)
				if a.n.Load() != n {
					t.Error("a phone is woken for a server that is left out")
				}
			}
			up.Store(true)
			until(t, "it is back", func() bool {
				if phone {
					lookup(t, k, "y.example", 0) // the phone is awake for it
				}
				return len(k.out()) == 0
			})
			good(t, lookup(t, k, "x.example", 0), "198.51.100.1")
		})
	}
}

func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(8 * time.Second); !ok(); time.Sleep(20 * ms) {
		if time.Now().After(end) {
			t.Fatalf("not so after 8 s: %s", what)
		}
	}
}

// A break of the line shorter than the check, and a server that always needs more than
// one round, leave nobody out.
func TestShortBreakAndSlowServer(t *testing.T) {
	var start atomic.Pointer[time.Time]
	a := &fake{do: func(_ int, _ dns.ResponseWriter, q *dns.Msg) *dns.Msg {
		if time.Since(*start.Load()) < 200*ms {
			return nil
		}
		return answer(q, "198.51.100.1")
	}}
	k := keeper(t, nil, a, &fake{do: late(300*ms, "198.51.100.2")})
	now := time.Now()
	start.Store(&now)
	k.check(t.Context(), nil)
	if out := k.out(); len(out) != 0 {
		t.Fatalf("%d left out", len(out))
	}
}

// What does not belong to the question neither wins nor ends the waiting.
func TestFalseAnswers(t *testing.T) {
	a := &fake{do: func(_ int, w dns.ResponseWriter, q *dns.Msg) *dns.Msg {
		id, name, no, typ := answer(q, "203.0.113.66"), answer(q, "203.0.113.66"), answer(q, "203.0.113.66"), answer(q, "203.0.113.66")
		id.Id++
		name.Question[0].Name = "other.example."
		no.Response = false
		typ.Question[0].Qtype = dns.TypeTXT
		for _, m := range []*dns.Msg{id, name, no, typ} {
			_ = w.WriteMsg(m)
		}
		_, _ = w.Write([]byte("rubbish"))
		time.Sleep(50 * ms)
		return answer(q, "198.51.100.1")
	}}
	r := lookup(t, keeper(t, nil, a), "x.example", 0)
	good(t, r, "198.51.100.1")
	if len(r.addrs) != 1 || r.Timing != (Timing{}) {
		t.Errorf("%+v", r)
	}
	between(t, "the lookup", r.took, 50*ms, 150*ms)
}

// An answer that is cut short is asked for over TCP at the server that sent it, not at
// the silent one Go would go to. Its time belongs to the lookup.
func TestCutAnswer(t *testing.T) {
	a := &fake{do: silent}
	b := &fake{do: func(_ int, w dns.ResponseWriter, q *dns.Msg) *dns.Msg {
		if w.RemoteAddr().Network() == "udp" {
			m := code(q, 0)
			m.Truncated = true
			return m
		}
		time.Sleep(60 * ms)
		return answer(q, "198.51.100.2")
	}}
	k := keeper(t, nil, a, b)
	k.mu.Lock()
	k.sync()
	k.servers[0].silent = true // known, but not left out yet
	k.mu.Unlock()
	r := lookup(t, k, "x.example", 0)
	good(t, r, "198.51.100.2")
	between(t, "the lookup", r.took, 260*ms, 450*ms)
	if r.Clock != ClockAnswer {
		t.Fatalf("%+v", r.Timing)
	}
	between(t, "the answer's own time", r.took-r.Waited, 60*ms, 120*ms)
	for _, s := range a.questions() {
		if strings.Contains(s, "tcp") {
			t.Error("the silent server was asked over TCP")
		}
	}
}

// Answers this package cannot read whole are for Go to judge: one that is cut in the middle
// of a record is asked for over TCP, one with an odd record at the end is good.
func TestOddAnswers(t *testing.T) {
	raw := func(w dns.ResponseWriter, m *dns.Msg, change func(b []byte) []byte) *dns.Msg {
		b, err := m.Pack()
		if err != nil {
			t.Error(err)
		}
		_, _ = w.Write(change(b))
		return nil
	}
	for name, do := range map[string]func(int, dns.ResponseWriter, *dns.Msg) *dns.Msg{
		"cut in a record": func(_ int, w dns.ResponseWriter, q *dns.Msg) *dns.Msg {
			m := answer(q, "198.51.100.1")
			if w.RemoteAddr().Network() == "tcp" || q.Question[0].Qtype != dns.TypeA {
				return m
			}
			m.Truncated = true
			return raw(w, m, func(b []byte) []byte { return b[:len(b)-3] })
		},
		"an odd record at the end": func(_ int, w dns.ResponseWriter, q *dns.Msg) *dns.Msg {
			return raw(w, answer(q, "198.51.100.1"), func(b []byte) []byte {
				b[11]++ // one more additional record: an A record of 3 bytes
				return append(b, 0, 0, 1, 0, 1, 0, 0, 0, 0, 0, 3, 1, 2, 3)
			})
		},
	} {
		t.Run(name, func(t *testing.T) {
			k := keeper(t, nil, &fake{do: do})
			r := lookup(t, k, "x.example", 0)
			good(t, r, "198.51.100.1")
			between(t, "the lookup", r.took, 0, 150*ms)
			k.check(t.Context(), nil)
			if d, _ := k.State(); d.Servers[0].State != proto.DNSStateOK {
				t.Errorf("%+v", d)
			}
		})
	}
}

// Go ends its exchange before the second asking ("options timeout:1") and goes on with its
// next server: that one is asked at once, and the record goes on.
func TestShortTimeout(t *testing.T) {
	k := keeper(t, nil, &fake{do: silent}, &fake{do: says("198.51.100.2")})
	q := new(dns.Msg)
	q.SetQuestion("x.example.", dns.TypeA)
	b, _ := q.Pack()
	l := newLook()
	l.begin(k, t.Context())
	start := time.Now()
	for i, at := range []string{"192.0.2.1:53", "192.0.2.2:53"} {
		c := k.dial(t.Context(), "udp", at, l)
		_ = c.SetDeadline(time.Now().Add(quick.rounds[1]))
		if _, err := c.Write(b); err != nil {
			t.Fatal(err)
		}
		n, err := c.Read(make([]byte, 1232))
		c.Close()
		if (err == nil) != (i == 1) || i == 1 && n == 0 {
			t.Fatalf("%s: %d bytes, %v", at, n, err)
		}
	}
	l.end(false)
	between(t, "both", time.Since(start), 200*ms, 300*ms)
	if got := l.Settle(); got.Clock != ClockUnsure || !l.again() {
		t.Errorf("%+v", got)
	}
}

// Two tests of one name at the same time: each has a record of its own.
func TestTwoLookupsOfOneName(t *testing.T) {
	f := &fake{do: func(n int, _ dns.ResponseWriter, q *dns.Msg) *dns.Msg {
		if n <= 4 {
			return nil
		}
		return answer(q, "198.51.100.1")
	}}
	k := keeper(t, nil, f)
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			r := lookup(t, k, "x.example", 0)
			good(t, r, "198.51.100.1")
			if r.Clock != ClockAnswer || r.took-r.Waited > 100*ms {
				t.Errorf("%+v of %v", r.Timing, r.took)
			}
		})
	}
	wg.Wait()
}

// After the last answer nothing stays open: no socket is read and no goroutine is left when
// the patience is over.
func TestNothingStaysOpen(t *testing.T) {
	k := keeper(t, nil, &fake{do: says("198.51.100.1")}, &fake{do: silent})
	lookup(t, k, "x.example", 0)
	until(t, "the first lookup is over", func() bool { return k.open.Load() == 0 })
	before := runtime.NumGoroutine()
	for range 50 {
		var wg sync.WaitGroup
		for range 20 {
			wg.Go(func() { lookup(t, k, "x.example", 0) })
		}
		wg.Wait()
	}
	end := time.Now()
	left := k.open.Load()
	until(t, "every socket is closed and every goroutine has ended", func() bool { return k.open.Load() == 0 && runtime.NumGoroutine() <= before })
	took := time.Since(end)
	if took > k.o.pace.patience+500*ms {
		t.Errorf("it took %v", took)
	}
	t.Logf("%d sockets still waited for a late answer at the end; the last one was closed after %v", left, took.Round(time.Millisecond))
}

// Names that need no server, and a cancelled lookup.
func TestNoServerNeeded(t *testing.T) {
	f := &fake{do: silent}
	k := keeper(t, nil, f)
	ctx, l := Watch(t.Context())
	if a, err := k.LookupNetIP(ctx, "ip", "localhost"); err != nil || len(a) == 0 || !a[0].IsLoopback() {
		t.Errorf("localhost: %v %v", a, err)
	}
	if l.Settle() != (Timing{}) || f.n.Load() != 0 {
		t.Errorf("%+v, %d questions", l.Settle(), f.n.Load())
	}
	ctx, stop := context.WithTimeout(t.Context(), 100*ms)
	defer stop()
	start := time.Now()
	if _, err := k.LookupNetIP(ctx, "ip", "x.example."); err == nil {
		t.Error("an address out of nothing")
	}
	between(t, "a lookup that is stopped", time.Since(start), 90*ms, 200*ms)
	until(t, "its sockets are closed", func() bool { return k.open.Load() == 0 })
}

func TestParse(t *testing.T) {
	for in, want := range map[string]string{
		"nameserver 192.0.2.1\nnameserver fe80::1%eth0\n":    "[192.0.2.1:53 [fe80::1%eth0]:53]",
		"# nameserver 192.0.2.1\noptions rotate timeout:1\n": "[127.0.0.1:53 [::1]:53]",
		"": "[127.0.0.1:53 [::1]:53]",
		"nameserver 192.0.2.1\nnameserver 192.0.2.2 # x\nnameserver nonsense\nnameserver 192.0.2.3\nnameserver 192.0.2.4": "[192.0.2.1:53 192.0.2.2:53 192.0.2.3:53]",
	} {
		if got := fmt.Sprint(parse([]byte(in))); got != want {
			t.Errorf("%q: %s, want %s", in, got, want)
		}
	}
	double := []netip.AddrPort{netip.MustParseAddrPort("192.0.2.1:53"), netip.MustParseAddrPort("192.0.2.1:53"), {}}
	if got := clean(double); len(got) != 1 {
		t.Errorf("%v", got)
	}
}

// A slow lookup asks for a check, but not without end.
func TestChecksAreLimited(t *testing.T) {
	k := keeper(t, nil, &fake{do: silent})
	n := 0
	for range 50 {
		k.wantCheck(false)
		select {
		case <-k.kick:
			n++
		default:
		}
	}
	if n != maxTokens {
		t.Errorf("%d checks, want %d", n, maxTokens)
	}
}

// Where the system looks names up, the Keeper only watches.
func TestSystem(t *testing.T) {
	d := 10 * ms
	k := keeper(t, func(o *Options) {
		o.System = func(context.Context, string, string) ([]netip.Addr, error) {
			time.Sleep(d)
			return []netip.Addr{netip.MustParseAddr("198.51.100.1")}, nil
		}
	}, &fake{do: silent}, &fake{do: says("198.51.100.2")})
	if r := lookup(t, k, "x.example", 0); r.Timing != (Timing{}) {
		t.Errorf("%+v", r.Timing)
	}
	d = 250 * ms
	if r := lookup(t, k, "x.example", 0); r.Timing != (Timing{Clock: ClockUnsure}) {
		t.Errorf("%+v", r.Timing)
	}
	k.check(t.Context(), nil)
	s, _ := k.State()
	if s.Servers[0].State != proto.DNSStateSilent || len(k.out()) != 0 {
		t.Errorf("%+v", s)
	}
}

// A server that answers with nothing but errors answers, for the center. Only the node's own
// status tells the difference.
func TestErrorsStayOnTheNode(t *testing.T) {
	k := keeper(t, nil, &fake{do: func(_ int, _ dns.ResponseWriter, q *dns.Msg) *dns.Msg { return code(q, dns.RcodeRefused) }})
	k.check(t.Context(), nil)
	d, known := k.State()
	if !known || d.Servers[0].State != proto.DNSStateOK || !d.WellFormed() || k.Status()[0].State != stateErrors {
		t.Errorf("told %+v, on the node %+v", d, k.Status())
	}
}

// The program's own lookups tell how the servers did (a phone's fallback hangs on it).
func TestHeard(t *testing.T) {
	var mu sync.Mutex
	got := map[string]bool{}
	k := keeper(t, func(o *Options) {
		o.Heard = func(s netip.AddrPort, ok bool) { mu.Lock(); got[s.String()] = ok; mu.Unlock() }
	}, &fake{do: silent}, &fake{do: says("198.51.100.2")})
	r := &net.Resolver{PreferGo: true, Dial: k.Dial}
	if a, err := r.LookupNetIP(t.Context(), "ip4", "x.example."); err != nil || len(a) != 1 {
		t.Fatalf("%v %v", a, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 1 || !got["192.0.2.2:53"] {
		t.Errorf("%v", got)
	}
}
