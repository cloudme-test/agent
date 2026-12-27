//go:build cmt_android

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"

	"go.cloud.me/test-agent/nameservers"
	"go.cloud.me/test-agent/netguard"
	"go.cloud.me/test-agent/probe"
	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/androidnet"
	"go.cloud.me/test-agent/runtime/awake"
)

// androidRuntime is what the agent keeps of a phone's setup: the network
// monitor (built with the cmt_android tag only; androidsetup_stub.go otherwise).
type androidRuntime = androidnet.Monitor

// startAndroid sets the agent up for a rooted phone (v1.5), before anything
// resolves a name: Android has no /etc/resolv.conf, so the standard library's
// resolver (the center, the gateways, upgrade downloads) is steered to the
// default network's resolvers that it can reach, which the returned Monitor
// keeps up to date, with the public fallback when the network names none or
// every one of them failed lately (for the control plane only). It also reads
// whether the build is an emulator (nil when the properties cannot be read:
// then hello says nothing).
func startAndroid(ctx context.Context, log *slog.Logger) (*androidnet.Monitor, *bool) {
	m := androidnet.New(androidnet.Options{Log: log})
	_ = m.Refresh(ctx) // logged by the Monitor
	m.SteerResolver(net.DefaultResolver, androidnet.PublicFallback)
	go m.Run(ctx)
	p, err := androidnet.ReadProps(ctx)
	if err != nil {
		log.Warn("cannot read the Android properties; hello will not say whether this is an emulator", "err", err)
		return m, nil
	}
	emu := androidnet.Emulator(p)
	if emu {
		log.Warn("this Android build describes itself as an emulator; the center only records that: the node's type and rate follow the class of the network (ASN) of its address, as for every node")
	}
	return m, &emu
}

// androidServers is ownServers on a phone. The servers are those of its default network
// that can be reached; nothing wakes the phone for a check. The program's own lookups go to
// the public fallback as before (Monitor.SteerOwn), a test's never do.
func androidServers(m *androidnet.Monitor, o nameservers.Options) *nameservers.Keeper {
	o.Lookups, o.NoTimer, o.Heard, o.TimedOut = m.Servers, true, m.Heard, m.Invalidate
	k := nameservers.New(o)
	m.SteerOwn(net.DefaultResolver, k.Dial)
	m.OnChange(k.Changed)
	return k
}

// androidNetType is hello's net_type on a phone: the transport of the default
// network when the session starts; other when it is unknown. nil (no field)
// off the android platform.
func androidNetType(m *androidnet.Monitor) func() string {
	if m == nil {
		return nil
	}
	return func() string {
		if n, ok := m.Current(); ok {
			return n.Transport
		}
		return proto.NetOther
	}
}

// androidNetID names the network the phone is on, for caps.Watch: another network
// may do other things. "" while it has none or Android's answer cannot be read. nil
// off the android platform.
func androidNetID(m *androidnet.Monitor) func() string {
	if m == nil {
		return nil
	}
	return func() string {
		if n, ok := m.Current(); ok {
			return n.Transport + " " + n.Interface
		}
		return ""
	}
}

// androidAwake is what keeps a phone's node online while the phone sleeps
// (package awake). nil, and the node goes offline then: off the android
// platform; when the owner does not want it (the module sets
// CMT_PHONE_AWAKE=0 for WAKELOCK=off); when the phone does not let the agent.
func androidAwake(m *androidnet.Monitor, getenv func(string) string, log *slog.Logger) awake.Keeper {
	if m == nil {
		return nil
	}
	if getenv("CMT_PHONE_AWAKE") == "0" {
		log.Info("the node goes offline while the phone sleeps (WAKELOCK=off)")
		return nil
	}
	p, err := awake.NewPhone(log)
	if err != nil {
		log.Warn("cannot wake the phone; the node goes offline while the phone sleeps", "err", err)
		return nil
	}
	return p
}

// androidProbeOptions are the measurement executor's options on a phone (the
// zero Options elsewhere):
//   - names are resolved by the default network's resolvers, with no fallback
//     (androidServers): a measurement never uses a resolver the phone's network
//     did not name;
//   - the system resolver of a DNS task is the network's first routable one
//     that has not failed lately (Monitor.SystemDNS; netguard still exempts
//     exactly that address);
//   - the node's networks come from every routing table (Android keeps each
//     network's routes in a table of its own) and include the network's
//     NAT64 prefix, whose embedded IPv4 addresses then get every IPv4 check.
func androidProbeOptions(m *androidnet.Monitor) probe.Options {
	if m == nil {
		return probe.Options{}
	}
	return probe.Options{
		SystemDNS: m.SystemDNS,
		LocalNets: func() (netguard.LocalNets, error) {
			ln, err := netguard.SystemLocalNetsAllTables()
			if err != nil {
				return ln, err
			}
			if n, ok := m.Current(); ok && n.NAT64.IsValid() {
				ln.NAT64 = append(ln.NAT64, n.NAT64)
			}
			return ln, nil
		},
	}
}

// netinfoWith is `cloudme-test-agent netinfo` with the dumpsys runner given:
// the Magisk module's supervisor asks it which network the phone is on (it
// runs the agent on mobile data only). It prints one line, without
// addresses, and returns 0; or "transport=none" and 3 when the phone has no
// default network; or 4 when Android's answer cannot be read (the reason goes
// to stderr). The line counts the network's resolvers (dns) and those the
// agent uses (dns_routable), and says whether the phone uses
// private DNS on the network now (private_dns, Network.PrivateDNSMode: not
// the setting), which the agent does not follow.
func netinfoWith(dumpsys func(context.Context) ([]byte, error), stdout, stderr io.Writer) int {
	m := androidnet.New(androidnet.Options{Dumpsys: dumpsys})
	err := m.Refresh(context.Background())
	switch {
	case errors.Is(err, androidnet.ErrNoDefault):
		fmt.Fprintln(stdout, "transport=none")
		return exitNoNetwork
	case err != nil:
		fmt.Fprintln(stderr, err)
		return exitUnreadable
	}
	n, _ := m.Current()
	nat64 := "no"
	if n.NAT64.IsValid() {
		nat64 = "yes"
	}
	fmt.Fprintf(stdout, "transport=%s interface=%s dns=%d dns_routable=%d nat64=%s private_dns=%s\n",
		n.Transport, n.Interface, len(n.DNS), len(n.Routable), nat64, n.PrivateDNSMode())
	return exitOK
}
