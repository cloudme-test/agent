//go:build cmt_android

// Package androidnet tells the agent what Android's connectivity service knows
// about the phone's default network (v1.5, rooted phones): its interface, its
// transport (cellular or not) and its DNS servers. The agent is a GOOS=linux
// build and Android has no /etc/resolv.conf, so this is where the system
// resolver comes from on a phone (see Monitor).
//
// The package is built only with the cmt_android tag (server builds, which
// phones run; router builds leave it out to keep their size).
//
// The source is `dumpsys connectivity --short`, run as root. Its layout is
// AOSP's toString output and differs between releases; ParseConnectivity
// knows every layout from Android 8.0 (API 26) to 15 (API 35), and Android 17
// (API 37) as a phone printed it, and whatever it does not recognize is
// ErrFormat, never a guess.
package androidnet

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"net/netip"
	"strconv"
	"strings"

	"go.cloud.me/test-agent/proto"
)

// Transports of a network, as the agent reports them (hello's net_type).
const (
	TransportCellular = proto.NetCellular
	TransportWiFi     = proto.NetWiFi
	TransportEthernet = proto.NetEthernet
	TransportOther    = proto.NetOther // a VPN, Bluetooth, USB, ... or no transport named
)

// Network is the default network as the connectivity service describes it.
type Network struct {
	NetID     int
	Interface string
	Transport string
	// DNS are the network's resolvers in the service's order (from DHCP, router
	// advertisements or the carrier). A link-local one keeps its zone. They
	// are the link properties' DnsAddresses only: the addresses of a private
	// DNS server (ValidatedPrivateDnsAddresses) are never among them.
	DNS []netip.Addr
	// Routable are those of DNS the network can reach, in the same order
	// (the agent uses only these): a link-local one, or one a
	// route of the link or of its stacked link (464XLAT's clat) leads to,
	// when the link has an address of its family to send from (for IPv6 one
	// that is not link-local). A mobile network with one IPv4 address and an
	// IPv4 route only, whose carrier names IPv6 resolvers first, so keeps its
	// IPv4 ones. All of DNS when the link properties list no routes (nothing
	// can be ruled out) or when none of DNS is routable (nothing better).
	Routable []netip.Addr
	// NAT64 is the network's NAT64 prefix (Android 10+: discovered with RFC
	// 7050 or announced with PREF64); the zero Prefix when it has none.
	NAT64 netip.Prefix
	// UsePrivateDNS: Android sends the phone's own lookups on this network
	// over DNS-over-TLS now: in strict mode, or in automatic mode once a
	// resolver of the network has passed validation (AOSP DnsManager:
	// strict || validated), so it is false in automatic mode while the
	// network's resolvers do not do DoT; PrivateDNS is the strict mode's host
	// name.
	// The agent still uses DNS above (the network's) in every mode, for its own
	// lookups and for a DNS task's system resolver alike;
	// PrivateDNSMode names the mode for netinfo and the log.
	UsePrivateDNS bool
	PrivateDNS    string
}

// Private DNS modes, as Android's private_dns_mode setting names them.
const (
	PrivateDNSOff           = "off"
	PrivateDNSOpportunistic = "opportunistic" // "Automatic"
	PrivateDNSHostname      = "hostname"      // "Private DNS provider hostname" (strict)
)

// PrivateDNSMode is whether and how the phone uses private DNS on this network
// now (UsePrivateDNS), named as Android's private_dns_mode setting names its
// modes: not the setting itself (seen on the real phone: automatic
// with a carrier's resolvers that do not do DoT is off).
func (n Network) PrivateDNSMode() string {
	switch {
	case !n.UsePrivateDNS:
		return PrivateDNSOff
	case n.PrivateDNS != "":
		return PrivateDNSHostname
	}
	return PrivateDNSOpportunistic
}

var (
	// ErrNoDefault: the phone has no default network (airplane mode, no signal).
	ErrNoDefault = errors.New("androidnet: no default network")
	// ErrFormat: the output does not have a layout this package knows.
	ErrFormat = errors.New("androidnet: unrecognized dumpsys connectivity output")
)

func formatErr(what string) error { return fmt.Errorf("%w: %s", ErrFormat, what) }

// ParseConnectivity reads `dumpsys connectivity --short` and returns the
// default network: the line "Active default network: <id>" names it, and its
// line "NetworkAgentInfo{... network{<id>} ... lp{<link properties>} ...
// nc{<capabilities>} ...}" describes it. Only the default network's own link
// properties count, not those of a stacked link (the clat interface of
// 464XLAT). Free text before lp{ (the Wi-Fi name in old releases) cannot be
// told from the layout and is taken as it comes; a Wi-Fi name after lp{ is
// never read.
func ParseConnectivity(b []byte) (Network, error) {
	id, err := defaultID(b)
	if err != nil {
		return Network{}, err
	}
	line, ok := agentLine(b, id)
	if !ok {
		return Network{}, formatErr(fmt.Sprintf("no NetworkAgentInfo line for network %d", id))
	}
	n := Network{NetID: id}
	lp, rest, ok := block(line, "lp{")
	if !ok {
		return Network{}, formatErr("no link properties")
	}
	nc, _, ok := block(rest, "nc{")
	if !ok {
		return Network{}, formatErr("no capabilities")
	}
	// lp is the LinkProperties string, "{...}"; a stacked link comes last.
	all := strings.TrimSuffix(strings.TrimPrefix(lp, "{"), "}")
	top := all
	if i := keyIndex(top, "Stacked: ["); i >= 0 {
		top = top[:i]
	}
	if n.Interface = word(top, "InterfaceName: "); n.Interface == "" {
		return Network{}, formatErr("no interface name")
	}
	if list, ok := bracketed(top, "DnsAddresses: ["); ok {
		n.DNS = parseAddrs(list)
	}
	n.Routable = routable(n.DNS, top, all)
	if v := word(top, "Nat64Prefix: "); v != "" {
		p, err := netip.ParsePrefix(v)
		if err != nil {
			return Network{}, formatErr("NAT64 prefix " + strconv.Quote(v))
		}
		n.NAT64 = p
	}
	n.UsePrivateDNS = word(top, "UsePrivateDns: ") == "true"
	if v := word(top, "PrivateDnsServerName: "); v != "null" {
		n.PrivateDNS = v
	}
	n.Transport = transport(word(nc, "Transports: "))
	return n, nil
}

// defaultID reads "Active default network: <id>" (or "none").
func defaultID(b []byte) (int, error) {
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 0, 64<<10), 4<<20)
	for sc.Scan() {
		v, ok := strings.CutPrefix(strings.TrimSpace(sc.Text()), "Active default network:")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		if v == "none" {
			return 0, ErrNoDefault
		}
		id, err := strconv.Atoi(v)
		if err != nil || id <= 0 {
			return 0, formatErr("default network " + strconv.Quote(v))
		}
		return id, nil
	}
	if err := sc.Err(); err != nil {
		return 0, formatErr(err.Error())
	}
	return 0, formatErr(`no "Active default network" line`)
}

// agentLine returns the text after the first "network{" of the
// NetworkAgentInfo line of network id.
func agentLine(b []byte, id int) (string, bool) {
	want := "network{" + strconv.Itoa(id) + "}"
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 0, 64<<10), 4<<20)
	for sc.Scan() {
		l := sc.Text()
		i := strings.Index(l, "NetworkAgentInfo{")
		if i < 0 {
			continue
		}
		l = l[i:]
		j := strings.Index(l, "network{")
		if j >= 0 && strings.HasPrefix(l[j:], want) {
			return l[j+len(want):], true
		}
	}
	return "", false
}

// block finds the first "<open>" in s (open ends with "{") and returns what its
// braces enclose, and the text after the closing brace. Braces inside must
// balance.
func block(s, open string) (inner, rest string, ok bool) {
	i := strings.Index(s, open)
	if i < 0 {
		return "", "", false
	}
	start := i + len(open)
	depth := 1
	for j := start; j < len(s); j++ {
		switch s[j] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return s[start:j], s[j+1:], true
			}
		}
	}
	return "", "", false
}

// keyIndex returns the index of the first key in s that starts a word (at
// the start of s or after a character that is no letter, digit or "_"), or
// -1: "DnsAddresses: [" is not the end of "ValidatedPrivateDnsAddresses: [", whichever of the two
// the output prints first.
func keyIndex(s, key string) int {
	for off := 0; ; {
		i := strings.Index(s[off:], key)
		if i < 0 {
			return -1
		}
		i += off
		if i == 0 || !wordByte(s[i-1]) {
			return i
		}
		off = i + 1
	}
}

func wordByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_'
}

// word returns the word after the first key in s, up to a space or a closing
// brace or bracket.
func word(s, key string) string {
	i := keyIndex(s, key)
	if i < 0 {
		return ""
	}
	v := strings.TrimLeft(s[i+len(key):], " ")
	if j := strings.IndexAny(v, " }]"); j >= 0 {
		v = v[:j]
	}
	return v
}

// bracketed returns the text between the first key (ending in "[") and the
// next "]".
func bracketed(s, key string) (string, bool) {
	i := keyIndex(s, key)
	if i < 0 {
		return "", false
	}
	v := s[i+len(key):]
	j := strings.IndexByte(v, ']')
	if j < 0 {
		return "", false
	}
	return v[:j], true
}

// allBracketed returns bracketed's text for every key in s (a link and its
// stacked links each have one).
func allBracketed(s, key string) []string {
	var out []string
	for {
		v, ok := bracketed(s, key)
		if !ok {
			return out
		}
		out = append(out, v)
		s = s[keyIndex(s, key)+len(key)+len(v):]
	}
}

// routable returns those of dns that the link properties top (the network's
// own, stacked links cut off) and all (with its stacked links) let the phone
// reach: see Network.Routable. Only unicast routes count, "<dest> -> <gateway>
// <interface>[ mtu <n>]" (Android 8 and 9 print no mtu); an unreachable or a
// throw route ("<dest> unreachable") carries nothing.
func routable(dns []netip.Addr, top, all string) []netip.Addr {
	if len(dns) == 0 {
		return nil
	}
	every := func() []netip.Addr { return append([]netip.Addr(nil), dns...) }
	if _, ok := bracketed(top, "Routes: ["); !ok {
		return every()
	}
	var routes []netip.Prefix
	for _, list := range allBracketed(all, "Routes: [") {
		for _, r := range strings.Split(list, ",") {
			f := strings.Fields(r)
			if len(f) < 2 || f[1] != "->" {
				continue
			}
			if p, err := netip.ParsePrefix(f[0]); err == nil {
				routes = append(routes, p.Masked())
			}
		}
	}
	// The addresses to send from: "1.2.3.4/30" (with flags and lifetimes
	// after a space in some releases), an IPv6 link-local one with its zone.
	var v4, v6 bool
	for _, list := range allBracketed(all, "LinkAddresses: [") {
		for _, la := range strings.Split(list, ",") {
			f := strings.Fields(la)
			if len(f) == 0 {
				continue
			}
			h, _, _ := strings.Cut(f[0], "/")
			a, err := netip.ParseAddr(h)
			switch {
			case err != nil:
			case a.Unmap().Is4():
				v4 = true
			case !a.IsLinkLocalUnicast():
				v6 = true
			}
		}
	}
	var out []netip.Addr
	for _, d := range dns {
		if d.IsLinkLocalUnicast() {
			out = append(out, d) // on the link itself
			continue
		}
		if d.Unmap().Is4() && !v4 || !d.Unmap().Is4() && !v6 {
			continue
		}
		for _, p := range routes {
			if p.Contains(d.WithZone("").Unmap()) {
				out = append(out, d)
				break
			}
		}
	}
	if len(out) == 0 {
		return every()
	}
	return out
}

// parseAddrs reads a list of addresses: "1.2.3.4,2001:db8::1," (Android 8 and
// 9, getHostAddress) or " /1.2.3.4,/fe80::1%wlan0 " (Android 10+,
// InetAddress.toString, "host/address"). A token that is no address is left
// out.
func parseAddrs(list string) []netip.Addr {
	var out []netip.Addr
	for _, tok := range strings.Split(list, ",") {
		tok = strings.TrimSpace(tok)
		if i := strings.LastIndexByte(tok, '/'); i >= 0 {
			tok = tok[i+1:]
		}
		if a, err := netip.ParseAddr(tok); err == nil {
			out = append(out, a)
		}
	}
	return out
}

// transport maps NetworkCapabilities' transport names ("CELLULAR",
// "WIFI|VPN") to the agent's: any VPN is other (its traffic leaves elsewhere).
func transport(names string) string {
	parts := strings.Split(names, "|")
	for _, p := range parts {
		if p == "VPN" {
			return TransportOther
		}
	}
	switch parts[0] {
	case "CELLULAR":
		return TransportCellular
	case "WIFI":
		return TransportWiFi
	case "ETHERNET":
		return TransportEthernet
	}
	return TransportOther
}
