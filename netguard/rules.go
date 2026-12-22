// Package netguard is the node-side target check, the last line of defence
// against probes aimed at private networks, the hoster's LAN or cloud metadata
// services.
//
// Every probe follows the same rule: resolve the name once (Resolve), check
// every address of the answer (Checker.Check), then connect to exactly the
// chosen address through a net.Dialer whose Control hook checks again
// (Control / Dialer). Nothing re-resolves between the check and the
// connection, so DNS rebinding cannot swap in another address. HTTP
// redirects repeat the whole sequence per hop.
package netguard

import (
	"errors"
	"net/netip"
	"strconv"
	"strings"
)

// Reason says why an address is blocked.
type Reason string

const (
	ReasonInvalid      Reason = "invalid"
	ReasonZone         Reason = "zone"
	ReasonUnspecified  Reason = "unspecified"
	ReasonLoopback     Reason = "loopback"
	ReasonPrivate      Reason = "private"
	ReasonCGNAT        Reason = "cgnat"
	ReasonLinkLocal    Reason = "link_local"
	ReasonMulticast    Reason = "multicast"
	ReasonReserved     Reason = "reserved"
	ReasonULA          Reason = "ula"
	ReasonIPv4Mapped   Reason = "ipv4_mapped"
	ReasonNAT64        Reason = "nat64_embedded"
	Reason6to4         Reason = "6to4_embedded"
	ReasonMetadata     Reason = "metadata"
	ReasonNumericHost  Reason = "numeric_host"
	ReasonBlocklist    Reason = "blocklist"
	ReasonLocalSubnet  Reason = "local_subnet"
	ReasonGateway      Reason = "default_gateway"
	ReasonLocalUnknown Reason = "local_nets_unavailable"
	// ReasonLocalName: a host name that only a local network can answer (a
	// single label, or a local-use suffix such as .lan), see PublicNames.
	ReasonLocalName Reason = "local_name"
	// ReasonUnchecked: a socket tried to send to an address other than the
	// one that was checked (the pinned HTTP/3 packet conn).
	ReasonUnchecked Reason = "unchecked_address"
)

// BlockedError is returned for every refused target. Probes map it to
// proto.CodeBlockedByPolicy.
type BlockedError struct {
	Host   string     // the name or literal that was asked for, if any
	IP     netip.Addr // the address that was refused, if known
	Reason Reason
}

func (e *BlockedError) Error() string {
	s := "netguard: blocked"
	if e.IP.IsValid() {
		s += " " + e.IP.String()
	}
	if e.Host != "" && (!e.IP.IsValid() || e.Host != e.IP.String()) {
		s += " (" + strconv.Quote(e.Host) + ")"
	}
	return s + ": " + string(e.Reason)
}

// IsBlocked reports whether err (or an error it wraps) is a *BlockedError.
func IsBlocked(err error) bool {
	var b *BlockedError
	return errors.As(err, &b)
}

// Checker decides whether a probe may send packets to an address.
type Checker interface {
	Check(ip netip.Addr) error
}

type rule struct {
	p netip.Prefix
	r Reason
}

func rules(r Reason, cidrs ...string) []rule {
	out := make([]rule, len(cidrs))
	for i, c := range cidrs {
		out[i] = rule{netip.MustParsePrefix(c), r}
	}
	return out
}

func concat(lists ...[]rule) []rule {
	var out []rule
	for _, l := range lists {
		out = append(out, l...)
	}
	return out
}

// metadataAddrs are cloud instance-metadata and platform endpoints. Most sit in
// ranges that are blocked anyway; listing them gives the precise reason, and
// 168.63.129.16 (Azure WireServer) is a public address that must be listed.
var metadataAddrs = []netip.Addr{
	netip.MustParseAddr("169.254.169.254"), // AWS, GCP, Azure, DigitalOcean, Oracle, OpenStack, Hetzner, Linode
	netip.MustParseAddr("169.254.169.253"), // AWS VPC DNS
	netip.MustParseAddr("169.254.170.2"),   // AWS ECS task metadata
	netip.MustParseAddr("169.254.0.23"),    // Tencent Cloud
	netip.MustParseAddr("100.100.100.200"), // Alibaba Cloud
	netip.MustParseAddr("168.63.129.16"),   // Azure WireServer
	netip.MustParseAddr("192.0.0.192"),     // Oracle Cloud (legacy)
	netip.MustParseAddr("fd00:ec2::254"),   // AWS IMDS over IPv6
	netip.MustParseAddr("fd20:ce::254"),    // GCP metadata over IPv6
}

// v4Rules lists the IPv4 special-purpose ranges (IANA registry) a probe may never reach.
var v4Rules = concat(
	rules(ReasonUnspecified, "0.0.0.0/8"),
	rules(ReasonPrivate, "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16"),
	rules(ReasonCGNAT, "100.64.0.0/10"),
	rules(ReasonLoopback, "127.0.0.0/8"),
	rules(ReasonLinkLocal, "169.254.0.0/16"),
	rules(ReasonMulticast, "224.0.0.0/4"),
	// IETF protocol assignments, TEST-NET-1/2/3, 6to4 relay anycast,
	// benchmarking, and 240/4 (which contains the limited broadcast address).
	rules(ReasonReserved, "192.0.0.0/24", "192.0.2.0/24", "198.51.100.0/24", "203.0.113.0/24",
		"192.88.99.0/24", "198.18.0.0/15", "240.0.0.0/4"),
)

var (
	v6Global  = netip.MustParsePrefix("2000::/3")
	nat64WKP  = netip.MustParsePrefix("64:ff9b::/96")
	sixToFour = netip.MustParsePrefix("2002::/16")
)

// v6OutsideGlobal classifies addresses outside 2000::/3; anything there that
// no rule names is reserved.
var v6OutsideGlobal = concat(
	rules(ReasonULA, "fc00::/7"),
	rules(ReasonLinkLocal, "fe80::/10"),
	rules(ReasonMulticast, "ff00::/8"),
)

// v6InsideGlobal are the blocked ranges inside 2000::/3: Teredo, benchmarking,
// ORCHID v1/v2 and both documentation prefixes.
var v6InsideGlobal = rules(ReasonReserved,
	"2001::/32", "2001:2::/48", "2001:10::/28", "2001:20::/28", "2001:db8::/32", "3fff::/20")

// Static returns why a is blocked by the fixed rules (special-purpose ranges,
// IPv4-mapped IPv6, NAT64/6to4 addresses that embed a blocked IPv4 address,
// cloud metadata endpoints), or "" if the fixed rules allow it. It does not
// look at the center blocklist or the node's own networks (Guard.Check also
// applies those to the IPv4 address inside NAT64/6to4). The center's target
// policy can reuse it.
func Static(a netip.Addr) Reason {
	if !a.IsValid() {
		return ReasonInvalid
	}
	if a.Zone() != "" {
		return ReasonZone
	}
	for _, m := range metadataAddrs {
		if a == m {
			return ReasonMetadata
		}
	}
	if a.Is4() {
		for _, r := range v4Rules {
			if r.p.Contains(a) {
				return r.r
			}
		}
		return ""
	}
	if a.Is4In6() {
		return ReasonIPv4Mapped
	}
	if a.IsUnspecified() {
		return ReasonUnspecified
	}
	if a.IsLoopback() {
		return ReasonLoopback
	}
	if v4, r, ok := Embedded4(a); ok {
		if Static(v4) != "" {
			return r
		}
		return ""
	}
	if !v6Global.Contains(a) {
		for _, r := range v6OutsideGlobal {
			if r.p.Contains(a) {
				return r.r
			}
		}
		return ReasonReserved
	}
	for _, r := range v6InsideGlobal {
		if r.p.Contains(a) {
			return r.r
		}
	}
	return ""
}

// Embedded4 returns the IPv4 address carried by a NAT64 (64:ff9b::/96, the
// last 32 bits) or 6to4 (2002::/16, bits 16–47) address, and the reason to
// report when that IPv4 address is blocked. Packets to such an address end up
// at the embedded IPv4 address, so it gets every check an IPv4 target gets.
func Embedded4(a netip.Addr) (netip.Addr, Reason, bool) {
	if !a.Is6() || a.Is4In6() || a.Zone() != "" {
		return netip.Addr{}, "", false
	}
	b := a.As16()
	switch {
	case nat64WKP.Contains(a):
		return netip.AddrFrom4([4]byte(b[12:16])), ReasonNAT64, true
	case sixToFour.Contains(a):
		return netip.AddrFrom4([4]byte(b[2:6])), Reason6to4, true
	}
	return netip.Addr{}, "", false
}

// embedded4In returns the IPv4 address that a carries in the NAT64 prefix p
// (RFC 6052 §2.2: p is /32, /40, /48, /56, /64 or /96, and bits 64–71 are
// skipped), and false when a is not in p or p has another length.
func embedded4In(p netip.Prefix, a netip.Addr) (netip.Addr, bool) {
	if !a.Is6() || a.Is4In6() || !p.Addr().Is6() || !p.Contains(a) {
		return netip.Addr{}, false
	}
	b := a.As16()
	var at []int
	switch p.Bits() {
	case 32:
		at = []int{4, 5, 6, 7}
	case 40:
		at = []int{5, 6, 7, 9}
	case 48:
		at = []int{6, 7, 9, 10}
	case 56:
		at = []int{7, 9, 10, 11}
	case 64:
		at = []int{9, 10, 11, 12}
	case 96:
		at = []int{12, 13, 14, 15}
	default:
		return netip.Addr{}, false
	}
	return netip.AddrFrom4([4]byte{b[at[0]], b[at[1]], b[at[2]], b[at[3]]}), true
}

// localEmbedded4 is embedded4In for the first of the node's NAT64 prefixes
// that holds a.
func localEmbedded4(ln LocalNets, a netip.Addr) (netip.Addr, bool) {
	for _, p := range ln.NAT64 {
		if v4, ok := embedded4In(p, a); ok {
			return v4, true
		}
	}
	return netip.Addr{}, false
}

// ParseNumericIPv4 parses the legacy numeric IPv4 spellings that inet_aton and
// URL parsers accept: one to four dot-separated parts, each decimal, octal
// (leading 0) or hexadecimal (0x prefix), where the last part fills all
// remaining bytes ("127.1", "2130706433", "0x7f000001", "0177.0.0.1"). One
// trailing dot is ignored. Canonical dotted quads parse too.
func ParseNumericIPv4(s string) (netip.Addr, bool) {
	s = strings.TrimSuffix(s, ".")
	if s == "" {
		return netip.Addr{}, false
	}
	parts := strings.Split(s, ".")
	if len(parts) > 4 {
		return netip.Addr{}, false
	}
	vals := make([]uint64, len(parts))
	for i, p := range parts {
		v, ok := parseNumericPart(p)
		if !ok {
			return netip.Addr{}, false
		}
		vals[i] = v
	}
	last := len(vals) - 1
	var n uint64
	for i := 0; i < last; i++ {
		if vals[i] > 255 {
			return netip.Addr{}, false
		}
		n |= vals[i] << (8 * (3 - i))
	}
	if vals[last] >= 1<<(8*(4-last)) {
		return netip.Addr{}, false
	}
	n |= vals[last]
	return netip.AddrFrom4([4]byte{byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)}), true
}

func parseNumericPart(p string) (uint64, bool) {
	if p == "" {
		return 0, false
	}
	base := 10
	switch {
	case len(p) >= 2 && (p[:2] == "0x" || p[:2] == "0X"):
		base, p = 16, p[2:]
		if p == "" { // "0x" alone is 0 for inet_aton-style parsers
			return 0, true
		}
	case len(p) > 1 && p[0] == '0':
		base, p = 8, p[1:]
	}
	v, err := strconv.ParseUint(p, base, 64)
	if err != nil || v > 0xffffffff {
		return 0, false
	}
	return v, true
}
