//go:build linux

package netguard

import (
	"net"
	"net/netip"
	"slices"
	"testing"
)

// TestSystemLocalNets runs in the CI container: its eth0 subnet and its
// default gateway (the Docker bridge) must be found and blocked.
func TestSystemLocalNets(t *testing.T) {
	ln, err := SystemLocalNets()
	if err != nil {
		t.Fatal(err)
	}
	if len(ln.Gateways) == 0 {
		t.Fatal("no gateway found in /proc/net/route")
	}
	ifAddrs, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range ifAddrs {
		ipn := a.(*net.IPNet)
		ip, _ := netip.AddrFromSlice(ipn.IP)
		ip = ip.Unmap()
		found := false
		for _, p := range ln.Prefixes {
			if p.Contains(ip) {
				found = true
			}
		}
		if !found {
			t.Errorf("interface address %s not covered by %v", ip, ln.Prefixes)
		}
		if !slices.Contains(ln.Addrs, ip) {
			t.Errorf("interface address %s not in %v", ip, ln.Addrs)
		}
	}
	g, err := New(Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, gw := range ln.Gateways {
		if err := g.Check(gw.WithZone("")); err == nil {
			t.Errorf("gateway %s allowed", gw)
		}
	}
}
