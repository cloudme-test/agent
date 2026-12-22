package dnsprobe

import (
	"bufio"
	"bytes"
	"errors"
	"net/netip"
	"os"
	"strings"
)

// ResolvConfPaths are read in order by SystemResolver. On OpenWrt the first
// two hold the ISP's resolvers (the /etc/resolv.conf there points at the local
// dnsmasq); on Asuswrt-Merlin /tmp/resolv.dnsmasq does. A file under /tmp is
// believed only if root owns it and nobody else can write it (see
// readResolvFile): on a server /tmp is world-writable, and the system
// resolver is the one address the guard exempts.
var ResolvConfPaths = []string{
	"/tmp/resolv.conf.d/resolv.conf.auto",
	"/tmp/resolv.conf.auto",
	"/tmp/resolv.dnsmasq",
	"/etc/resolv.conf",
}

// SystemResolver returns the first resolver of the first readable, trusted
// file in ResolvConfPaths, on port 53. A file that cannot be read or trusted
// is skipped.
func SystemResolver() (netip.AddrPort, error) {
	for _, p := range ResolvConfPaths {
		b, err := readResolvFile(p)
		if err != nil {
			continue
		}
		if addrs := ParseResolvConf(b); len(addrs) > 0 {
			return netip.AddrPortFrom(addrs[0], 53), nil
		}
	}
	return netip.AddrPort{}, errors.New("dnsprobe: no system resolver configured")
}

// tmpDir is where the router builds keep their resolver files.
const tmpDir = "/tmp/"

// needsTrust reports whether path is in /tmp, where any local user may create
// files.
func needsTrust(path string) bool { return strings.HasPrefix(path, tmpDir) }

// maxResolvFileBytes bounds what is read from a /tmp resolver file.
const maxResolvFileBytes = 1 << 20

// readResolvFile reads a resolver file. Outside /tmp it is os.ReadFile. A
// path under /tmp is read only if the file is a regular file (a symlink is
// refused) owned by trustedUID (root) and writable by neither group nor
// others; the check is made on the opened file, so it cannot be raced.
func readResolvFile(path string) ([]byte, error) {
	if !needsTrust(path) {
		return os.ReadFile(path)
	}
	return readTrusted(path)
}

// ParseResolvConf extracts resolver addresses from resolv.conf "nameserver"
// lines and dnsmasq "server=" lines (domain-specific or port forms are skipped).
func ParseResolvConf(b []byte) []netip.Addr {
	var out []netip.Addr
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		var v string
		if f := strings.Fields(line); len(f) >= 2 && f[0] == "nameserver" {
			v = f[1]
		} else if s, ok := strings.CutPrefix(line, "server="); ok {
			v = s
		} else {
			continue
		}
		if a, err := netip.ParseAddr(v); err == nil {
			out = append(out, a)
		}
	}
	return out
}
