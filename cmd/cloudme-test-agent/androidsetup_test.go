//go:build cmt_android

package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/androidnet"
)

// Off the android platform nothing changes: no hello fields, the probe
// executor's defaults.
func TestAndroidSetupOffAndroid(t *testing.T) {
	if androidNetType(nil) != nil {
		t.Fatal("net_type off android")
	}
	o := androidProbeOptions(nil)
	if o.Resolver != nil || o.SystemDNS != nil || o.LocalNets != nil {
		t.Fatalf("probe options off android: %+v", o)
	}
}

// On a phone the executor resolves through the default network only, takes
// its first resolver as the system resolver, and adds the network's NAT64
// prefix to the node's networks; hello's net_type follows the network.
func TestAndroidProbeOptions(t *testing.T) {
	sample, err := os.ReadFile(filepath.Join("..", "..", "runtime", "androidnet", "testdata", "connectivity-api34.txt"))
	if err != nil {
		t.Fatal(err)
	}
	m := androidnet.New(androidnet.Options{Dumpsys: func(context.Context) ([]byte, error) { return sample, nil }})
	nt := androidNetType(m)
	if got := nt(); got != proto.NetOther {
		t.Fatalf("net_type before the first refresh: %q", got)
	}
	if err := m.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := nt(); got != proto.NetCellular {
		t.Fatalf("net_type: %q", got)
	}
	o := androidProbeOptions(m)
	if o.SystemDNS == nil || o.LocalNets == nil {
		t.Fatalf("options: %+v", o)
	}
	goes, dial := net.DefaultResolver.PreferGo, net.DefaultResolver.Dial
	defer func() { net.DefaultResolver.PreferGo, net.DefaultResolver.Dial = goes, dial }()
	k := ownServers("https://center.example", m, slog.New(slog.DiscardHandler))
	if all, ask := k.ForTests(); len(all) == 0 || all[0] != netip.MustParseAddrPort("[2001:db8:34::53]:53") || len(ask) != len(all) ||
		net.DefaultResolver.Dial == nil {
		t.Fatalf("the phone's name servers: %v of %v", ask, all)
	}
	if ap, err := o.SystemDNS(); err != nil || ap != netip.MustParseAddrPort("[2001:db8:34::53]:53") {
		t.Fatalf("SystemDNS: %v %v", ap, err)
	}
	ln, err := o.LocalNets()
	if err != nil {
		t.Fatal(err)
	}
	if len(ln.NAT64) != 1 || ln.NAT64[0] != netip.MustParsePrefix("2001:db8:64:ff9b::/96") {
		t.Fatalf("NAT64 prefixes: %v", ln.NAT64)
	}
}

// `cloudme-test-agent netinfo` tells the Magisk module's supervisor what the
// phone's default network is (it runs the agent on mobile data only, v1.5):
// one line, exit 0; 3 when there is no default network; 4 when Android's
// answer cannot be read. It prints no address.
func TestNetinfo(t *testing.T) {
	sample, err := os.ReadFile(filepath.Join("..", "..", "runtime", "androidnet", "testdata", "connectivity-api34.txt"))
	if err != nil {
		t.Fatal(err)
	}
	none, err := os.ReadFile(filepath.Join("..", "..", "runtime", "androidnet", "testdata", "connectivity-api32.txt"))
	if err != nil {
		t.Fatal(err)
	}
	// An IPv4-only mobile network whose carrier names IPv6 resolvers first; private DNS on.
	v4only, err := os.ReadFile(filepath.Join("..", "..", "runtime", "androidnet", "testdata", "connectivity-api37-privdns-opportunistic.txt"))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		out  []byte
		err  error
		code int
		want string
	}{
		{sample, nil, 0, "transport=cellular interface=rmnet_data2 dns=2 dns_routable=2 nat64=yes private_dns=off\n"},
		{v4only, nil, 0, "transport=cellular interface=rmnet16 dns=4 dns_routable=2 nat64=no private_dns=opportunistic\n"},
		{none, nil, 3, "transport=none\n"},
		{[]byte("garbage"), nil, 4, ""},
		{nil, errors.New("exit status 255"), 4, ""},
	} {
		var stdout, stderr bytes.Buffer
		got := netinfoWith(func(context.Context) ([]byte, error) { return c.out, c.err }, &stdout, &stderr)
		if got != c.code || stdout.String() != c.want {
			t.Errorf("code %d out %q (stderr %q), want %d %q", got, stdout.String(), stderr.String(), c.code, c.want)
		}
		if strings.Contains(stdout.String()+stderr.String(), "2001:db8") || strings.Contains(stdout.String()+stderr.String(), "192.0.2.") {
			t.Errorf("an address was printed: %q %q", stdout.String(), stderr.String())
		}
	}
	var out bytes.Buffer
	if code := realMain([]string{"agent", "netinfo", "extra"}, func(string) string { return "" }, &out, &out); code != exitConfig {
		t.Errorf("stray argument: %d", code)
	}
}
