// Package netguardtest helps tests that must reach local test servers through
// the real node-side checks. Never import it from non-test code.
package netguardtest

import (
	"net"
	"net/netip"
	"runtime"
	"testing"

	"go.cloud.me/test-agent/netguard"
)

type allow struct {
	inner netguard.Checker
	addrs []netip.Addr
}

func (a allow) Check(ip netip.Addr) error {
	for _, x := range a.addrs {
		if x == ip {
			return nil
		}
	}
	return a.inner.Check(ip)
}

// OwnNetwork forwards to inner when it knows the node's networks
// (netguard.OwnNetworker), so that Resolve treats them as the agent does.
func (a allow) OwnNetwork(ip netip.Addr) bool {
	o, ok := a.inner.(netguard.OwnNetworker)
	return ok && o.OwnNetwork(ip)
}

// ClassifyAnswer forwards to inner in the same way (netguard.AnswerClassifier).
func (a allow) ClassifyAnswer(ip netip.Addr) netguard.AnswerClass {
	return netguard.AnswerClassOf(a.inner, ip)
}

// Allow permits exactly addrs and asks inner about every other address. Only
// tests widen the guard like this; the agent itself has one narrow exception,
// netguard.SystemResolverDialer.
func Allow(inner netguard.Checker, addrs ...netip.Addr) netguard.Checker {
	return allow{inner: inner, addrs: addrs}
}

// Guard returns a real Guard with the given blocklist and with fixed local
// networks (none unless given), so results do not depend on the test host.
func Guard(t testing.TB, local netguard.LocalNets, blocked ...string) *netguard.Guard {
	t.Helper()
	g, err := netguard.New(netguard.Options{
		BlockedCIDRs: blocked,
		LocalNets:    func() (netguard.LocalNets, error) { return local, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	return g
}

// Loopback is a Guard (no blocklist, no local networks) that additionally
// allows exactly the given addresses, typically the test server's 127.0.0.1.
func Loopback(t testing.TB, addrs ...netip.Addr) netguard.Checker {
	t.Helper()
	return Allow(Guard(t, netguard.LocalNets{}), addrs...)
}

// NeedLoopback skips the test on a Mac without the loopback addresses ips. Linux
// answers on all of 127.0.0.0/8, macOS on 127.0.0.1 alone until root adds the
// others: ifconfig lo0 alias 127.0.0.2.
func NeedLoopback(t testing.TB, ips ...string) {
	t.Helper()
	if runtime.GOOS != "darwin" {
		return
	}
	for _, ip := range ips {
		c, err := net.ListenPacket("udp", net.JoinHostPort(ip, "0"))
		if err != nil {
			t.Skipf("this Mac has no %s (ifconfig lo0 alias %s): %v", ip, ip, err)
		}
		c.Close()
	}
}
