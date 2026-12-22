package netguard

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"math/bits"
	"net/netip"
	"strconv"
	"strings"
)

const (
	procRoute  = "/proc/net/route"
	procRoute6 = "/proc/net/ipv6_route"

	rtfUp      = 0x1   // RTF_UP
	rtfGateway = 0x2   // RTF_GATEWAY
	rtfReject  = 0x200 // RTF_REJECT

	// minOnLinkBits is the shortest IPv6 on-link route counted as a local
	// network. LAN prefixes are /64, routed blocks /48–/56; a shorter
	// on-link route is a tunnel catch-all (2000::/3 dev wg0) and would
	// block most of the Internet.
	minOnLinkBits = 32
	// minOnLinkBits4 is the same for IPv4: LANs and routed blocks are /16 to
	// /32 (a PPPoE peer, an address routed to a VM); a shorter on-link route
	// is a default route without a gateway (PPPoE) or a VPN catch-all
	// (0.0.0.0/1 dev tun0).
	minOnLinkBits4 = 16
)

// ParseRouteV4 reads /proc/net/route. Columns: Iface, Destination, Gateway,
// Flags, RefCnt, Use, Metric, Mask, MTU, Window, IRTT. It returns the gateway
// of every route that has the RTF_GATEWAY flag, and the on-link routes (up,
// no gateway, not reject, device not lo, prefix at least /16): those networks
// are attached to the node like an interface subnet, also when no interface
// address covers them, as ParseRouteV6 counts the IPv6 ones. The kernel prints
// the network-order (__be32) addresses as host-order 32-bit values with %08X,
// so "0101A8C0" is 192.168.1.1 on a little-endian machine and "C0A80101" is
// the same address on a big-endian one (mips); the file is therefore decoded
// with the native byte order.
func ParseRouteV4(b []byte) (gateways []netip.Addr, onLink []netip.Prefix, err error) {
	return parseRouteV4(b, binary.NativeEndian)
}

// hexAddr4 decodes one 8-digit /proc/net/route address. order is the byte
// order of the machine that wrote the file (binary.NativeEndian in
// production); it is a parameter so tests can pin both layouts.
func hexAddr4(s string, order binary.ByteOrder) (netip.Addr, error) {
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return netip.Addr{}, err
	}
	var raw [4]byte
	order.PutUint32(raw[:], uint32(v))
	return netip.AddrFrom4(raw), nil
}

func parseRouteV4(b []byte, order binary.ByteOrder) ([]netip.Addr, []netip.Prefix, error) {
	var out []netip.Addr
	var onLink []netip.Prefix
	sc := bufio.NewScanner(bytes.NewReader(b))
	first := true
	for sc.Scan() {
		if first { // header line
			first = false
			continue
		}
		f := strings.Fields(sc.Text())
		if len(f) < 4 {
			continue
		}
		flags, err := strconv.ParseUint(f[3], 16, 32)
		if err != nil {
			return nil, nil, fmt.Errorf("flags %q: %w", f[3], err)
		}
		if flags&rtfGateway == 0 {
			if flags&rtfUp == 0 || flags&rtfReject != 0 || f[0] == "lo" || len(f) < 8 {
				continue
			}
			p, err := onLinkPrefix4(f[1], f[7], order)
			if err != nil {
				return nil, nil, err
			}
			if p.Bits() >= minOnLinkBits4 {
				onLink = append(onLink, p)
			}
			continue
		}
		a, err := hexAddr4(f[2], order)
		if err != nil {
			return nil, nil, fmt.Errorf("gateway %q: %w", f[2], err)
		}
		if !a.IsUnspecified() {
			out = appendUnique(out, a)
		}
	}
	return out, onLink, sc.Err()
}

// onLinkPrefix4 decodes the destination and mask columns of one route. A mask
// whose bits are not contiguous is no mask the kernel prints.
func onLinkPrefix4(dst, mask string, order binary.ByteOrder) (netip.Prefix, error) {
	d, err := hexAddr4(dst, order)
	if err != nil {
		return netip.Prefix{}, fmt.Errorf("destination %q: %w", dst, err)
	}
	m, err := hexAddr4(mask, order)
	if err != nil {
		return netip.Prefix{}, fmt.Errorf("mask %q: %w", mask, err)
	}
	v := binary.BigEndian.Uint32(m.AsSlice())
	n := bits.LeadingZeros32(^v)
	if v<<n != 0 {
		return netip.Prefix{}, fmt.Errorf("mask %q is not contiguous", mask)
	}
	return netip.PrefixFrom(d, n).Masked(), nil
}

// ParseRouteV6 reads /proc/net/ipv6_route. Columns: dest, dest_len, src,
// src_len, next_hop, metric, refcnt, use, flags, device; addresses are 32
// hex digits. It returns the next hop of every route with RTF_GATEWAY, and
// the on-link routes (up, no gateway, not reject, device not lo, prefix at
// least /32): those networks are attached to the node like an interface
// subnet.
func ParseRouteV6(b []byte) (gateways []netip.Addr, onLink []netip.Prefix, err error) {
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 10 {
			continue
		}
		flags, err := strconv.ParseUint(f[8], 16, 32)
		if err != nil {
			return nil, nil, fmt.Errorf("flags %q: %w", f[8], err)
		}
		if flags&rtfGateway != 0 {
			a, err := hexAddr16(f[4])
			if err != nil {
				return nil, nil, fmt.Errorf("next hop %q: %w", f[4], err)
			}
			if !a.IsUnspecified() {
				gateways = appendUnique(gateways, a)
			}
			continue
		}
		if flags&rtfUp == 0 || flags&rtfReject != 0 || f[9] == "lo" {
			continue
		}
		dst, err := hexAddr16(f[0])
		if err != nil {
			return nil, nil, fmt.Errorf("destination %q: %w", f[0], err)
		}
		bits, err := strconv.ParseUint(f[1], 16, 8)
		if err != nil || bits > 128 {
			return nil, nil, fmt.Errorf("prefix length %q", f[1])
		}
		if bits < minOnLinkBits || dst.IsMulticast() {
			continue
		}
		onLink = append(onLink, netip.PrefixFrom(dst, int(bits)).Masked())
	}
	return gateways, onLink, sc.Err()
}

func hexAddr16(s string) (netip.Addr, error) {
	raw, err := hex.DecodeString(s)
	if err != nil || len(raw) != 16 {
		return netip.Addr{}, errors.New("bad hex address")
	}
	return netip.AddrFrom16([16]byte(raw)), nil
}

func appendUnique(list []netip.Addr, a netip.Addr) []netip.Addr {
	for _, x := range list {
		if x == a {
			return list
		}
	}
	return append(list, a)
}

// routesFrom reads both routing tables with read. The IPv4 table must be
// readable and parsable: without it the gateway check would silently pass
// everything. Only the IPv6 table may be missing (IPv6 disabled in the
// kernel).
func routesFrom(read func(string) ([]byte, error)) ([]netip.Addr, []netip.Prefix, error) {
	b, err := read(procRoute)
	if err != nil {
		return nil, nil, fmt.Errorf("netguard: read %s: %w", procRoute, err)
	}
	gws, onLink, err := ParseRouteV4(b)
	if err != nil {
		return nil, nil, fmt.Errorf("netguard: parse %s: %w", procRoute, err)
	}
	b, err = read(procRoute6)
	if errors.Is(err, fs.ErrNotExist) {
		return gws, onLink, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("netguard: read %s: %w", procRoute6, err)
	}
	gw6, onLink6, err := ParseRouteV6(b)
	if err != nil {
		return nil, nil, fmt.Errorf("netguard: parse %s: %w", procRoute6, err)
	}
	return append(gws, gw6...), append(onLink, onLink6...), nil
}
