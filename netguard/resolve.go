package netguard

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"syscall"

	"go.cloud.me/test-agent/egress"
)

// Family selects the address family of a probe: 0 = any (IPv4 preferred), 4 or 6.
type Family int

// Resolver looks up host names. *net.Resolver implements it.
type Resolver interface {
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
}

// ResolveError reports a failed lookup or a name without an address of the
// wanted family. Probes map it to proto.CodeDNSFailed.
type ResolveError struct {
	Host string
	Err  error
}

func (e *ResolveError) Error() string { return "netguard: resolve " + e.Host + ": " + e.Err.Error() }
func (e *ResolveError) Unwrap() error { return e.Err }

// ErrNoAddress is the Err of a *ResolveError for a name that resolved, but to
// no address of the wanted family (an IPv6 test of a name without AAAA).
var ErrNoAddress = errors.New("no address of the requested family")

// Resolve turns host (a name, an IP literal, or an IP literal in brackets)
// into the one address the probe must connect to, and checks it with c.
//
//   - IP literals are checked as they are; IPv4-mapped IPv6 literals are
//     blocked, never unmapped.
//   - Legacy numeric IPv4 spellings ("2130706433", "0x7f.1", "0177.0.0.1")
//     are always refused with ReasonNumericHost: resolvers disagree on them.
//   - Names are looked up once with r, A and AAAA together. Every answer is
//     unmapped and checked; if any answer is blocked the whole target is
//     refused with that answer's BlockedError — a name that also points into a
//     private network is not measured at all. Otherwise the first address of
//     the family is returned (IPv4 first for Family 0).
//   - Except (since agent 1.3.1): a public answer the guard refuses only
//     because it lies in the node's own networks (OwnNetworker: an on-link
//     network, which holds the node's own IPv6 /64, or a gateway; not one the
//     center's policy entries cover) is left out,
//     and the target is measured on its other addresses; when none of the
//     family is left, the target is refused with the first such answer's
//     BlockedError. Leaving an address out before connecting exposes nothing
//     (no rebinding, no request into the network); the node's own network is
//     what the rule keeps it from probing, and leaving it out does that. A
//     resolver that runs a server in the node's hosting network (NextDNS
//     steers clients to the nearest) is then measured on its other address.
//     Private, reserved and fake answers, and public ones refused for another
//     reason (the center's policy entries), still refuse the whole target.
//
// The caller must connect to the returned address only, through Dialer(c),
// and must not resolve the name again.
//
// The whole-target rule is only as good as the resolver's answer:
// net.DefaultResolver (and any *net.Resolver with StrictErrors off) drops a
// failed AAAA or A query when the other one answers, so a name whose second
// family could not be looked up is checked on the family that was. Set
// StrictErrors on the resolver to refuse such names; the address returned is
// checked either way.
func Resolve(ctx context.Context, c Checker, r Resolver, host string, fam Family) (netip.Addr, error) {
	h := strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	if h == "" {
		return netip.Addr{}, &BlockedError{Host: host, Reason: ReasonInvalid}
	}
	if a, err := netip.ParseAddr(h); err == nil {
		if a.Zone() != "" {
			return netip.Addr{}, &BlockedError{Host: host, IP: a, Reason: ReasonZone}
		}
		if err := c.Check(a); err != nil {
			return netip.Addr{}, withHost(err, host)
		}
		if !familyOK(a, fam) {
			return netip.Addr{}, &ResolveError{Host: host, Err: fmt.Errorf("address is not IPv%d", fam)}
		}
		return a, nil
	}
	if a, ok := ParseNumericIPv4(h); ok {
		return netip.Addr{}, &BlockedError{Host: host, IP: a, Reason: ReasonNumericHost}
	}
	answers, err := r.LookupNetIP(context.WithValue(ctx, familyKey{}, fam), "ip", h)
	if err != nil {
		return netip.Addr{}, &ResolveError{Host: host, Err: err}
	}
	checked := make([]netip.Addr, 0, len(answers))
	var own []netip.Addr // answers left out: the node's own networks
	var ownErr error     // the first one's refusal
	for _, a := range answers {
		a = a.Unmap()
		if err := c.Check(a); err != nil {
			if ownNetwork(c, a) {
				if ownErr == nil {
					ownErr = withHost(err, host)
				}
				own = append(own, a)
				continue
			}
			return netip.Addr{}, withHost(err, host)
		}
		checked = append(checked, a)
	}
	for _, want := range familyOrder(fam) {
		for _, a := range checked {
			if addrFamily(a) == want {
				return a, nil
			}
		}
	}
	for _, want := range familyOrder(fam) {
		for _, a := range own {
			if addrFamily(a) == want {
				return netip.Addr{}, ownErr // the family's only addresses are the node's own network
			}
		}
	}
	return netip.Addr{}, &ResolveError{Host: host, Err: ErrNoAddress}
}

type familyKey struct{}

// WantedFamily is the family Resolve looks for, for a Resolver that may stop
// asking for the other one's addresses when they do not come; 0 outside Resolve.
func WantedFamily(ctx context.Context) Family {
	fam, _ := ctx.Value(familyKey{}).(Family)
	return fam
}

// OwnNetworker is a Checker that knows the node's own networks (Guard).
// Resolve leaves out an answer it refused that lies in them (v1.3.1).
type OwnNetworker interface {
	OwnNetwork(a netip.Addr) bool
}

// ownNetwork reports whether c refused a only because a is in the node's own
// networks: a is an address the fixed rules allow (not private, reserved or
// fake; AnswerClassOf), and c says it lies in the node's own networks.
func ownNetwork(c Checker, a netip.Addr) bool {
	o, ok := c.(OwnNetworker)
	return ok && AnswerClassOf(c, a) == AnswerGlobal && o.OwnNetwork(a)
}

// AnswerClassifier is a Checker that knows more of an answer than the address
// alone tells: the node's own NAT64 prefixes (Guard).
type AnswerClassifier interface {
	ClassifyAnswer(a netip.Addr) AnswerClass
}

// AnswerClassOf is c's ClassifyAnswer, or the plain one when c has none.
func AnswerClassOf(c Checker, a netip.Addr) AnswerClass {
	if k, ok := c.(AnswerClassifier); ok {
		return k.ClassifyAnswer(a)
	}
	return ClassifyAnswer(a)
}

// localSuffixes are name suffixes that only a local network answers: RFC 6761
// (localhost, invalid), RFC 6762 (local), RFC 8375 (home.arpa), the private-use
// TLD internal, the names ICANN will not delegate because of their collisions
// (home, corp, mail), and common router and company conventions (lan,
// localdomain, intranet, private). fritz.box is a deliberate choice: it is a
// real, registered name under the .box TLD, but every AVM FRITZ!Box answers it
// (and names under it) for its own LAN, so on a node it almost always means
// the hoster's router; refusing the one public site is the price. proto's DNS
// name check uses the same list (HasLocalSuffix).
var localSuffixes = []string{"localhost", "invalid", "local", "home.arpa", "internal", "home", "corp", "mail",
	"lan", "localdomain", "intranet", "private", "fritz.box"}

// HasLocalSuffix reports whether name equals or ends with a local-use suffix
// (localSuffixes). Case and one trailing dot are ignored.
func HasLocalSuffix(name string) bool {
	d := strings.ToLower(strings.TrimSuffix(name, "."))
	for _, suf := range localSuffixes {
		if d == suf || strings.HasSuffix(d, "."+suf) {
			return true
		}
	}
	return false
}

// LocalName reports whether name (without brackets, not an IP literal) is one
// that only the node's own network can answer: a single label ("nas"), or a
// name with a local-use suffix (HasLocalSuffix: "router.lan", "x.home.arpa").
// The root and the empty name are not names of anything.
func LocalName(name string) bool {
	d := strings.TrimSuffix(name, ".")
	if d == "" {
		return false
	}
	return !strings.Contains(d, ".") || HasLocalSuffix(d)
}

// fakeIPRanges hold the synthetic answers of resolvers that stand in front
// of a proxy or a translator: 198.18.0.0/15, the benchmarking range that
// fake-IP DNS (Clash, OpenClash) answers from, and 64:ff9b:1::/48, the
// local-use NAT64 prefix of RFC 8215. The well-known NAT64 prefix
// 64:ff9b::/96 is not among them: it carries a real IPv4 address (Embedded4).
var fakeIPRanges = []netip.Prefix{netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("64:ff9b:1::/48")}

// FakeIP reports whether a resolver's answer a is a synthetic address of a
// fake-IP resolver or a local NAT64 (fakeIPRanges). Such an answer says
// nothing about the name; the guard refuses it like any reserved address.
func FakeIP(a netip.Addr) bool {
	a = a.Unmap()
	for _, p := range fakeIPRanges {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// AnswerClass says what kind of address a resolver gave for a name, as far as
// the address alone tells (ClassifyAnswer).
type AnswerClass uint8

const (
	// AnswerGlobal: an address the fixed rules allow. Whether a probe may
	// connect to it still depends on the node (the blocklist, its own
	// networks): Guard.Check decides that.
	AnswerGlobal AnswerClass = iota
	// AnswerNotGlobal: an address no public server has, which the fixed
	// rules refuse (Static): private, loopback, unspecified, link-local,
	// CGNAT, ULA, multicast, reserved, a cloud metadata endpoint, or a
	// NAT64/6to4 address carrying one of those.
	AnswerNotGlobal
	// AnswerFakeIP: a synthetic answer of a fake-IP resolver or a local
	// NAT64 (FakeIP), or a NAT64/6to4 address carrying one, which says
	// nothing about the name.
	AnswerFakeIP
)

// ClassifyAnswer classifies one address of a resolver's answer (the encrypted
// DNS probes tell a lookup of the resolver's own name that was answered with
// an address no public server has, a sign of DNS poisoning, from the normal
// answer of a proxy's fake-IP DNS).
func ClassifyAnswer(a netip.Addr) AnswerClass { return classify(LocalNets{}, a) }

// classify is ClassifyAnswer on a node with the networks ln: an address that
// carries an IPv4 address (Embedded4, or one of ln.NAT64) is what that one is.
// To the resolver of a phone behind a carrier's NAT64 a private IPv4 address
// looks like any public IPv6 address.
func classify(ln LocalNets, a netip.Addr) AnswerClass {
	a = a.Unmap()
	v4, _, ok := Embedded4(a)
	if !ok {
		v4, ok = localEmbedded4(ln, a)
	}
	switch {
	case FakeIP(a), ok && FakeIP(v4):
		return AnswerFakeIP
	case Static(a) != "", ok && Static(v4) != "":
		return AnswerNotGlobal
	}
	return AnswerGlobal
}

// PublicNames wraps r for probe targets. A local name (LocalName) is refused
// with a *BlockedError (ReasonLocalName) before r is asked, whatever r would
// answer: whether such a name resolves into the hoster's LAN (blocked) or not
// at all (dns_failed) would otherwise tell a test which names exist there.
// Every other name is looked up rooted ("example.com."), so the search
// domains of resolv.conf (OpenWrt's "lan", a company domain, cluster.local
// with ndots:5) are never appended to it. Resolve gives the refusal back
// inside its *ResolveError; IsBlocked finds it there.
func PublicNames(r Resolver) Resolver { return publicNames{r} }

type publicNames struct{ r Resolver }

func (p publicNames) LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error) {
	if strings.TrimSuffix(host, ".") == "" { // the root or nothing: no target (LocalName says neither is local)
		return nil, &BlockedError{Host: host, Reason: ReasonInvalid}
	}
	if LocalName(host) {
		return nil, &BlockedError{Host: host, Reason: ReasonLocalName}
	}
	if !strings.HasSuffix(host, ".") {
		host += "."
	}
	return p.r.LookupNetIP(ctx, network, host)
}

// addrFamily is 4 for plain IPv4 and 6 for everything else.
func addrFamily(a netip.Addr) Family {
	if a.Is4() {
		return 4
	}
	return 6
}

func familyOK(a netip.Addr, fam Family) bool { return fam == 0 || addrFamily(a) == fam }

func familyOrder(fam Family) []Family {
	if fam == 0 {
		return []Family{4, 6}
	}
	return []Family{fam}
}

func withHost(err error, host string) error {
	var b *BlockedError
	if errors.As(err, &b) && b.Host == "" {
		c := *b
		c.Host = host
		return &c
	}
	return err
}

// Control returns a net.Dialer Control function that refuses every connection
// to an address c blocks, and to port 0. The kernel connects to exactly the
// address passed here, so this is the final check for TCP and UDP sockets.
func Control(c Checker) func(network, address string, rc syscall.RawConn) error {
	return func(network, address string, _ syscall.RawConn) error {
		ap, err := netip.ParseAddrPort(address)
		if err != nil || ap.Port() == 0 {
			return &BlockedError{Host: address, Reason: ReasonInvalid}
		}
		return c.Check(ap.Addr())
	}
}

// Dialer returns a net.Dialer whose every connection is checked by c.
//
// Every address it connects to is checked, but dialing a host NAME through it
// is not all-or-nothing: the dialer resolves the name itself and, after
// Control refuses one address, goes on to the next one, so a name with one
// blocked and one public answer connects to the public one, where Resolve
// refuses the whole target. Callers must Resolve the name first and dial the
// returned address, as every probe does; code that dials a name directly (such
// as the agent's self-upgrade download) must do the same.
func Dialer(c Checker) *net.Dialer {
	return egress.Dialer(Control(c))
}

// SystemResolverDialer returns the dialer for a DNS task without a resolver:
// it talks to the node's own system resolver ap, which the hoster configured
// and the task cannot choose, and which is usually local (127.0.0.53, the
// home router), so the guard would refuse it. Exactly ap — the same address
// and the same port, over UDP or TCP — skips the guard; every other
// connection gets the full check of c. This is the only exception to the guard
// in the agent.
func SystemResolverDialer(c Checker, ap netip.AddrPort) *net.Dialer {
	check := Control(c)
	return egress.Dialer(func(network, address string, rc syscall.RawConn) error {
		if got, err := netip.ParseAddrPort(address); err == nil && got == ap {
			switch network {
			case "udp", "udp4", "udp6", "tcp", "tcp4", "tcp6":
				return nil
			}
		}
		return check(network, address, rc)
	})
}
