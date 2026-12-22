//go:build linux

package netlab

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Require fails the test unless the container was started for netlab
// (CMT_NETLAB=1). The tests that use netlab are built only with -tags netlab:
// the plain runs do not compile them, so no run skips them.
func Require(t testing.TB) {
	t.Helper()
	if os.Getenv("CMT_NETLAB") != "1" {
		t.Fatal("netlab: CMT_NETLAB is not 1: run the tests built with -tags netlab in a privileged container started with CMT_NETLAB=1")
	}
}

const lockPath = "/tmp/cmt-netlab.lock"

// Lock holds an exclusive lock across all test processes in the container
// until the test ends.
func Lock(t testing.TB) {
	t.Helper()
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		f.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		f.Close()
	})
}

func run(t testing.TB, args ...string) {
	t.Helper()
	out, err := exec.Command(args[0], args[1:]...).CombinedOutput()
	if err != nil {
		t.Fatalf("netlab: %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}

// runQuiet ignores failures (cleanup of leftovers).
func runQuiet(args ...string) { _ = exec.Command(args[0], args[1:]...).Run() }

func ms(d time.Duration) string { return fmt.Sprintf("%dus", d.Microseconds()) }

// DelayPorts adds d to every IPv4 loopback packet whose source or
// destination port is one of ports. A request and its answer each cross the
// loopback once, so a round trip grows by 2·d. Removed when the test ends.
func DelayPorts(t testing.TB, d time.Duration, ports ...int) {
	t.Helper()
	Require(t)
	Lock(t)
	runQuiet("tc", "qdisc", "del", "dev", "lo", "root")
	run(t, "tc", "qdisc", "add", "dev", "lo", "root", "handle", "1:", "prio", "bands", "4")
	run(t, "tc", "qdisc", "add", "dev", "lo", "parent", "1:4", "handle", "40:", "netem", "delay", ms(d))
	for _, p := range ports {
		for _, dir := range []string{"dport", "sport"} {
			run(t, "tc", "filter", "add", "dev", "lo", "parent", "1:", "protocol", "ip", "prio", "1",
				"u32", "match", "ip", dir, fmt.Sprint(p), "0xffff", "flowid", "1:4")
		}
	}
	t.Cleanup(func() { runQuiet("tc", "qdisc", "del", "dev", "lo", "root") })
}

// Chain is a line of routers between this network namespace (the client)
// and a target: client → r1 → … → rN → target. Hop i (1-based) answers
// from Routers[i-1]; the target is hop N+1.
type Chain struct {
	Routers  []netip.Addr
	Target   netip.Addr
	Routers6 []netip.Addr // empty when IPv6 could not be enabled
	Target6  netip.Addr   // zero when IPv6 could not be enabled
}

// icmpBudget lifts the ICMP error budget of each namespace (v1.5). A
// router's Time Exceeded and the target's port unreachable, IPv4 and IPv6
// alike, are limited twice: per destination (icmp_ratelimit,
// net.ipv6.icmp.ratelimit, set to 0 here before), and first by the
// namespace's global token bucket, icmp_global_allow (net/ipv4/icmp.c),
// which icmp_ratelimit does not switch off: icmp_msgs_burst (50) credits,
// each message taking 0 to 2 of them at random, refilled at icmp_msgs_per_sec
// (1000) but only once 20 ms have passed since the last refill. Since Linux
// 6.12 the two settings and the bucket are per namespace (netns_ipv4;
// ipv4_net_table in sysctl_net_ipv4.c), so lifting them here touches nothing on
// the host. A burst of traces could drain the target's 50:
// TestTraceThroughRouters lost both answers of the target's hop once on a CI
// host with kernel 6.12.118. On a kernel where they are global (before 6.12)
// the files are not in the namespace, the budget cannot be lifted, and
// checkICMPLimits fails the test rather than let the old losses come back.
//
// A lifted budget still starts empty: icmp_sk_init never sets
// icmp_global_credit or icmp_global_stamp, so a new namespace has 0 and 0,
// and its first error refills the bucket. Two errors at once on two CPUs can
// lose one there: the first swaps in the new stamp (cmpxchg) and only then
// adds the credit, and the second, reading credit 0 and the new stamp in
// between, sees less than 20 ms since the refill and is held back
// (OutRateLimitGlobal). Once refilled the credit stays near icmpBudget.
// TestTraceThroughRoutersRepeated lost one of the target's answers so on the
// same host (round 0, UDP, the target's first errors). So NewChain makes each
// namespace send its first error alone (warmICMPBudget), and the test checks
// at its end that no namespace held anything back (checkICMPRateLimited).
const icmpBudget = "1000000"

// warmPort is a UDP port nothing listens on in netlab's namespaces: a
// datagram to it draws a port unreachable (warmICMPBudget).
const warmPort = 9

// warmICMPBudget makes each namespace whose address is in addrs (a router's,
// the target's) send its first ICMP error alone, before the test: one UDP
// datagram from the client to a closed port of that address, and the port
// unreachable it draws back, one namespace after the other. It comes in over
// a veth: an error the kernel sends for a packet that came in on the loopback
// does not touch the budget (icmp_send, icmp6_send). IPv4 and IPv6 errors
// share the namespace's bucket, so one IPv4 error starts it for both.
func warmICMPBudget(t testing.TB, addrs []netip.Addr) {
	t.Helper()
	for _, a := range addrs {
		if err := warmOne(a); err != nil {
			t.Fatalf("netlab: no ICMP port unreachable from %s in 5 tries, its ICMP error budget is not started: %v", a, err)
		}
	}
}

// warmOne sends one datagram to a's warmPort until the port unreachable comes
// back (ECONNREFUSED on the connected socket), 5 tries of 1 s at most.
func warmOne(a netip.Addr) error {
	err := errors.New("no try")
	for range 5 {
		var c *net.UDPConn
		if c, err = net.DialUDP("udp", nil, net.UDPAddrFromAddrPort(netip.AddrPortFrom(a, warmPort))); err != nil {
			return err
		}
		if _, err = c.Write([]byte("netlab: start the ICMP error budget")); err == nil {
			_ = c.SetReadDeadline(time.Now().Add(time.Second))
			_, err = c.Read(make([]byte, 64))
		}
		c.Close()
		if errors.Is(err, syscall.ECONNREFUSED) {
			return nil
		}
	}
	return err
}

// checkICMPLimits reads back the ICMP limits of namespace ns, logs them and
// fails the test unless each one the namespace has holds what NewChain set.
// The budget's two settings must be there: they are per namespace from Linux
// 6.12 on; on an older kernel netlab cannot lift the budget and the test stops
// with that reason. The IPv6 limit is missing only without IPv6, which NewChain
// allows.
func checkICMPLimits(t testing.TB, ns string) {
	t.Helper()
	kernelOut, _ := exec.Command("uname", "-r").Output()
	kernel := strings.TrimSpace(string(kernelOut))
	var got []string
	for _, l := range []struct {
		file, want string
		needed     bool
	}{
		{"/proc/sys/net/ipv4/icmp_ratelimit", "0", true},
		{"/proc/sys/net/ipv6/icmp/ratelimit", "0", false},
		{"/proc/sys/net/ipv4/icmp_msgs_per_sec", icmpBudget, true},
		{"/proc/sys/net/ipv4/icmp_msgs_burst", icmpBudget, true},
	} {
		out, err := exec.Command("ip", "netns", "exec", ns, "cat", l.file).Output()
		if err != nil {
			if l.needed {
				t.Fatalf("netlab: %s: %s is not in the namespace (kernel %s): netlab needs Linux 6.12 or later, where"+
					" icmp_msgs_per_sec and icmp_msgs_burst became per namespace, to lift the ICMP error budget (icmpBudget)",
					ns, l.file, kernel)
			}
			got = append(got, l.file+": not in the namespace (no IPv6)")
			continue
		}
		v := strings.TrimSpace(string(out))
		got = append(got, l.file+"="+v)
		if v != l.want {
			t.Fatalf("netlab: %s: %s is %s after setting it to %s", ns, l.file, v, l.want)
		}
	}
	t.Logf("netlab: %s (kernel %s): %s", ns, kernel, strings.Join(got, ", "))
}

// checkICMPRateLimited logs how many ICMP messages namespace ns did not send
// because of the global budget and of the per-destination limit
// (/proc/net/snmp Icmp OutRateLimitGlobal, OutRateLimitHost, which count
// IPv6 errors too), and fails the test unless both are 0: with the budget
// lifted and started (icmpBudget, warmICMPBudget) no answer may be held back.
func checkICMPRateLimited(t testing.TB, ns string) {
	out, err := exec.Command("ip", "netns", "exec", ns, "cat", "/proc/net/snmp").Output()
	if err != nil {
		t.Errorf("netlab: %s: /proc/net/snmp: %v", ns, err)
		return
	}
	var names, values []string
	for _, line := range strings.Split(string(out), "\n") {
		if f := strings.Fields(line); len(f) > 1 && f[0] == "Icmp:" {
			if names == nil {
				names = f[1:]
			} else {
				values = f[1:]
			}
		}
	}
	var got []string
	held := false
	for i, name := range names {
		if strings.HasPrefix(name, "OutRateLimit") && i < len(values) {
			got = append(got, name+"="+values[i])
			held = held || values[i] != "0"
		}
	}
	if len(got) == 0 {
		t.Errorf("netlab: %s: no OutRateLimit counters in /proc/net/snmp", ns)
		return
	}
	t.Logf("netlab: %s held back: %s", ns, strings.Join(got, ", "))
	if held {
		t.Errorf("netlab: %s held back ICMP messages (%s): an answer the test waited for may be missing", ns, strings.Join(got, ", "))
	}
}

func nsName(i, n int) string {
	if i == n+1 {
		return "cmtl-t"
	}
	return fmt.Sprintf("cmtl-r%d", i)
}

// mac is the fixed hardware address of end (1 = left, 2 = right) of link k.
func mac(k, end int) string { return fmt.Sprintf("02:00:00:31:%02x:%02x", k, end) }

// NewChain builds a chain of n routers (1 ≤ n ≤ 8). delay is added in each
// direction on the client ↔ r1 link, so every hop's RTT grows by 2·delay.
// Link k (0 = client side) uses 10.231.k.0/24 and fd31:0:0:k::/64; its left
// end is .1/::1 and its right end .2/::2.
func NewChain(t testing.TB, n int, delay time.Duration) *Chain {
	t.Helper()
	Require(t)
	Lock(t)
	if n < 1 || n > 8 {
		t.Fatalf("netlab: %d routers", n)
	}
	cleanup := func() {
		for i := 1; i <= n+1; i++ {
			runQuiet("ip", "netns", "del", nsName(i, n))
		}
		for k := 0; k <= 9; k++ {
			runQuiet("ip", "link", "del", fmt.Sprintf("cmtl%da", k))
		}
		runQuiet("ip", "route", "del", "10.231.0.0/16")
		runQuiet("ip", "-6", "route", "del", "fd31::/48")
	}
	cleanup() // leftovers of a crashed run
	t.Cleanup(cleanup)

	v6 := enableIPv6()
	in := func(ns string, args ...string) {
		t.Helper()
		if ns == "" {
			run(t, args...)
			return
		}
		run(t, append([]string{"ip", "netns", "exec", ns}, args...)...)
	}
	for i := 1; i <= n+1; i++ {
		ns := nsName(i, n)
		run(t, "ip", "netns", "add", ns)
		in(ns, "ip", "link", "set", "lo", "up")
		in(ns, "sh", "-c", "echo 1 > /proc/sys/net/ipv4/ip_forward; echo 0 > /proc/sys/net/ipv4/icmp_ratelimit;"+
			" echo 0 > /proc/sys/net/ipv4/conf/all/rp_filter; echo 0 > /proc/sys/net/ipv4/conf/default/rp_filter;"+
			" echo 0 > /proc/sys/net/ipv6/conf/all/disable_ipv6 2>/dev/null; echo 1 > /proc/sys/net/ipv6/conf/all/forwarding 2>/dev/null;"+
			" echo 0 > /proc/sys/net/ipv6/icmp/ratelimit 2>/dev/null;"+
			" echo "+icmpBudget+" > /proc/sys/net/ipv4/icmp_msgs_per_sec 2>/dev/null; echo "+icmpBudget+" > /proc/sys/net/ipv4/icmp_msgs_burst 2>/dev/null; true")
		checkICMPLimits(t, ns)
	}
	// Registered after cleanup, so it runs first, while the namespaces exist.
	t.Cleanup(func() {
		for i := 1; i <= n+1; i++ {
			checkICMPRateLimited(t, nsName(i, n))
		}
	})
	c := &Chain{}
	for k := 0; k <= n; k++ { // link k joins left (client or r_k) and right (r_{k+1} or target)
		left, right := "", nsName(k+1, n)
		if k > 0 {
			left = nsName(k, n)
		}
		a, b := fmt.Sprintf("cmtl%da", k), fmt.Sprintf("cmtl%db", k)
		run(t, "ip", "link", "add", a, "address", mac(k, 1), "type", "veth", "peer", "name", b, "address", mac(k, 2))
		if left != "" {
			run(t, "ip", "link", "set", a, "netns", left)
		}
		run(t, "ip", "link", "set", b, "netns", right)
		in(left, "ip", "addr", "add", fmt.Sprintf("10.231.%d.1/24", k), "dev", a)
		in(right, "ip", "addr", "add", fmt.Sprintf("10.231.%d.2/24", k), "dev", b)
		if v6 {
			in(left, "ip", "-6", "addr", "add", fmt.Sprintf("fd31:0:0:%d::1/64", k), "dev", a, "nodad")
			in(right, "ip", "-6", "addr", "add", fmt.Sprintf("fd31:0:0:%d::2/64", k), "dev", b, "nodad")
			// No DAD on the link-local addresses: while one is tentative the kernel
			// cannot send neighbour solicitations and retries every second, so the
			// first IPv6 packets over the link would be held back by up to 2 s.
			in(left, "sh", "-c", "echo 0 > /proc/sys/net/ipv6/conf/"+a+"/accept_dad")
			in(right, "sh", "-c", "echo 0 > /proc/sys/net/ipv6/conf/"+b+"/accept_dad")
		}
		in(left, "ip", "link", "set", a, "up")
		in(right, "ip", "link", "set", b, "up")
		if k == 0 {
			// Permanent neighbour entries across the delayed link: otherwise the
			// first packet pays for ARP / neighbour discovery, an extra round trip.
			in(left, "ip", "neigh", "replace", "10.231.0.2", "lladdr", mac(0, 2), "dev", a, "nud", "permanent")
			in(right, "ip", "neigh", "replace", "10.231.0.1", "lladdr", mac(0, 1), "dev", b, "nud", "permanent")
			if v6 {
				in(left, "ip", "-6", "neigh", "replace", "fd31:0:0:0::2", "lladdr", mac(0, 2), "dev", a, "nud", "permanent")
				in(right, "ip", "-6", "neigh", "replace", "fd31:0:0:0::1", "lladdr", mac(0, 1), "dev", b, "nud", "permanent")
			}
		}
		if k == 0 && delay > 0 {
			in(left, "tc", "qdisc", "add", "dev", a, "root", "netem", "delay", ms(delay))
			in(right, "tc", "qdisc", "add", "dev", b, "root", "netem", "delay", ms(delay))
		}
		if k < n {
			c.Routers = append(c.Routers, netip.MustParseAddr(fmt.Sprintf("10.231.%d.2", k)))
			if v6 {
				c.Routers6 = append(c.Routers6, netip.MustParseAddr(fmt.Sprintf("fd31:0:0:%d::2", k)))
			}
		}
	}
	c.Target = netip.MustParseAddr(fmt.Sprintf("10.231.%d.2", n))
	run(t, "ip", "route", "add", "10.231.0.0/16", "via", "10.231.0.2")
	if v6 {
		c.Target6 = netip.MustParseAddr(fmt.Sprintf("fd31:0:0:%d::2", n))
		run(t, "ip", "-6", "route", "add", "fd31::/48", "via", "fd31:0:0:0::2")
	}
	for i := 1; i <= n; i++ { // router i: left link i-1, right link i
		ns := nsName(i, n)
		if i >= 2 {
			in(ns, "ip", "route", "add", "10.231.0.0/24", "via", fmt.Sprintf("10.231.%d.1", i-1))
			if v6 {
				in(ns, "ip", "-6", "route", "add", "fd31:0:0:0::/64", "via", fmt.Sprintf("fd31:0:0:%d::1", i-1))
			}
		}
		if i <= n-1 {
			in(ns, "ip", "route", "add", fmt.Sprintf("10.231.%d.0/24", n), "via", fmt.Sprintf("10.231.%d.2", i))
			if v6 {
				in(ns, "ip", "-6", "route", "add", fmt.Sprintf("fd31:0:0:%d::/64", n), "via", fmt.Sprintf("fd31:0:0:%d::2", i))
			}
		}
	}
	tns := nsName(n+1, n)
	in(tns, "ip", "route", "add", "default", "via", fmt.Sprintf("10.231.%d.1", n))
	if v6 {
		in(tns, "ip", "-6", "route", "add", "default", "via", fmt.Sprintf("fd31:0:0:%d::1", n))
	}
	warmICMPBudget(t, append(append([]netip.Addr{}, c.Routers...), c.Target)) // one address in each namespace
	return c
}

// enableIPv6 turns IPv6 on in this namespace (Docker turns it off when the
// network has no IPv6) and reports whether it worked.
func enableIPv6() bool {
	for _, p := range []string{"/proc/sys/net/ipv6/conf/all/disable_ipv6", "/proc/sys/net/ipv6/conf/default/disable_ipv6"} {
		if err := os.WriteFile(p, []byte("0"), 0o644); err != nil {
			return false
		}
	}
	return true
}
