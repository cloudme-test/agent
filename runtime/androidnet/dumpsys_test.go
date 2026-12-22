//go:build cmt_android

package androidnet

import (
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// The samples in testdata are `dumpsys connectivity --short` as each Android
// release from 8.0 (API 26) to 15 (API 35) prints it (and 17, API 37, as a
// phone printed it), written from AOSP's own
// formatting code at the android-X.Y.0_r1 tags (ConnectivityService.dump,
// NetworkAgentInfo, LinkProperties, NetworkCapabilities, NetworkInfo), plus one
// in the style of a Qualcomm vendor build (IMS and emergency networks next to
// the default one, rebuilt from public log fragments). The phone's own
// addresses are documentation addresses. Captures from emulators and phones are
// added next to them and must parse the same way.
func TestParseConnectivity(t *testing.T) {
	a := netip.MustParseAddr
	cases := map[string]Network{
		"api26": {NetID: 101, Interface: "wlan0", Transport: TransportWiFi, DNS: []netip.Addr{a("192.168.1.1")},
			Routable: []netip.Addr{a("192.168.1.1")}},
		"api27": {NetID: 100, Interface: "rmnet_data1", Transport: TransportCellular,
			DNS: []netip.Addr{a("202.106.0.20"), a("202.106.196.115")}, Routable: []netip.Addr{a("202.106.0.20"), a("202.106.196.115")}},
		"api28": {NetID: 102, Interface: "rmnet_data2", Transport: TransportCellular,
			DNS: []netip.Addr{a("2001:db8:28::53"), a("10.181.0.53")}, Routable: []netip.Addr{a("2001:db8:28::53"), a("10.181.0.53")},
			UsePrivateDNS: true},
		// IPv6-only with 464XLAT: the clat link's own entries are not the network's.
		"api29": {NetID: 100, Interface: "rmnet_data0", Transport: TransportCellular,
			DNS: []netip.Addr{a("2001:db8:29::53"), a("2001:db8:29::54")}, Routable: []netip.Addr{a("2001:db8:29::53"), a("2001:db8:29::54")},
			NAT64: netip.MustParsePrefix("64:ff9b::/96")},
		// Strict private DNS, a link-local resolver, and an SSID that looks like link properties.
		"api30": {NetID: 105, Interface: "wlan0", Transport: TransportWiFi,
			DNS: []netip.Addr{a("fe80::1%wlan0"), a("192.168.31.1")}, Routable: []netip.Addr{a("fe80::1%wlan0"), a("192.168.31.1")},
			UsePrivateDNS: true, PrivateDNS: "dns.example.net"},
		"api31": {NetID: 110, Interface: "rmnet_data3", Transport: TransportCellular,
			DNS: []netip.Addr{a("2001:db8:31::53"), a("10.88.0.53")}, Routable: []netip.Addr{a("2001:db8:31::53"), a("10.88.0.53")}},
		// A VPN over the cellular network is not the cellular network.
		"api33": {NetID: 121, Interface: "tun0", Transport: TransportOther, DNS: []netip.Addr{a("172.19.0.2")},
			Routable: []netip.Addr{a("172.19.0.2")}},
		// A network-specific NAT64 prefix (not 64:ff9b::/96), clat running before lp{.
		"api34": {NetID: 140, Interface: "rmnet_data2", Transport: TransportCellular,
			DNS: []netip.Addr{a("2001:db8:34::53"), a("2001:db8:34::54")}, Routable: []netip.Addr{a("2001:db8:34::53"), a("2001:db8:34::54")},
			NAT64: netip.MustParsePrefix("2001:db8:64:ff9b::/96")},
		"api35": {NetID: 152, Interface: "wlan0", Transport: TransportWiFi, DNS: []netip.Addr{a("192.168.0.1")},
			Routable: []netip.Addr{a("192.168.0.1")}},
		"vendor-qcom-api29": {NetID: 100, Interface: "rmnet_data3", Transport: TransportCellular,
			DNS: []netip.Addr{a("211.136.192.6"), a("2001:db8:a::6")}, Routable: []netip.Addr{a("211.136.192.6"), a("2001:db8:a::6")}},
		// Taken from the Android 8.0 emulator (x86_64 google_apis) in CI: its mobile
		// data link radio0.
		"emulator-api26": {NetID: 100, Interface: "radio0", Transport: TransportCellular, DNS: []netip.Addr{a("10.0.2.3")},
			Routable: []netip.Addr{a("10.0.2.3")}},
		// The Android 14 emulator's mobile data on eth0 (created=, Score() and validation
		// times between ni{ and lp{, as Android 14 prints them).
		"emulator-api34": {NetID: 100, Interface: "eth0", Transport: TransportCellular, DNS: []netip.Addr{a("10.0.2.3")},
			Routable: []netip.Addr{a("10.0.2.3")}},
		// A Pixel 10a on Android 17 (API 37), on a travel eSIM's mobile data (the
		// addresses replaced with documentation ones, families and order kept): one IPv4 address and
		// an IPv4 route only, and the carrier names two IPv6 resolvers before two IPv4 ones.
		"api37-cellular-v4only-v6dns-first": {NetID: 104, Interface: "rmnet16", Transport: TransportCellular,
			DNS:      []netip.Addr{a("2001:db8:35::1"), a("2001:db8:35::2"), a("192.0.2.2"), a("192.0.2.3")},
			Routable: []netip.Addr{a("192.0.2.2"), a("192.0.2.3")}},
		// Private DNS in each of Android's three modes, written in Android 17's layout:
		// off (no private DNS keys at all) on a dual-stack mobile network; automatic on the eSIM's
		// network, one IPv4 resolver validated on port 853; the provider's host name on Wi-Fi, in a
		// vendor's order with ValidatedPrivateDnsAddresses (the provider's addresses) before
		// DnsAddresses: they are never the network's resolvers.
		"api37-privdns-off": {NetID: 201, Interface: "rmnet_data1", Transport: TransportCellular,
			DNS: []netip.Addr{a("2001:db8:37::53"), a("198.51.100.53")}, Routable: []netip.Addr{a("2001:db8:37::53"), a("198.51.100.53")}},
		"api37-privdns-opportunistic": {NetID: 104, Interface: "rmnet16", Transport: TransportCellular,
			DNS:      []netip.Addr{a("2001:db8:35::1"), a("2001:db8:35::2"), a("192.0.2.2"), a("192.0.2.3")},
			Routable: []netip.Addr{a("192.0.2.2"), a("192.0.2.3")}, UsePrivateDNS: true},
		"api37-privdns-hostname-validated-first": {NetID: 305, Interface: "wlan0", Transport: TransportWiFi,
			DNS: []netip.Addr{a("fe80::1%wlan0"), a("203.0.113.1")}, Routable: []netip.Addr{a("fe80::1%wlan0"), a("203.0.113.1")},
			UsePrivateDNS: true, PrivateDNS: "dns.example.net"},
	}
	for name, want := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := ParseConnectivity(readSample(t, name))
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("\n got %+v\nwant %+v", got, want)
			}
		})
	}
	// Every sample in testdata is covered above (or below, for "none").
	files, _ := filepath.Glob(filepath.Join("testdata", "connectivity-*.txt"))
	if len(files) != len(cases)+len(noDefaultSamples) {
		t.Fatalf("%d samples, %d covered", len(files), len(cases)+len(noDefaultSamples))
	}
}

// noDefaultSamples have no default network: api32, and the Android 8.0 and 14 emulators in
// CI with mobile data off, and before their data connection came up.
var noDefaultSamples = []string{"api32", "emulator-api26-none", "emulator-api34-none"}

func TestParseConnectivityNoDefault(t *testing.T) {
	for _, name := range noDefaultSamples {
		if _, err := ParseConnectivity(readSample(t, name)); !errors.Is(err, ErrNoDefault) {
			t.Errorf("%s: got %v, want ErrNoDefault", name, err)
		}
	}
}

// Whatever does not have the expected layout is ErrFormat: the caller logs it
// and counts it, and never guesses.
func TestParseConnectivityFormat(t *testing.T) {
	good := string(readSample(t, "api31"))
	cases := map[string]string{
		"empty":             "",
		"no default line":   "Current Networks:\n",
		"bad id":            "Active default network: x1\n",
		"default not shown": "Active default network: 999\n\nCurrent Networks:\n" + good[len("NetworkProviders"):],
		"no link properties": "Active default network: 7\nCurrent Networks:\n" +
			"  NetworkAgentInfo{network{7}  handle{1}  ni{MOBILE CONNECTED}  nc{[ Transports: CELLULAR]}}\n",
		"unclosed link properties": "Active default network: 7\nCurrent Networks:\n" +
			"  NetworkAgentInfo{network{7}  handle{1}  lp{{InterfaceName: rmnet0 DnsAddresses: [ /192.0.2.1 ]\n",
		"no capabilities": "Active default network: 7\nCurrent Networks:\n" +
			"  NetworkAgentInfo{network{7}  handle{1}  lp{{InterfaceName: rmnet0 DnsAddresses: [ /192.0.2.1 ]}}}\n",
		"no interface": "Active default network: 7\nCurrent Networks:\n" +
			"  NetworkAgentInfo{network{7}  handle{1}  lp{{LinkAddresses: [ ] DnsAddresses: [ /192.0.2.1 ]}}  nc{[ Transports: CELLULAR]}}\n",
	}
	for name, in := range cases {
		if _, err := ParseConnectivity([]byte(in)); !errors.Is(err, ErrFormat) {
			t.Errorf("%s: got %v, want ErrFormat", name, err)
		}
	}
}

// A network ID is matched whole: network{10} is not network{100}.
func TestParseConnectivityWholeID(t *testing.T) {
	in := "Active default network: 10\nCurrent Networks:\n" +
		"  NetworkAgentInfo{network{100}  handle{1}  lp{{InterfaceName: wlan0 DnsAddresses: [ /192.0.2.9 ]}}  nc{[ Transports: WIFI]}}\n" +
		"  NetworkAgentInfo{network{10}  handle{2}  lp{{InterfaceName: rmnet0 DnsAddresses: [ /192.0.2.1 ]}}  nc{[ Transports: CELLULAR]}}\n"
	got, err := ParseConnectivity([]byte(in))
	if err != nil || got.Interface != "rmnet0" || got.Transport != TransportCellular {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func readSample(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "connectivity-"+name+".txt"))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// Android's private_dns_mode, from UsePrivateDns and PrivateDnsServerName.
func TestPrivateDNSMode(t *testing.T) {
	for name, want := range map[string]string{
		"api37-privdns-off": PrivateDNSOff, "api31": PrivateDNSOff,
		"api37-privdns-opportunistic": PrivateDNSOpportunistic, "api28": PrivateDNSOpportunistic, // "PrivateDnsServerName: null"
		"api37-privdns-hostname-validated-first": PrivateDNSHostname, "api30": PrivateDNSHostname,
	} {
		n, err := ParseConnectivity(readSample(t, name))
		if err != nil {
			t.Fatal(err)
		}
		if got := n.PrivateDNSMode(); got != want {
			t.Errorf("%s: %s, want %s", name, got, want)
		}
	}
}

// Which resolvers are routable, on link properties written
// for the case.
func TestRoutable(t *testing.T) {
	a := netip.MustParseAddr
	lp := func(props string) []byte {
		return []byte("Active default network: 7\nCurrent Networks:\n  NetworkAgentInfo{network{7}  handle{1}  lp{{InterfaceName: rmnet0 " +
			props + "}}  nc{[ Transports: CELLULAR]}}\n")
	}
	cases := []struct {
		name  string
		props string
		want  []netip.Addr
	}{
		{"IPv6 resolvers on an IPv4-only network", "LinkAddresses: [ 192.0.2.1/32 ] DnsAddresses: [ /2001:db8::1,/192.0.2.2 ] " +
			"Routes: [ 0.0.0.0/0 -> 0.0.0.0 rmnet0 mtu 1280 ]", []netip.Addr{a("192.0.2.2")}},
		{"IPv4 resolvers on an IPv6-only network without clat", "LinkAddresses: [ 2001:db8:1::9/64 ] " +
			"DnsAddresses: [ /198.51.100.1,/2001:db8::53 ] Routes: [ ::/0 -> :: rmnet0 mtu 0 ]", []netip.Addr{a("2001:db8::53")}},
		{"an IPv4 resolver through 464XLAT's clat", "LinkAddresses: [ 2001:db8:1::9/64 ] DnsAddresses: [ /198.51.100.1,/2001:db8::53 ] " +
			"Routes: [ ::/0 -> :: rmnet0 mtu 0 ] Nat64Prefix: 64:ff9b::/96 Stacked: [[ {InterfaceName: v4-rmnet0 LinkAddresses: [ 192.0.0.4/32 ] " +
			"DnsAddresses: [ ] Routes: [ 0.0.0.0/0 -> 192.0.0.4 v4-rmnet0 mtu 0 ]} ]]", []netip.Addr{a("198.51.100.1"), a("2001:db8::53")}},
		{"an IPv6 default route but only a link-local address", "LinkAddresses: [ fe80::9/64,203.0.113.9/24 ] " +
			"DnsAddresses: [ /2001:db8::53,/fe80::1%rmnet0,/203.0.113.1 ] Routes: [ ::/0 -> fe80::1 rmnet0 mtu 0,0.0.0.0/0 -> 203.0.113.1 rmnet0 mtu 0 ]",
			[]netip.Addr{a("fe80::1%rmnet0"), a("203.0.113.1")}},
		{"an unreachable default route carries nothing", "LinkAddresses: [ 192.0.2.1/32,2001:db8:1::9/64 ] " +
			"DnsAddresses: [ /2001:db8::53,/192.0.2.2 ] Routes: [ ::/0 unreachable mtu 0,0.0.0.0/0 -> 0.0.0.0 rmnet0 mtu 0 ]",
			[]netip.Addr{a("192.0.2.2")}},
		{"an on-link resolver without a default route", "LinkAddresses: [ 203.0.113.9/24,2001:db8:1::9/64 ] " +
			"DnsAddresses: [ /203.0.113.1,/2001:db8:9::53 ] Routes: [ 203.0.113.0/24 -> 0.0.0.0 rmnet0 mtu 0,::/0 -> :: rmnet0 mtu 0 ]",
			[]netip.Addr{a("203.0.113.1"), a("2001:db8:9::53")}},
		{"Android 8's layout", "LinkAddresses: [192.0.2.1/30,]  Routes: [0.0.0.0/0 -> 192.0.2.2 rmnet0,] DnsAddresses: [2001:db8::53,192.0.2.53,]",
			[]netip.Addr{a("192.0.2.53")}},
		{"no routes listed: nothing ruled out", "LinkAddresses: [ 192.0.2.1/32 ] DnsAddresses: [ /2001:db8::1,/192.0.2.2 ]",
			[]netip.Addr{a("2001:db8::1"), a("192.0.2.2")}},
		{"none routable: all of them", "LinkAddresses: [ 192.0.2.1/32 ] DnsAddresses: [ /2001:db8::1,/2001:db8::2 ] " +
			"Routes: [ 0.0.0.0/0 -> 0.0.0.0 rmnet0 mtu 0 ]", []netip.Addr{a("2001:db8::1"), a("2001:db8::2")}},
		{"no resolver", "LinkAddresses: [ 192.0.2.1/32 ] DnsAddresses: [ ] Routes: [ 0.0.0.0/0 -> 0.0.0.0 rmnet0 mtu 0 ]", nil},
	}
	for _, c := range cases {
		n, err := ParseConnectivity(lp(c.props))
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if !reflect.DeepEqual(n.Routable, c.want) {
			t.Errorf("%s: routable %v, want %v", c.name, n.Routable, c.want)
		}
	}
}

// A key is matched where a word starts: "DnsAddresses: [" is not the end of
// "ValidatedPrivateDnsAddresses: [" (nor of any other key), whichever comes first.
func TestKeyIndex(t *testing.T) {
	for _, c := range []struct {
		s, key string
		want   int
	}{
		{"ValidatedPrivateDnsAddresses: [x] DnsAddresses: [y]", "DnsAddresses: [", 34},
		{"DnsAddresses: [y] ValidatedPrivateDnsAddresses: [x]", "DnsAddresses: [", 0},
		{"{InterfaceName: wlan0", "InterfaceName: ", 1},
		{"ValidatedPrivateDnsAddresses: [x]", "DnsAddresses: [", -1},
		{"MyRoutes: [ ] Routes: [ a ]", "Routes: [", 14},
	} {
		if got := keyIndex(c.s, c.key); got != c.want {
			t.Errorf("keyIndex(%q, %q) = %d, want %d", c.s, c.key, got, c.want)
		}
	}
}
