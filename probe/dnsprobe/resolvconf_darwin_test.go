package dnsprobe

import (
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The node asks the resolver that the system shows as its first (scutil, which
// only this test starts).
func TestSystemResolverIsTheSystems(t *testing.T) {
	out, err := exec.Command("/usr/sbin/scutil", "--dns").Output()
	if err != nil {
		t.Fatal(err)
	}
	first, _, _ := strings.Cut(string(out), "resolver #2")
	m := regexp.MustCompile(`nameserver\[0\] : (\S+)`).FindStringSubmatch(first)
	got, err := SystemResolver()
	if m == nil || strings.Contains(first, "  domain ") {
		if err == nil {
			t.Fatalf("SystemResolver = %v, but the system has no default resolver:\n%s", got, first)
		}
		t.Logf("no default resolver here: %v", err)
		return
	}
	if err != nil || got.Addr() != netip.MustParseAddr(m[1]) {
		t.Fatalf("SystemResolver = %v, %v; the system's is %s", got, err, m[1])
	}
	t.Logf("the system's resolver: %v", got)
}

// The file the system writes for old programs counts only when its
// configuration cannot be had: a configuration without a resolver is an answer,
// and a change shows in the next call.
func TestSystemResolverFollowsTheConfiguration(t *testing.T) {
	file := filepath.Join(t.TempDir(), "resolv.conf")
	if err := os.WriteFile(file, []byte("nameserver 192.0.2.99\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := file + ".link" // as /etc/resolv.conf is one
	if err := os.Symlink(file, link); err != nil {
		t.Fatal(err)
	}
	paths, ask := ResolvConfPaths, dnsConfiguration
	t.Cleanup(func() { ResolvConfPaths, dnsConfiguration = paths, ask })
	if paths[0] != systemConfiguration || paths[1] != "/etc/resolv.conf" || len(paths) != 2 {
		t.Fatalf("ResolvConfPaths = %q", paths)
	}
	ResolvConfPaths = []string{systemConfiguration, link}
	var block []byte
	dnsConfiguration = func() ([]byte, uint64, bool) { return block, macBase, block != nil }

	home := macResolver{servers: []string{"192.0.2.1"}}
	vpn := macResolver{servers: []string{"198.51.100.53"}}
	for _, c := range []struct {
		name  string
		block []byte
		want  string
	}{
		{"at home", macConfig([]macResolver{home}, nil), "192.0.2.1:53"},
		{"a VPN comes up", macConfig([]macResolver{vpn, home}, nil), "198.51.100.53:53"},
		{"no network", macConfig([]macResolver{{domain: "local"}}, nil), ""},
		{"another network", macConfig([]macResolver{{servers: []string{"203.0.113.1"}}}, nil), "203.0.113.1:53"},
		{"no answer: the file", nil, "192.0.2.99:53"},
		{"an answer this program cannot read: the file", make([]byte, 5), "192.0.2.99:53"},
	} {
		block = c.block
		ap, err := SystemResolver()
		if c.want == "" {
			if err == nil {
				t.Errorf("%s: %v, want an error", c.name, ap)
			}
			continue
		}
		if err != nil || ap != netip.MustParseAddrPort(c.want) {
			t.Errorf("%s: %v, %v; want %s", c.name, ap, err, c.want)
		}
	}
}
