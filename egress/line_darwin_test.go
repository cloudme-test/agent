package egress

import (
	"context"
	"encoding/binary"
	"net"
	"net/netip"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

// TestFindLine compares the line with what the system's own programs say: the
// interface has a default route of its own, and its resolver is the one scutil
// lists for it.
func TestFindLine(t *testing.T) {
	l, err := findLine("")
	if err != nil {
		t.Skipf("this Mac has no line: %v", err)
	}
	t.Logf("%s (%d), IPv4 %v, IPv6 %v, resolver known: %v %s", l.Name, l.Index, l.V4, l.V6, l.Resolver.IsValid(), l.ResolverNote)
	if l.V4 {
		out, err := exec.Command("/sbin/route", "-n", "get", "-ifscope", l.Name, "default").Output()
		if err != nil || !strings.Contains(string(out), "interface: "+l.Name) {
			t.Errorf("route: %v %s", err, out)
		}
	}
	out, err := exec.Command("/usr/sbin/scutil", "--dns").Output()
	if err != nil {
		t.Fatal(err)
	}
	_, scoped, _ := strings.Cut(string(out), "for scoped queries")
	want := ""
	for _, r := range strings.Split(scoped, "resolver #") {
		if strings.Contains(r, "("+l.Name+")") {
			if m := regexp.MustCompile(`nameserver\[0\] : (\S+)`).FindStringSubmatch(r); m != nil {
				want = m[1]
			}
			break
		}
	}
	if l.Resolver.IsValid() && l.Resolver.Addr().String() != want {
		t.Errorf("resolver %v, scutil says %q", l.Resolver.Addr(), want)
	}
	if !l.Resolver.IsValid() && want != "" && !netip.MustParseAddr(want).IsLoopback() {
		t.Errorf("no resolver, scutil says %q", want)
	}
	if _, err := findLine("en99"); err == nil {
		t.Error("an interface that is not there is a line")
	}
	if _, err := findLine("lo0"); err == nil {
		t.Error("the loopback interface is a line")
	}
}

// TestSocketsAreBound: what the package gives is bound to the line's interface,
// for both families, and nothing is without the option.
func TestSocketsAreBound(t *testing.T) {
	index := func(rc syscall.RawConn, v6 bool) (n int) {
		t.Helper()
		if err := rc.Control(func(fd uintptr) {
			var err error
			if v6 {
				n, err = unix.GetsockoptInt(int(fd), unix.IPPROTO_IPV6, unix.IPV6_BOUND_IF)
			} else {
				n, err = unix.GetsockoptInt(int(fd), unix.IPPROTO_IP, unix.IP_BOUND_IF)
			}
			if err != nil {
				t.Error(err)
			}
		}); err != nil {
			t.Error(err)
		}
		return n
	}
	try := func() (got []int) {
		for _, network := range []string{"tcp4", "udp4", "udp6"} {
			d := Dialer(nil)
			ctl := d.Control
			d.Control = func(network, address string, rc syscall.RawConn) error {
				if ctl != nil {
					if err := ctl(network, address, rc); err != nil {
						return err
					}
				}
				got = append(got, index(rc, strings.HasSuffix(network, "6")))
				return syscall.ECANCELED // nothing is sent
			}
			at := "203.0.113.5:9"
			if network == "udp6" {
				at = "[2001:db8::5]:9"
			}
			if c, err := d.DialContext(context.Background(), network, at); err == nil {
				c.Close()
				t.Errorf("%s: connected", network)
			}
		}
		c, err := ListenUDP(context.Background(), "udp4") // QUIC's
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		rc, err := c.SyscallConn()
		if err != nil {
			t.Fatal(err)
		}
		return append(got, index(rc, false))
	}
	if got := try(); !slices.Equal(got, []int{0, 0, 0, 0}) {
		t.Errorf("without the option sockets are bound: %v", got)
	}
	if err := Use("1", nil); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { current.Store(nil) })
	l, err := Current()
	if err != nil {
		t.Skip(err)
	}
	if got := try(); !slices.Equal(got, []int{l.Index, l.Index, l.Index, l.Index}) {
		t.Errorf("bound to %v, want %d each", got, l.Index)
	}
	if ifi, err := net.InterfaceByIndex(l.Index); err != nil || ifi.Name != l.Name {
		t.Errorf("interface %d is %v (%v), not %s", l.Index, ifi, err, l.Name)
	}
}

// Another network shows in its address alone: only what the route socket says about
// addresses of Ethernet and Wi-Fi counts.
func TestAddressChange(t *testing.T) {
	name := func(i uint32) string { return map[uint32]string{15: "en0", 22: "utun4"}[i] }
	msg := func(typ byte, index uint16) []byte {
		b := make([]byte, 20)
		b[3] = typ
		binary.LittleEndian.PutUint16(b[12:], index)
		return b
	}
	for _, c := range []struct {
		what string
		b    []byte
		want bool
	}{
		{"a new address of en0", msg(unix.RTM_NEWADDR, 15), true},
		{"one it lost", msg(unix.RTM_DELADDR, 15), true},
		{"a VPN's", msg(unix.RTM_NEWADDR, 22), false},
		{"an interface nobody knows", msg(unix.RTM_NEWADDR, 99), false},
		{"a route", msg(unix.RTM_ADD, 15), false},
		{"cut short", msg(unix.RTM_NEWADDR, 15)[:13], false},
		{"nothing", nil, false},
	} {
		if got := addressChange(c.b, name); got != c.want {
			t.Errorf("%s: %v", c.what, got)
		}
	}
	before := NetworkID()
	addressChanges.Add(1)
	if NetworkID() == before {
		t.Error("the same network after a change of address")
	}
}
