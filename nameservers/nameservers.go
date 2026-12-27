// Package nameservers asks the node's own name servers, so that one that does
// not answer costs a test about a second once, and nothing after that.
//
// Go's resolver waits five seconds for each server, one after the other, and
// remembers nothing. It keeps its part here: it reads /etc/hosts and
// /etc/resolv.conf, writes the questions and reads the answers. Only its
// connections are this package's (Keeper.Dial), and one of them is a question to
// several servers:
//
//   - The first server is asked. Without an answer it is asked again after 1 s, and
//     the second one with it, and all of them after 1.5, 2, 3 and 4 s. The first
//     usable answer counts; an error (SERVFAIL, REFUSED) moves on at once.
//   - A server that does not answer is left out while another one does. Only
//     questions of the Keeper's own decide that (check.go): the names of tests come
//     from anybody, and a name whose own servers are silent would make a good server
//     look dead.
//   - Otherwise the order is the owner's, and no server is ever added.
//
// A Look records one lookup of a test: how long the answer took that counted, and
// how long the node had waited for its own servers before.
package nameservers

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/netip"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.cloud.me/test-agent/egress"
)

const (
	// maxServers is how many servers of /etc/resolv.conf are used, as Go's resolver and
	// the C libraries do.
	maxServers = 3
	// maxListed is how many of any list are: a mobile network often names two of each
	// family.
	maxListed = 4
)

// Options configures a Keeper. Lookups is all that must be given.
type Options struct {
	// Lookups returns the servers names are looked up with, in the owner's order.
	// It is asked for every question and must be quick.
	Lookups func() []netip.AddrPort
	// Tests returns the servers of a DNS test that names none, where they are
	// others: a router's behind its own forwarder. nil: the same as Lookups.
	Tests func() []netip.AddrPort
	// System looks names up where the operating system does it (macOS). The Keeper
	// then only watches its servers and leaves none out.
	System func(ctx context.Context, network, host string) ([]netip.Addr, error)
	// Name is asked for in the checks: a name the node looks up anyway. "": the
	// name servers of the root.
	Name string
	// NoTimer keeps the checks to the start, a change of the servers and slow
	// lookups: nothing wakes a phone.
	NoTimer bool
	// Heard is told how a server did in a lookup of the program's own (Dial without
	// a Look). It must not block.
	Heard func(server netip.AddrPort, ok bool)
	// TimedOut is told of a test's lookup that nobody answered: a phone may be on
	// another network. It must not block.
	TimedOut func()
	Log      *slog.Logger
	// Dial opens the connections; nil: package egress. Only tests set it.
	Dial func(ctx context.Context, network, address string) (net.Conn, error)

	pace pace
}

// pace holds the times; tests shorten them.
type pace struct {
	rounds   []time.Duration // when a question is asked again
	patience time.Duration   // after that an asking is lost
	whole    time.Duration   // for one question of a lookup, whatever Go repeats
	spare    time.Duration   // for a question whose answer is not needed any more
	behind   time.Duration   // and how long it has at least after the other one's answer
	hold     time.Duration   // how long "no such name" of a later server waits for the first
	grace    time.Duration   // two answers of one server that far apart came together
	connect  time.Duration   // for a TCP connection
	routine  time.Duration   // between two checks
	outAgain time.Duration   // between two questions to a server that is left out
	refill   time.Duration   // for one more check after a slow lookup
}

var normal = pace{
	rounds:   []time.Duration{0, time.Second, 1500 * time.Millisecond, 2 * time.Second, 3 * time.Second, 4 * time.Second},
	patience: 5 * time.Second,
	whole:    10 * time.Second,
	spare:    2500 * time.Millisecond,
	behind:   500 * time.Millisecond,
	hold:     2500 * time.Millisecond,
	grace:    50 * time.Millisecond,
	connect:  1500 * time.Millisecond,
	routine:  10 * time.Minute,
	outAgain: time.Minute,
	refill:   5 * time.Minute,
}

// Keeper asks the servers and keeps what it learns about them. It is safe for
// concurrent use.
type Keeper struct {
	o    Options
	open atomic.Int32 // sockets that wait for a late answer (maxLate)
	kick chan struct{}
	back chan struct{} // ask those that are left out

	mu        sync.Mutex
	servers   []*server // of the lists, Lookups' first
	lookups   int       // how many of them are Lookups'
	truncated map[string]cut
	tokens    float64 // checks that slow lookups may still ask for
	tokensAt  time.Time
	checked   bool // a check has been made
}

type cut struct {
	server netip.AddrPort
	at     time.Time
}

// maxTokens is how many checks slow lookups can cause in quick succession.
const maxTokens = 4

// New returns a Keeper. Run makes its checks.
func New(o Options) *Keeper {
	if o.Tests == nil {
		o.Tests = o.Lookups
	}
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	if o.Dial == nil {
		o.Dial = func(ctx context.Context, network, address string) (net.Conn, error) {
			return egress.Dialer(nil).DialContext(ctx, network, address)
		}
	}
	if o.pace.rounds == nil {
		o.pace = normal
	}
	if o.Name != "" && !strings.HasSuffix(o.Name, ".") {
		o.Name += "."
	}
	return &Keeper{o: o, kick: make(chan struct{}, 1), back: make(chan struct{}, 1), truncated: map[string]cut{}, tokens: maxTokens, tokensAt: time.Now()}
}

// sync takes over the lists as they are now and reports whether a server is new.
// k.mu is held.
func (k *Keeper) sync() (added bool) {
	lookups, tests := clean(k.o.Lookups()), clean(k.o.Tests())
	want := slices.Clone(lookups)
	for _, a := range tests {
		if !slices.Contains(want, a) {
			want = append(want, a)
		}
	}
	if len(lookups) == k.lookups && slices.EqualFunc(want, k.servers, func(a netip.AddrPort, s *server) bool { return a == s.addr }) {
		return false
	}
	old := k.servers
	k.servers, k.lookups = nil, len(lookups)
	for _, a := range want {
		if i := slices.IndexFunc(old, func(s *server) bool { return s.addr == a }); i >= 0 {
			k.servers = append(k.servers, old[i])
			continue
		}
		k.servers, added = append(k.servers, &server{addr: a, state: stateOK, since: time.Now()}), true
	}
	k.judge()
	return added
}

// clean is a list without doubles, cut to maxListed.
func clean(list []netip.AddrPort) (out []netip.AddrPort) {
	for _, a := range list {
		if a.IsValid() && !slices.Contains(out, a) && len(out) < maxListed {
			out = append(out, a)
		}
	}
	return out
}

// plan returns the servers for a question Go means for address, and how many of
// them, the first ones, are not left out. Go goes through its list, so its choice
// says where to begin; an address that is in no list stands for the first server,
// or for the second when it is the second of Go's own two for a missing file.
func (k *Keeper) plan(address string) (list []*server, live int) {
	k.mu.Lock()
	added := k.sync()
	all := k.servers[:k.lookups]
	from := slices.IndexFunc(all, func(s *server) bool { return s.addr.String() == address })
	if from < 0 {
		from = 0
		if address == "[::1]:53" && len(all) > 1 {
			from = 1
		}
	}
	var out []*server
	for i := range all {
		s := all[(from+i)%len(all)]
		if s.leftOut {
			out = append(out, s)
			if k.o.NoTimer && time.Since(s.asked) >= k.o.pace.outAgain {
				s.asked = time.Now() // the phone is awake now
				select {
				case k.back <- struct{}{}:
				default:
				}
			}
		} else {
			list = append(list, s)
		}
	}
	k.mu.Unlock()
	if added {
		k.wantCheck(false)
	}
	return append(list, out...), len(list)
}

// ForTests returns the servers of a DNS test that names none, and those of them to
// ask: the ones that answer, or all when none is known to.
func (k *Keeper) ForTests() (all, ask []netip.AddrPort) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.sync()
	all = clean(k.o.Tests())
	ask = slices.DeleteFunc(slices.Clone(all), func(a netip.AddrPort) bool {
		s := k.find(a)
		return s != nil && s.silent
	})
	if len(ask) == 0 {
		return all, all
	}
	return all, ask
}

func (k *Keeper) find(a netip.AddrPort) *server {
	if i := slices.IndexFunc(k.servers, func(s *server) bool { return s.addr == a }); i >= 0 {
		return k.servers[i]
	}
	return nil
}

// LookupNetIP looks host up for a test (netguard.Resolver). Each lookup has a
// resolver of its own: Go joins equal lookups of one resolver, and the second test
// would then get no record of its own (Watch).
func (k *Keeper) LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error) {
	l, ok := ctx.Value(lookKey{}).(*Look)
	if !ok {
		l = newLook()
	}
	l.begin(k, ctx)
	var addrs []netip.Addr
	var err error
	if k.o.System != nil {
		addrs, err = k.o.System(ctx, network, host)
		l.end(true)
	} else {
		r := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
			return k.dial(ctx, network, address, l), nil
		}}
		addrs, err = r.LookupNetIP(ctx, network, host)
		l.end(false)
	}
	if l.again() {
		k.wantCheck(false)
		time.AfterFunc(k.o.pace.patience, func() { k.noteLost(l.losses()) })
	}
	var de *net.DNSError
	if k.o.TimedOut != nil && errors.As(err, &de) && de.IsTimeout && ctx.Err() == nil {
		k.o.TimedOut()
	}
	return addrs, err
}

// Dial is the Dial of a net.Resolver for the program's own lookups.
func (k *Keeper) Dial(ctx context.Context, network, address string) (net.Conn, error) {
	return k.dial(ctx, network, address, nil), nil
}

func (k *Keeper) dial(ctx context.Context, network, address string, l *Look) net.Conn {
	own := l == nil
	if own {
		l = newLook()
		l.begin(k, ctx)
	}
	if strings.HasPrefix(network, "tcp") {
		return newStream(ctx, k, network, address, l)
	}
	return newQuestion(ctx, k, network, address, l, own)
}

// noteCut remembers which server cut its answer short: Go asks again over TCP, and
// names the server it chose, not the one that answered.
func (k *Keeper) noteCut(key string, s netip.AddrPort) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if len(k.truncated) >= 64 {
		clear(k.truncated)
	}
	k.truncated[key] = cut{s, time.Now()}
}

func (k *Keeper) cutBy(key string) (netip.AddrPort, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	c, ok := k.truncated[key]
	return c.server, ok && time.Since(c.at) < k.o.pace.whole
}

// newID is the number of a question.
func newID() uint16 { return uint16(rand.Uint32()) }

// FromFile returns a function for Options.Lookups that reads the servers as Go's
// resolver does: the first three of the file, and this computer itself when the
// file names none or is missing.
func FromFile(path string) func() []netip.AddrPort {
	return Seldom(func() []netip.AddrPort {
		b, _ := os.ReadFile(path)
		return parse(b)
	})
}

// Seldom returns a function that asks read at most every 5 seconds, as often as Go's
// resolver looks at its file.
func Seldom(read func() []netip.AddrPort) func() []netip.AddrPort {
	var mu sync.Mutex
	var at time.Time
	var list []netip.AddrPort
	return func() []netip.AddrPort {
		mu.Lock()
		defer mu.Unlock()
		if at.IsZero() || time.Since(at) >= 5*time.Second {
			list, at = read(), time.Now()
		}
		return list
	}
}

func parse(b []byte) (out []netip.AddrPort) {
	for sc := bufio.NewScanner(bytes.NewReader(b)); sc.Scan(); {
		f := strings.Fields(sc.Text())
		if len(f) < 2 || f[0] != "nameserver" || len(out) == maxServers {
			continue
		}
		if a, err := netip.ParseAddr(f[1]); err == nil {
			out = append(out, netip.AddrPortFrom(a, 53))
		}
	}
	if len(out) == 0 {
		out = []netip.AddrPort{netip.MustParseAddrPort("127.0.0.1:53"), netip.MustParseAddrPort("[::1]:53")}
	}
	return out
}

// forwards reports whether the server at a most likely passes questions on, as a
// router or a program on the same computer does. Such a one (dnsmasq) takes a
// second question from another port for another client's, and only the same one
// again makes it ask its own servers again.
func forwards(a netip.Addr) bool { return netOf(a) != netPublic }

const (
	netLoopback = "loopback"
	netPrivate  = "private"
	netPublic   = "public"
)

var shared = netip.MustParsePrefix("100.64.0.0/10")

func netOf(a netip.Addr) string {
	a = a.Unmap().WithZone("")
	switch {
	case a.IsLoopback():
		return netLoopback
	case a.IsPrivate(), a.IsLinkLocalUnicast(), shared.Contains(a):
		return netPrivate
	}
	return netPublic
}
