package dnsprobe

import (
	"errors"
	"net"
	"net/netip"
	"strconv"

	"go.cloud.me/test-agent/internal/libsystem"
)

// systemConfiguration in ResolvConfPaths stands for the system's DNS
// configuration, which is no file.
const systemConfiguration = "macOS DNS configuration"

// ResolvConfPaths are read in order by SystemResolver: the configuration the
// system itself resolves names with (macdns.go), and the file it writes for old
// programs only when the configuration cannot be had. When it can and names no
// default resolver (no network), there is none: a file that is still there would
// be the last network's.
var ResolvConfPaths = []string{systemConfiguration, "/etc/resolv.conf"}

// dnsConfiguration is libsystem.DNSConfiguration; tests replace it.
var dnsConfiguration = libsystem.DNSConfiguration

// configured answers for systemConfiguration; known is false when the next path
// is to be read.
func configured(path string) (ap netip.AddrPort, known bool, err error) {
	if path != systemConfiguration {
		return ap, false, nil
	}
	b, base, ok := dnsConfiguration()
	if !ok {
		return ap, false, nil
	}
	ap, err = parseMacDNS(b, base, interfaceName)
	return ap, !errors.Is(err, errMacDNSLayout), err
}

// interfaceName is the zone of a link-local address, as the net package writes
// it: SystemResolverDialer compares the two.
func interfaceName(index uint32) string {
	if ifi, err := net.InterfaceByIndex(int(index)); err == nil {
		return ifi.Name
	}
	return strconv.FormatUint(uint64(index), 10)
}
