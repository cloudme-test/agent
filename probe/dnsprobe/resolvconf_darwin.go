package dnsprobe

import (
	"errors"
	"net"
	"net/netip"
	"strconv"

	"go.cloud.me/test-agent/egress"
	"go.cloud.me/test-agent/internal/libsystem"
	"go.cloud.me/test-agent/internal/macdns"
)

// systemConfiguration in ResolvConfPaths stands for the system's DNS
// configuration, which is no file.
const systemConfiguration = "macOS DNS configuration"

// ResolvConfPaths are read in order by SystemResolver: the configuration the
// system itself resolves names with (package macdns), and the file it writes for old
// programs only when the configuration cannot be had. When it can and names no
// default resolver (no network), there is none: a file that is still there would
// be the last network's.
var ResolvConfPaths = []string{systemConfiguration, "/etc/resolv.conf"}

// dnsConfiguration is libsystem.DNSConfiguration; tests replace it.
var dnsConfiguration = libsystem.DNSConfiguration

// configured answers for systemConfiguration; known is false when the next path
// is to be read.
func configured(path string) (list []netip.AddrPort, known bool, err error) {
	if path != systemConfiguration {
		return nil, false, nil
	}
	b, base, ok := dnsConfiguration()
	if !ok {
		return nil, false, nil
	}
	list, err = macdns.Defaults(b, base, interfaceName)
	return list, !errors.Is(err, macdns.ErrLayout), err
}

// settingsFile is macdns.SettingsFile; tests replace it.
var settingsFile = macdns.SettingsFile

// PlainResolver returns the server the system asks for name in the clear, false
// when it asks another way or when that is not certain: DNS over HTTPS or TLS is
// set up, the name's domain has a resolver of its own, or there is no resolver.
func PlainResolver(name string) (netip.AddrPort, bool) {
	b, base, ok := dnsConfiguration()
	if !ok {
		return netip.AddrPort{}, false
	}
	if own, err := macdns.OwnResolver(b, base, name); own || err != nil || macdns.Encrypted(settingsFile) {
		return netip.AddrPort{}, false
	}
	ap, err := macdns.Default(b, base, interfaceName)
	return ap, err == nil
}

// PlainServers returns SystemServers when PlainResolver says that the system asks them
// for name in the clear, else none.
func PlainServers(name string) []netip.AddrPort {
	if !egress.On() {
		if _, ok := PlainResolver(name); !ok {
			return nil
		}
	}
	list, _ := SystemServers()
	return list
}

// interfaceName is the zone of a link-local address, as the net package writes
// it: SystemResolverDialer compares the two.
func interfaceName(index uint32) string {
	if ifi, err := net.InterfaceByIndex(int(index)); err == nil {
		return ifi.Name
	}
	return strconv.FormatUint(uint64(index), 10)
}
