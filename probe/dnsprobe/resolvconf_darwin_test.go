package dnsprobe

import (
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"go.cloud.me/test-agent/internal/macdns/macdnstest"
)

// The node asks the resolver that the system shows as its first (scutil, which
// only this test starts).
func TestSystemResolverIsTheSystems(t *testing.T) {
	out, err := exec.Command("/usr/sbin/scutil", "--dns").Output()
	if err != nil {
		t.Fatal(err)
	}
	want := firstForEveryName(string(out))
	got, err := SystemResolver()
	if want == "" {
		if err == nil {
			t.Fatalf("SystemResolver = %v, but the system has no default resolver:\n%s", got, out)
		}
		t.Logf("no default resolver here: %v", err)
		return
	}
	if err != nil || got.Addr() != netip.MustParseAddr(want) {
		t.Fatalf("SystemResolver = %v, %v; the system's is %s", got, err, want)
	}
	t.Logf("the system's resolver: %v", got)
}

// firstForEveryName is the first name server in the output of scutil that is asked
// for every name: one for a domain may come before it, and those bound to an
// interface have a part of their own.
func firstForEveryName(out string) string {
	out, _, _ = strings.Cut(out, "DNS configuration (for scoped queries)")
	for _, r := range strings.Split(out, "\nresolver #")[1:] {
		m := regexp.MustCompile(`nameserver\[0\] : (\S+)`).FindStringSubmatch(r)
		if m != nil && !regexp.MustCompile(`(?m)^ +domain +:`).MatchString(r) {
			return m[1]
		}
	}
	return ""
}

func TestFirstForEveryName(t *testing.T) {
	const corp = "\nresolver #1\n  domain   : corp.example\n  nameserver[0] : 10.9.9.9\n"
	const home = "\nresolver #2\n  search domain[0] : lan\n  nameserver[0] : 192.0.2.1\n  nameserver[1] : 192.0.2.2\n"
	const scoped = "\nDNS configuration (for scoped queries)\n\nresolver #1\n  nameserver[0] : 192.0.2.9\n"
	for out, want := range map[string]string{
		"DNS configuration\n" + corp + home + scoped: "192.0.2.1", "DNS configuration\n" + home + corp: "192.0.2.1",
		"DNS configuration\n" + corp + scoped: "", "No DNS configuration available\n": "",
	} {
		if got := firstForEveryName(out); got != want {
			t.Errorf("%q, want %q, of %s", got, want, out)
		}
	}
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
	dnsConfiguration = func() ([]byte, uint64, bool) { return block, macdnstest.Base, block != nil }

	home := macdnstest.Resolver{Servers: []string{"192.0.2.1"}}
	vpn := macdnstest.Resolver{Servers: []string{"198.51.100.53"}}
	for _, c := range []struct {
		name  string
		block []byte
		want  string
	}{
		{"at home", macdnstest.Config([]macdnstest.Resolver{home}, nil), "192.0.2.1:53"},
		{"a VPN comes up", macdnstest.Config([]macdnstest.Resolver{vpn, home}, nil), "198.51.100.53:53"},
		{"no network", macdnstest.Config([]macdnstest.Resolver{{Domain: "local"}}, nil), ""},
		{"another network", macdnstest.Config([]macdnstest.Resolver{{Servers: []string{"203.0.113.1"}}}, nil), "203.0.113.1:53"},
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

// PlainResolver gives the system's server for a name only when the system asks
// that one, and in the clear.
func TestPlainResolver(t *testing.T) {
	ask, file := dnsConfiguration, settingsFile
	t.Cleanup(func() { dnsConfiguration, settingsFile = ask, file })
	settings := filepath.Join(t.TempDir(), "settings")
	home := macdnstest.Resolver{Servers: []string{"192.0.2.1"}}
	corp := macdnstest.Resolver{Domain: "corp.example", Servers: []string{"10.9.9.9"}}
	block := macdnstest.Config([]macdnstest.Resolver{home, corp}, nil)
	for _, c := range []struct {
		name, host string
		block      []byte
		settings   string // "" no file
		want       bool
	}{
		{"the usual Mac", "www.example.com.", block, "", true},
		{"a VPN is set up", "www.example.com.", block, "NEVPN", true},
		{"DNS over HTTPS is set up", "www.example.com.", block, "NEDNSOverHTTPSSettings", false},
		{"a resolver for the domain", "www.corp.example.", block, "", false},
		{"no network", "www.example.com.", macdnstest.Config([]macdnstest.Resolver{corp}, nil), "", false},
		{"a configuration that does not read", "www.example.com.", make([]byte, 5), "", false},
		{"no configuration", "www.example.com.", nil, "", false},
	} {
		dnsConfiguration = func() ([]byte, uint64, bool) { return c.block, macdnstest.Base, c.block != nil }
		settingsFile = settings + ".none"
		if c.settings != "" {
			settingsFile = settings
			if err := os.WriteFile(settings, []byte(c.settings), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if ap, ok := PlainResolver(c.host); ok != c.want || ok && ap != netip.MustParseAddrPort("192.0.2.1:53") {
			t.Errorf("%s: %v, %v; want %v", c.name, ap, ok, c.want)
		}
	}
}
