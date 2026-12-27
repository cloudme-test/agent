package netguard

import (
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"sync"
	"time"
)

// DefaultLocalTTL is how long the node's own networks are cached.
const DefaultLocalTTL = 30 * time.Second

// LocalNets describes the networks of the machine the agent runs on.
type LocalNets struct {
	// Prefixes: the directly connected network of every interface address,
	// plus the on-link IPv4 and IPv6 routes of the routing table.
	Prefixes []netip.Prefix
	Gateways []netip.Addr // next-hop routers from the routing table, IPv4 and IPv6
	// Addrs are the addresses of the interfaces themselves. They tell the
	// blocklist's entries for the node's own address from the center's policy
	// entries (OwnNetwork).
	Addrs []netip.Addr
	// NAT64 are network-specific NAT64 prefixes of the node's networks (RFC
	// 6052; v1.5: what Android names for a carrier's 464XLAT). An address in
	// one carries an IPv4 address, which gets every IPv4 check, as one in
	// 64:ff9b::/96 does (Embedded4). SystemLocalNets names none.
	NAT64 []netip.Prefix
}

// Options configures a Guard.
type Options struct {
	// BlockedCIDRs is the center blocklist (proto.NodeConfig.BlockedCIDRs):
	// CIDR prefixes or single addresses. The gateway also lists the node's
	// own public IPv4 address and its IPv6 /64 here. An IPv4-mapped entry
	// ("::ffff:1.2.3.0/120") means the IPv4 prefix it spells.
	BlockedCIDRs []string
	// Local is a shared cache of the node's networks. nil: a new cache over
	// LocalNets (nil means SystemLocalNets) with LocalTTL (0 means
	// DefaultLocalTTL).
	Local     *LocalCache
	LocalNets func() (LocalNets, error)
	LocalTTL  time.Duration
}

// Guard is the full node-side check: Static rules, the center blocklist, the
// node's own subnets and its gateways. It is safe for concurrent use.
type Guard struct {
	blocked []netip.Prefix
	local   *LocalCache
}

// New builds a Guard. An unparsable blocklist entry is an error: the caller
// must refuse tasks rather than run with a partial blocklist. New reads the
// node's networks once (if the cache is empty), so no later check has to
// wait for them.
func New(o Options) (*Guard, error) {
	g := &Guard{}
	for _, s := range o.BlockedCIDRs {
		s = strings.TrimSpace(s)
		p, err := parseBlockEntry(s)
		if err != nil {
			return nil, fmt.Errorf("netguard: blocklist entry %q: %w", s, err)
		}
		g.blocked = append(g.blocked, p)
	}
	g.local = o.Local
	if g.local == nil {
		g.local = NewLocalCache(o.LocalNets, o.LocalTTL)
	}
	g.local.Get() // an error is reported by every Check
	return g, nil
}

// parseBlockEntry parses one blocklist entry, a CIDR prefix or a single
// address, into a masked prefix. Checks see targets as plain IPv4 (IPv4-mapped
// IPv6 targets are blocked before the blocklist is consulted), so an entry
// written as a mapped address or prefix ("::ffff:1.2.3.4", "::ffff:1.2.3.0/120")
// is turned into the IPv4 entry it means. A mapped prefix shorter than /96 is
// not an IPv4 prefix and an error, like any unusable entry.
func parseBlockEntry(s string) (netip.Prefix, error) {
	var p netip.Prefix
	if strings.Contains(s, "/") {
		var err error
		if p, err = netip.ParsePrefix(s); err != nil {
			return netip.Prefix{}, err
		}
		if p.Addr().Is4In6() {
			if p.Bits() < 96 {
				return netip.Prefix{}, errors.New("IPv4-mapped prefix shorter than /96")
			}
			p = netip.PrefixFrom(p.Addr().Unmap(), p.Bits()-96)
		}
	} else {
		a, err := netip.ParseAddr(s)
		if err != nil {
			return netip.Prefix{}, err
		}
		a = a.Unmap()
		p = netip.PrefixFrom(a, a.BitLen())
	}
	return p.Masked(), nil
}

// Check returns a *BlockedError if a probe must not send packets to a. For a
// NAT64 or 6to4 address the embedded IPv4 address must pass the blocklist,
// subnet and gateway checks too; the error still names a. So must the IPv4
// address in an address of a network-specific NAT64 prefix of the node's
// networks (LocalNets.NAT64), and the fixed rules as well.
func (g *Guard) Check(a netip.Addr) error {
	if r := Static(a); r != "" {
		return &BlockedError{IP: a, Reason: r}
	}
	targets := []netip.Addr{a}
	if v4, _, ok := Embedded4(a); ok {
		targets = append(targets, v4)
	}
	for _, t := range targets {
		for _, p := range g.blocked {
			if p.Contains(t) {
				return &BlockedError{IP: a, Reason: ReasonBlocklist}
			}
		}
	}
	ln, err := g.local.Get()
	if err != nil {
		return &BlockedError{IP: a, Reason: ReasonLocalUnknown}
	}
	if v4, ok := localEmbedded4(ln, a); ok {
		if Static(v4) != "" {
			return &BlockedError{IP: a, Reason: ReasonNAT64}
		}
		for _, p := range g.blocked {
			if p.Contains(v4) {
				return &BlockedError{IP: a, Reason: ReasonBlocklist}
			}
		}
		targets = append(targets, v4)
	}
	for _, t := range targets {
		for _, p := range ln.Prefixes {
			if p.Contains(t) {
				return &BlockedError{IP: a, Reason: ReasonLocalSubnet}
			}
		}
		for _, gw := range ln.Gateways {
			if gw.WithZone("") == t {
				return &BlockedError{IP: a, Reason: ReasonGateway}
			}
		}
	}
	return nil
}

// ClassifyAnswer implements AnswerClassifier: the function of the same name,
// also for the IPv4 address that a carries in one of the node's own NAT64
// prefixes (LocalNets.NAT64).
func (g *Guard) ClassifyAnswer(a netip.Addr) AnswerClass {
	ln, _ := g.local.Get() // an error: no prefix, and Check refuses every address
	return classify(ln, a)
}

// OwnNetwork implements OwnNetworker: a (or the IPv4 address a NAT64 or 6to4
// address carries) is in a network directly connected to the node (which
// holds the node's own IPv6 /64) or is one of its gateways, and no policy
// entry of the center covers it: an address that must not be tested refuses
// the target on a node next to it as on any other. A network wider than a LAN
// or a routed block (minOnLinkBits4, minOnLinkBits) is a tunnel's catch-all and
// says nothing of an address; Check refuses what is in it all the same. False
// when the node's networks cannot be read.
func (g *Guard) OwnNetwork(a netip.Addr) bool {
	ln, err := g.local.Get()
	if err != nil {
		return false
	}
	a = a.Unmap()
	targets := []netip.Addr{a}
	if v4, _, ok := Embedded4(a); ok {
		targets = append(targets, v4)
	}
	if v4, ok := localEmbedded4(ln, a); ok {
		targets = append(targets, v4)
	}
	for _, t := range targets {
		for _, p := range g.blocked {
			if p.Contains(t) && !ownEntry(ln, p) {
				return false
			}
		}
	}
	for _, t := range targets {
		for _, p := range ln.Prefixes {
			if p.Contains(t) && p.Bits() >= minOnLink(p) {
				return true
			}
		}
		for _, gw := range ln.Gateways {
			if gw.WithZone("") == t {
				return true
			}
		}
	}
	return false
}

// ownEntry reports whether the blocklist entry p is the one the center or the
// gateway wrote for the node itself (Options.BlockedCIDRs): its IPv4 address,
// or the /64 of its IPv6 address, with an address of the node's in it. The list
// does not say which entries those are. A policy entry for exactly the node's
// own /64 reads the same and counts as the node's.
func ownEntry(ln LocalNets, p netip.Prefix) bool {
	bits := 64
	if p.Addr().Is4() {
		bits = 32
	}
	if p.Bits() != bits {
		return false
	}
	for _, a := range ln.Addrs {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// minOnLink is the length from which on a network of p's family counts as one
// the node is in.
func minOnLink(p netip.Prefix) int {
	if p.Addr().Is4() {
		return minOnLinkBits4
	}
	return minOnLinkBits
}

// LocalCache caches LocalNets. The first Get reads synchronously. Later,
// once the value is older than the TTL, Get starts one background refresh
// and returns the cached value at once, so a check made while a probe is
// timing a connection never waits for /proc or the interface list. A Mac sleeps
// and moves to other networks (movesAbout): there a value older than two TTLs by
// the wall clock, which goes on during a sleep, is read anew before Get returns.
// A node with work never gets there, its checks refresh the value. A refresh
// that fails or panics stores the error, and Get reports it until a later
// refresh succeeds: every Check then fails closed.
type LocalCache struct {
	fn  func() (LocalNets, error)
	ttl time.Duration
	now func() time.Time // tests replace it

	mu         sync.Mutex
	loaded     bool
	refreshing bool
	at         time.Time
	reads      uint64 // times Get has read them itself: a refresh from before that is too old
	val        LocalNets
	err        error
}

// NewLocalCache returns a cache over fn (nil: SystemLocalNets) with ttl (0:
// DefaultLocalTTL). Several Guards may share one cache.
func NewLocalCache(fn func() (LocalNets, error), ttl time.Duration) *LocalCache {
	if fn == nil {
		fn = SystemLocalNets
	}
	if ttl <= 0 {
		ttl = DefaultLocalTTL
	}
	return &LocalCache{fn: fn, ttl: ttl, now: time.Now}
}

// Get returns the cached networks (see LocalCache).
func (c *LocalCache) Get() (LocalNets, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case !c.loaded, movesAbout && c.now().Round(-1).Sub(c.at.Round(-1)) >= 2*c.ttl:
		c.val, c.err = safeLoad(c.fn)
		c.at, c.loaded = c.now(), true
		c.reads++
	case !c.refreshing && c.now().Sub(c.at) >= c.ttl:
		c.refreshing = true
		go c.refresh(c.reads)
	}
	return c.val, c.err
}

// refresh reads the networks. What it read is dropped when Get has read them
// meanwhile: a Mac may sleep between the two lines, and wake in another network.
func (c *LocalCache) refresh(reads uint64) {
	val, err := safeLoad(c.fn)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.refreshing = false
	if c.reads == reads {
		c.val, c.err, c.at = val, err, c.now()
	}
}

// safeLoad calls fn; a panic becomes an error (the refresh runs on its own
// goroutine, where a panic would kill the agent).
func safeLoad(fn func() (LocalNets, error)) (ln LocalNets, err error) {
	defer func() {
		if r := recover(); r != nil {
			ln, err = LocalNets{}, fmt.Errorf("netguard: reading local networks panicked: %v", r)
		}
	}()
	return fn()
}
