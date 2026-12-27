package macdns

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.cloud.me/test-agent/internal/macdns/macdnstest"
)

func macZone(i uint32) string { return fmt.Sprintf("en%d", i) }

// The resolver of a Mac is the first one its configuration has for every name.
func TestDefault(t *testing.T) {
	mdns := macdnstest.Resolver{Domain: "local"}
	corp := macdnstest.Resolver{Domain: "corp.example", Servers: []string{"10.9.9.9"}}
	home := macdnstest.Resolver{Servers: []string{"192.0.2.1", "192.0.2.2"}, Flags: 0x2}
	vpn := macdnstest.Resolver{Servers: []string{"198.51.100.53"}, Flags: 0x4002}
	for _, c := range []struct {
		name      string
		resolvers []macdnstest.Resolver
		scoped    []macdnstest.Resolver
		want      string
	}{
		{"the network's", []macdnstest.Resolver{home, mdns}, nil, "192.0.2.1:53"},
		{"a VPN's for every name comes first", []macdnstest.Resolver{vpn, home, mdns}, nil, "198.51.100.53:53"},
		{"one for a domain is passed over", []macdnstest.Resolver{corp, home}, nil, "192.0.2.1:53"},
		{"a scoped one is passed over", []macdnstest.Resolver{{Servers: []string{"192.0.2.9"}, Flags: macFlagScoped}, home}, nil, "192.0.2.1:53"},
		{"a resolver without servers is passed over", []macdnstest.Resolver{{}, home}, nil, "192.0.2.1:53"},
		{"the unspecified address is none", []macdnstest.Resolver{{Servers: []string{"0.0.0.0", "192.0.2.7"}}}, nil, "192.0.2.7:53"},
		{"a port of its own", []macdnstest.Resolver{{Servers: []string{"127.0.0.1"}, Port: 5353}}, nil, "127.0.0.1:5353"},
		{"a port in the address", []macdnstest.Resolver{{Servers: []string{"127.0.0.1"}, SAPort: 54}}, nil, "127.0.0.1:54"},
		{"IPv6", []macdnstest.Resolver{{Servers: []string{"2001:db8::53"}}}, nil, "[2001:db8::53]:53"},
		{"link-local IPv6 with its interface", []macdnstest.Resolver{{Servers: []string{"fe80::1%4"}}}, nil, "[fe80::1%en4]:53"},
		{"no network: only multicast DNS", []macdnstest.Resolver{mdns}, nil, ""},
		{"only scoped resolvers", []macdnstest.Resolver{mdns}, []macdnstest.Resolver{home}, ""},
		{"none at all", nil, nil, ""},
	} {
		got, err := Default(macdnstest.Config(c.resolvers, c.scoped), macdnstest.Base, macZone)
		if c.want == "" {
			if !errors.Is(err, ErrNone) {
				t.Errorf("%s: %v, %v; want %v", c.name, got, err, ErrNone)
			}
			continue
		}
		if err != nil || got != netip.MustParseAddrPort(c.want) {
			t.Errorf("%s: %v, %v; want %s", c.name, got, err, c.want)
		}
	}
}

// A block that is not laid out as this program knows it is an error and never a
// resolver outside what it says, however it is broken.
func TestBroken(t *testing.T) {
	good := macdnstest.Config([]macdnstest.Resolver{{Domain: "corp.example", Servers: []string{"10.9.9.9"}},
		{Servers: []string{"fe80::1%4", "192.0.2.1"}}}, nil)
	for n := range good {
		// A shorter block reads the same or not at all.
		if ap, err := Default(good[:n], macdnstest.Base, macZone); err == nil && ap != netip.MustParseAddrPort("[fe80::1%en4]:53") {
			t.Fatalf("cut to %d bytes: %v", n, ap)
		}
	}
	for _, c := range []struct {
		name string
		at   int
		v    uint32
	}{{"a negative count", 0, 0xffffffff}, {"a huge count", 0, 1 << 30}, {"a pointer before the block", 4, 16}, {"a pointer behind it", 4, macdnstest.Base&0xffffffff + 1<<20}} {
		b := append([]byte(nil), good...)
		binary.LittleEndian.PutUint32(b[c.at:], c.v)
		if ap, err := Default(b, macdnstest.Base, macZone); !errors.Is(err, ErrLayout) {
			t.Errorf("%s: %v, %v; want %v", c.name, ap, err, ErrLayout)
		}
	}
	r := rand.New(rand.NewPCG(1, 2))
	for range 200_000 {
		b := append([]byte(nil), good...)
		for range 1 + r.IntN(8) {
			b[r.IntN(len(b))] = byte(r.Uint32())
		}
		_, _ = Default(b, macdnstest.Base, macZone) // must not panic
	}
}

// ScopedResolvers gives each interface its own resolver, in the system's order,
// and leaves out what is not meant for every name.
func TestScopedResolvers(t *testing.T) {
	const scoped = macFlagScoped
	home := macdnstest.Resolver{Servers: []string{"192.0.2.1", "192.0.2.2"}, Index: 15, Flags: scoped}
	wifi := macdnstest.Resolver{Servers: []string{"192.0.2.129"}, Port: 5300, Index: 16, Flags: scoped}
	vpn := macdnstest.Resolver{Servers: []string{"198.51.100.53"}, Index: 22, Flags: scoped}
	for _, c := range []struct {
		name string
		in   []macdnstest.Resolver
		want string
	}{
		{"two lines and a VPN", []macdnstest.Resolver{home, wifi, vpn}, "15=192.0.2.1:53 16=192.0.2.129:5300 22=198.51.100.53:53"},
		{"the first of an interface", []macdnstest.Resolver{home, {Servers: []string{"192.0.2.7"}, Index: 15, Flags: scoped}}, "15=192.0.2.1:53"},
		{"one for a domain", []macdnstest.Resolver{{Domain: "corp.example", Servers: []string{"192.0.2.8"}, Index: 15, Flags: scoped}, wifi}, "16=192.0.2.129:5300"},
		{"no interface, not scoped, no server", []macdnstest.Resolver{{Servers: []string{"192.0.2.8"}, Flags: scoped}, {Servers: []string{"192.0.2.8"}, Index: 15}, {Index: 16, Flags: scoped}}, ""},
		{"none", nil, ""},
	} {
		// The resolvers for every program do not matter here.
		got, err := ScopedResolvers(macdnstest.Config([]macdnstest.Resolver{{Servers: []string{"203.0.113.9"}}}, c.in), macdnstest.Base, macZone)
		var s []string
		for _, r := range got {
			s = append(s, fmt.Sprintf("%d=%s", r.Index, r.Server))
		}
		if err != nil || strings.Join(s, " ") != c.want {
			t.Errorf("%s: %v, %v; want %s", c.name, s, err, c.want)
		}
	}
	good := macdnstest.Config(nil, []macdnstest.Resolver{home, wifi})
	for n := range good {
		if got, err := ScopedResolvers(good[:n], macdnstest.Base, macZone); err == nil && len(got) != 2 {
			t.Fatalf("%d of %d bytes: %v without an error", n, len(good), got)
		}
	}
}

// A name in a domain that has resolvers of its own is not asked of the default
// one.
func TestOwnResolver(t *testing.T) {
	b := macdnstest.Config([]macdnstest.Resolver{
		{Servers: []string{"192.0.2.1"}},
		{Domain: "corp.example", Servers: []string{"10.9.9.9"}},
		{Domain: "Dot.Example.", Servers: []string{"10.9.9.9"}},
		{Domain: "scoped.example", Servers: []string{"10.9.9.9"}, Flags: macFlagScoped},
	}, []macdnstest.Resolver{{Domain: "line.example", Servers: []string{"10.9.9.9"}, Flags: macFlagScoped}})
	for name, want := range map[string]bool{
		"corp.example": true, "corp.example.": true, "www.CORP.example.": true, "a.b.corp.example": true, "x.dot.example": true,
		"notcorp.example": false, "example": false, "www.example.com.": false, "corp.example.com": false,
		"x.scoped.example": false, "x.line.example": false, "": false, ".": false,
	} {
		if got, err := OwnResolver(b, macdnstest.Base, name); got != want || err != nil {
			t.Errorf("%q: %v, %v; want %v", name, got, err, want)
		}
	}
	for n := range b {
		if own, err := OwnResolver(b[:n], macdnstest.Base, "www.example.com"); own || err == nil && n < 24 {
			t.Fatalf("cut to %d bytes: %v, %v", n, own, err)
		}
	}
	r := rand.New(rand.NewPCG(3, 4))
	for range 200_000 {
		x := append([]byte(nil), b...)
		for range 1 + r.IntN(8) {
			x[r.IntN(len(x))] = byte(r.Uint32())
		}
		_, _ = OwnResolver(x, macdnstest.Base, "www.corp.example") // must not panic
	}
}

// Encrypted is true for settings of DNS over HTTPS or TLS and for a file that
// cannot be read, false for other settings and without a file.
func TestEncrypted(t *testing.T) {
	dir := t.TempDir()
	if Encrypted(filepath.Join(dir, "none")) {
		t.Error("no file counts as encrypted")
	}
	if !Encrypted(dir) {
		t.Error("a file that does not read counts as in the clear")
	}
	for text, want := range map[string]bool{"bplist00 NEConfiguration NEVPN": false, "bplist00 NEDNSOverHTTPSSettings": true, "x\x00NEDNSOverTLSSettings\x00": true} {
		file := filepath.Join(dir, "settings")
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := Encrypted(file); got != want {
			t.Errorf("%q: %v, want %v", text, got, want)
		}
	}
}
