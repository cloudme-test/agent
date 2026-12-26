package encdnsprobe

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"testing"
	"time"

	"github.com/miekg/dns"

	"go.cloud.me/test-agent/internal/testcert"
	"go.cloud.me/test-agent/netguard"
	"go.cloud.me/test-agent/netguard/netguardtest"
	"go.cloud.me/test-agent/proto"
)

// answers is a resolver that gives each name a fixed answer (every address
// at once, in order) or a fixed error.
type answers map[string]struct {
	addrs []string
	err   error
}

func (a answers) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	x, ok := a[host]
	if !ok {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	if x.err != nil {
		return nil, x.err
	}
	var out []netip.Addr
	for _, s := range x.addrs {
		out = append(out, netip.MustParseAddr(s))
	}
	return out, nil
}

func addrs(s ...string) struct {
	addrs []string
	err   error
} {
	return struct {
		addrs []string
		err   error
	}{addrs: s}
}

func lookupErr(err error) struct {
	addrs []string
	err   error
} {
	return struct {
		addrs []string
		err   error
	}{err: err}
}

// bootstrapNames are the lookups of TestBootstrapFailed and what they say.
var bootstrapNames = answers{
	"private.test": addrs("10.0.0.1"),
	"loop.test":    addrs("127.0.0.53"),
	"zero.test":    addrs("0.0.0.0"),
	"ula.test":     addrs("fd00::53"),
	"mixed.test":   addrs("93.184.215.14", "192.168.1.1"),
	"fake.test":    addrs("198.18.0.7"),
	"fake6.test":   addrs("64:ff9b:1::a00:1"),
	"fakemix.test": addrs("10.0.0.1", "198.19.1.1"),
	"listed.test":  addrs("93.184.215.14"),
	// v1.3.1: answers in the node's own networks only (the ones a resolver's server in the node's hosting network
	// gives; with another address the target is tested there, TestBootstrapOwnNetworkLeftOut).
	"ownonly.test":      addrs("2a0d:1111:100:d0::89f:9001"), // the node's own IPv6 /64 (on-link, and listed by the center)
	"onlink.test":       addrs("45.66.140.9"),                // in an on-link network of the node
	"gateway.test":      addrs("45.67.89.1"),                 // the node's gateway
	"privown.test":      addrs("2a0d:1111:100:d0::53", "10.0.0.1"),
	"ownpolicy.test":    addrs("2a0d:1111:100:d0::53", "93.184.215.14"), // with a policy entry: refused as a whole
	"nextpolicy.test":   addrs("45.66.138.50"),                          // a policy entry in an on-link network of the node
	"nat64private.test": addrs("2a0d:1111:6464::c0a8:101"),              // 192.168.1.1, in the node's own LAN, inside its NAT64 prefix
	"nat64fake.test":    addrs("2a0d:1111:6464::c612:7"),                // 198.18.0.7
	"nx.test":           lookupErr(&net.DNSError{Err: "no such host", IsNotFound: true}),
	"servfail.test":     lookupErr(&net.DNSError{Err: "server misbehaving", IsTemporary: true}),
	"slow.test":         lookupErr(&net.DNSError{Err: "i/o timeout", IsTimeout: true, IsTemporary: true}),
	"broken.test":       lookupErr(&net.DNSError{Err: "no answer from DNS server"}),
	"local.test":        lookupErr(&netguard.BlockedError{Host: "local.test", Reason: netguard.ReasonLocalName}),
}

// TestBootstrapFailed: a lookup of the resolver's name that failed, or whose
// answer the guard refused, is reported with its class: the server without an
// address, the lookup's time, no addresses. From v1.3.1 an answer whose
// addresses all lie in the node's own networks (an on-link network, which
// holds its own IPv6 /64, the gateway) is refused_local, with the answer's
// addresses (public ones, the resolver's). A public address the center's
// policy entries refuse, other lookup errors and an IP literal stay without
// data, as before.
func TestBootstrapFailed(t *testing.T) {
	own := netguard.LocalNets{Prefixes: []netip.Prefix{netip.MustParsePrefix("45.66.136.0/21"), netip.MustParsePrefix("2a0d:1111:100:d0::/64"), netip.MustParsePrefix("192.168.1.0/24")},
		Gateways: []netip.Addr{netip.MustParseAddr("45.67.89.1")}, Addrs: []netip.Addr{netip.MustParseAddr("45.66.136.7"), netip.MustParseAddr("2a0d:1111:100:d0::89f:1")},
		NAT64: []netip.Prefix{netip.MustParsePrefix("2a0d:1111:6464::/96")}}
	env := Env{Guard: netguardtest.Guard(t, own, "93.184.215.0/24", "2a0d:1111:100:d0::/64", "45.66.138.50/32"), Resolver: bootstrapNames}
	ips := map[string][]string{"ownonly.test": {"2a0d:1111:100:d0::89f:9001"}, "onlink.test": {"45.66.140.9"},
		"gateway.test": {"45.67.89.1"}}
	for _, c := range []struct {
		host, class string
		code        proto.ErrorCode
		reason      proto.FailReason
	}{
		{"private.test", proto.BootstrapRefusedPrivate, proto.CodeBlockedByPolicy, ""},
		{"loop.test", proto.BootstrapRefusedPrivate, proto.CodeBlockedByPolicy, ""},
		{"zero.test", proto.BootstrapRefusedPrivate, proto.CodeBlockedByPolicy, ""},
		{"ula.test", proto.BootstrapRefusedPrivate, proto.CodeBlockedByPolicy, ""},
		{"mixed.test", proto.BootstrapRefusedPrivate, proto.CodeBlockedByPolicy, ""},
		{"fake.test", proto.BootstrapRefusedFakeIP, proto.CodeBlockedByPolicy, ""},
		{"fake6.test", proto.BootstrapRefusedFakeIP, proto.CodeBlockedByPolicy, ""},
		{"fakemix.test", proto.BootstrapRefusedFakeIP, proto.CodeBlockedByPolicy, ""},
		{"nx.test", proto.BootstrapNXDomain, proto.CodeDNSFailed, proto.ReasonDNSNotFound},
		{"servfail.test", proto.BootstrapServFail, proto.CodeDNSFailed, proto.ReasonDNSFailed},
		{"slow.test", proto.BootstrapTimeout, proto.CodeDNSFailed, proto.ReasonDNSTimeout},
		{"listed.test", "", proto.CodeBlockedByPolicy, ""}, // a policy entry of the blocklist, not the node's network
		{"ownpolicy.test", "", proto.CodeBlockedByPolicy, ""},
		{"nextpolicy.test", "", proto.CodeBlockedByPolicy, ""},
		{"nat64private.test", proto.BootstrapRefusedPrivate, proto.CodeBlockedByPolicy, ""}, // and none of its addresses
		{"nat64fake.test", proto.BootstrapRefusedFakeIP, proto.CodeBlockedByPolicy, ""},
		{"ownonly.test", proto.BootstrapRefusedLocal, proto.CodeBlockedByPolicy, ""},
		{"onlink.test", proto.BootstrapRefusedLocal, proto.CodeBlockedByPolicy, ""},
		{"gateway.test", proto.BootstrapRefusedLocal, proto.CodeBlockedByPolicy, ""},
		{"privown.test", proto.BootstrapRefusedPrivate, proto.CodeBlockedByPolicy, ""}, // a private answer decides
		{"broken.test", "", proto.CodeDNSFailed, proto.ReasonDNSFailed},
		{"local.test", "", proto.CodeBlockedByPolicy, ""},
		{"10.0.0.1", "", proto.CodeBlockedByPolicy, ""},
	} {
		for _, k := range []proto.Kind{proto.KindDoT, proto.KindDoH} {
			name := string(k) + " " + c.host
			var res *proto.EncDNSResult
			var err error
			fallback, schema := proto.CodeDNSFailed, "result-dot.json"
			if k == proto.KindDoT {
				res, err = DoT(context.Background(), env, dotParams(c.host, 853, 1))
			} else {
				fallback, schema = proto.CodeHTTPFailed, "result-doh.json"
				res, err = DoH(context.Background(), env, dohParams("https://"+c.host+"/dns-query", "post", "auto", 1))
			}
			wantReason(t, name, context.Background(), err, fallback, proto.StatusFailed, c.code, c.reason)
			if c.class == "" {
				if res != nil {
					t.Errorf("%s: %+v, want no data", name, res)
				}
				continue
			}
			if res == nil {
				t.Errorf("%s: no data, want bootstrap_class %s", name, c.class)
				continue
			}
			wantServer := proto.EncDNSServer{Host: c.host, Port: 853}
			if k == proto.KindDoH {
				wantServer.Port = 443
			}
			if res.BootstrapClass != c.class || !slices.Equal(res.BootstrapIPs, ips[c.host]) || res.Server != wantServer || res.TLS != nil ||
				res.HTTP != nil || res.DNS != nil || len(res.Queries) != 0 || res.Queries == nil || res.Timing.DNSMs < 0 ||
				res.Timing.ConnectMs != 0 || res.Timing.TotalMs < res.Timing.DNSMs {
				t.Errorf("%s: %+v, want class %s, the server without its address, addresses %v", name, res, c.class, ips[c.host])
			}
			valid(t, schema, res)
		}
	}
}

// v1.3.1: refused_local carries at most proto.MaxBootstrapIPs addresses, in
// the order of the answer; when the node cannot read its own networks (every
// address refused, local_nets_unavailable) the answer is not why, and there
// is no class.
func TestBootstrapRefusedLocalBounds(t *testing.T) {
	many := []string{"45.66.140.1", "45.66.140.2", "45.66.140.3", "45.66.140.4", "45.66.140.5", "45.66.140.6",
		"45.66.140.7", "45.66.140.8", "45.66.140.9"}
	onlink := netguard.LocalNets{Prefixes: []netip.Prefix{netip.MustParsePrefix("45.66.136.0/21")}}
	env := Env{Guard: netguardtest.Guard(t, onlink), Resolver: answers{"many.test": addrs(many...)}}
	res, err := DoT(context.Background(), env, dotParams("many.test", 853, 1))
	if !netguard.IsBlocked(err) || res == nil || res.BootstrapClass != proto.BootstrapRefusedLocal ||
		!slices.Equal(res.BootstrapIPs, many[:proto.MaxBootstrapIPs]) {
		t.Fatalf("%+v, %v", res, err)
	}
	unknown, err := netguard.New(netguard.Options{LocalNets: func() (netguard.LocalNets, error) {
		return netguard.LocalNets{}, errors.New("cannot read the interfaces")
	}})
	if err != nil {
		t.Fatal(err)
	}
	res, err = DoT(context.Background(), Env{Guard: unknown, Resolver: bootstrapNames}, dotParams("onlink.test", 853, 1))
	if !netguard.IsBlocked(err) || res != nil {
		t.Fatalf("local networks unknown: %+v, %v, want blocked without data", res, err)
	}
}

// Since agent 1.3.1, a NextDNS-like answer, a public A record and an AAAA in
// the node's own IPv6 /64, is tested on the A record (127.0.0.1 stands for it
// here: the test guard allows it) and answers as usual; with only the
// own-network address in the task's family (an IPv6 task) it is refused_local;
// a private address in the answer still refuses it all.
func TestBootstrapOwnNetworkLeftOut(t *testing.T) {
	ca := testcert.NewCA(t)
	cert := ca.Leaf(t, time.Time{}, time.Time{}, "steered.test", "steered6.test", "poisoned.test", "127.0.0.1")
	dot := startDoT(t, cert, okAnswer(t))
	doh := startDoH(t, cert, bothProtos, okDoH)
	own := netguard.LocalNets{Prefixes: []netip.Prefix{netip.MustParsePrefix("2a0d:1111:100:d0::/64")}, Addrs: []netip.Addr{netip.MustParseAddr("2a0d:1111:100:d0::89f:1")}}
	r := answers{"steered.test": addrs("127.0.0.1", "2a0d:1111:100:d0::89f:9001"),
		"steered6.test": addrs("2a0d:1111:100:d0::89f:9001", "127.0.0.1"),
		"poisoned.test": addrs("127.0.0.1", "2a0d:1111:100:d0::89f:9001", "10.0.0.1")}
	env := Env{Guard: netguardtest.Allow(netguardtest.Guard(t, own, "2a0d:1111:100:d0::/64"), lo), Resolver: r, RootCAs: ca.Pool}
	for _, host := range []string{"steered.test", "steered6.test"} {
		res, err := DoT(context.Background(), env, dotParams(host, dot.port, 2))
		if err != nil || res.DNS == nil || res.Server.IP != "127.0.0.1" || res.BootstrapClass != proto.BootstrapExpected || res.BootstrapIPs != nil {
			t.Fatalf("dot %s: %+v, %v, want an answer from the public address", host, res, err)
		}
	}
	res, err := DoH(context.Background(), env, dohParams(fmt.Sprintf("https://steered.test:%d/dns-query", doh.port), "post", "auto", 2))
	if err != nil || res.DNS == nil || res.Server.IP != "127.0.0.1" || res.BootstrapClass != proto.BootstrapExpected {
		t.Fatalf("doh: %+v, %v", res, err)
	}
	v6 := env
	v6.Family = 6
	res, err = DoT(context.Background(), v6, dotParams("steered.test", dot.port, 1))
	if !netguard.IsBlocked(err) || res == nil || res.BootstrapClass != proto.BootstrapRefusedLocal ||
		!slices.Equal(res.BootstrapIPs, []string{"127.0.0.1", "2a0d:1111:100:d0::89f:9001"}) || res.Server.IP != "" {
		t.Fatalf("an IPv6 task with only the own-network AAAA: %+v, %v", res, err)
	}
	res, err = DoT(context.Background(), env, dotParams("poisoned.test", dot.port, 1))
	if !netguard.IsBlocked(err) || res == nil || res.BootstrapClass != proto.BootstrapRefusedPrivate || res.BootstrapIPs != nil {
		t.Fatalf("with a private address too: %+v, %v", res, err)
	}
	if n := dot.handshakes.Load(); n != 2 {
		t.Errorf("%d handshakes, want the two tested over IPv4", n)
	}
}

// TestBootstrapResolverErrors: the classes of the errors Go's own resolver
// returns for NXDOMAIN, SERVFAIL, REFUSED and no answer, against a local
// name server.
func TestBootstrapResolverErrors(t *testing.T) {
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &dns.Server{PacketConn: pc, Handler: dns.HandlerFunc(func(w dns.ResponseWriter, r *dns.Msg) {
		m := new(dns.Msg)
		m.SetReply(r)
		m.RecursionAvailable = true
		switch r.Question[0].Name {
		case "nx.test.":
			m.Rcode = dns.RcodeNameError
		case "servfail.test.":
			m.Rcode = dns.RcodeServerFailure
		case "refused.test.":
			m.Rcode = dns.RcodeRefused
		case "silent.test.":
			return
		}
		_ = w.WriteMsg(m)
	})}
	go func() { _ = srv.ActivateAndServe() }()
	t.Cleanup(func() { _ = srv.Shutdown() })
	addr := pc.LocalAddr().String()
	r := &net.Resolver{PreferGo: true, StrictErrors: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "udp4", addr)
	}}
	env := Env{Guard: netguardtest.Loopback(t, lo), Resolver: netguard.PublicNames(r)}
	for host, want := range map[string]string{"nx.test": proto.BootstrapNXDomain, "servfail.test": proto.BootstrapServFail,
		"refused.test": proto.BootstrapServFail, "silent.test": proto.BootstrapTimeout} {
		ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
		res, err := DoT(ctx, env, dotParams(host, 853, 1))
		cancel()
		if err == nil || res == nil || res.BootstrapClass != want {
			t.Errorf("%s: %+v, %v, want class %s", host, res, err, want)
		}
	}
}

// TestBootstrapConnected: a lookup whose answer passed the guard is expected
// once a TLS session verified with one of its addresses (also when the task
// failed after that), and unexpected_public with the answer's addresses
// (at most MaxBootstrapIPs) when connecting or the handshake failed, the
// certificate check included. A task cancelled while connecting, an address
// the dialer's re-check refused, resolve_ip and an IP literal have no class.
func TestBootstrapConnected(t *testing.T) {
	ca, other := testcert.NewCA(t), testcert.NewCA(t)
	cert := ca.Leaf(t, time.Time{}, time.Time{}, "res.test", "127.0.0.1")
	dot := startDoT(t, cert, okAnswer(t))
	closing := startDoT(t, cert, func(int, *dns.Msg) []byte { return closeConn })
	doh := startDoH(t, cert, bothProtos, okDoH)
	forbidden := startDoH(t, cert, bothProtos, func(_ int, w http.ResponseWriter, _ *http.Request, _ []byte) {
		w.WriteHeader(http.StatusForbidden)
	})
	noALPN := startDoH(t, cert, nil, okDoH)
	h1only := startDoH(t, cert, []string{"http/1.1"}, okDoH)
	many := []string{"127.0.0.1", "93.184.215.1", "93.184.215.2", "93.184.215.3", "93.184.215.4", "93.184.215.5",
		"93.184.215.6", "93.184.215.7", "93.184.215.8", "2606:2800:220:1::1"}
	r := answers{"res.test": addrs("127.0.0.1", "2606:2800:220:1::1"), "one.test": addrs("127.0.0.1"), "many.test": addrs(many...)}
	env := testEnv(t, r, ca.Pool)
	wrongRoots := testEnv(t, r, other.Pool)
	both := []string{"127.0.0.1", "2606:2800:220:1::1"}
	timeout := func() context.Context {
		ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
		t.Cleanup(cancel)
		return ctx
	}
	dohURL := func(host string, port uint16) string { return fmt.Sprintf("https://%s:%d/dns-query", host, port) }
	for _, c := range []struct {
		name    string
		run     func() (*proto.EncDNSResult, error)
		ok      bool
		class   string
		ips     []string
		noClass bool
	}{
		{"dot answered", func() (*proto.EncDNSResult, error) {
			return DoT(context.Background(), env, dotParams("res.test", dot.port, 2))
		}, true, proto.BootstrapExpected, nil, false},
		{"dot closed after the handshake", func() (*proto.EncDNSResult, error) {
			return DoT(context.Background(), env, dotParams("res.test", closing.port, 1))
		}, false, proto.BootstrapExpected, nil, false},
		{"dot port closed", func() (*proto.EncDNSResult, error) {
			return DoT(context.Background(), env, dotParams("res.test", closedPort(t), 1))
		}, false, proto.BootstrapUnexpectedPublic, both, false},
		{"dot silent", func() (*proto.EncDNSResult, error) {
			return DoT(timeout(), env, dotParams("res.test", silentServer(t), 1))
		}, false, proto.BootstrapUnexpectedPublic, both, false},
		{"dot certificate of another CA", func() (*proto.EncDNSResult, error) {
			return DoT(context.Background(), wrongRoots, dotParams("res.test", dot.port, 1))
		}, false, proto.BootstrapUnexpectedPublic, both, false},
		{"dot many addresses", func() (*proto.EncDNSResult, error) {
			return DoT(context.Background(), env, dotParams("many.test", closedPort(t), 1))
		}, false, proto.BootstrapUnexpectedPublic, many[:proto.MaxBootstrapIPs], false},
		{"dot IP literal", func() (*proto.EncDNSResult, error) {
			return DoT(context.Background(), env, dotParams("127.0.0.1", closedPort(t), 1))
		}, false, "", nil, true},
		{"doh answered", func() (*proto.EncDNSResult, error) {
			return DoH(context.Background(), env, dohParams(dohURL("res.test", doh.port), "post", "auto", 2))
		}, true, proto.BootstrapExpected, nil, false},
		{"doh 403", func() (*proto.EncDNSResult, error) {
			return DoH(context.Background(), env, dohParams(dohURL("res.test", forbidden.port), "post", "auto", 1))
		}, false, proto.BootstrapExpected, nil, false},
		{"doh http/2 only, server without ALPN", func() (*proto.EncDNSResult, error) {
			return DoH(context.Background(), env, dohParams(dohURL("res.test", noALPN.port), "post", "2", 1))
		}, false, proto.BootstrapExpected, nil, false},
		// The server refused the protocol (a TLS alert): it speaks TLS, which tells nothing of whose server it is.
		{"doh http/2 only, server with http/1.1", func() (*proto.EncDNSResult, error) {
			return DoH(context.Background(), env, dohParams(dohURL("res.test", h1only.port), "post", "2", 1))
		}, false, "", nil, true},
		{"doh port closed", func() (*proto.EncDNSResult, error) {
			return DoH(context.Background(), env, dohParams(dohURL("res.test", closedPort(t)), "post", "auto", 1))
		}, false, proto.BootstrapUnexpectedPublic, both, false},
		{"doh silent", func() (*proto.EncDNSResult, error) {
			return DoH(timeout(), env, dohParams(dohURL("res.test", silentServer(t)), "post", "auto", 1))
		}, false, proto.BootstrapUnexpectedPublic, both, false},
		{"doh certificate of another CA", func() (*proto.EncDNSResult, error) {
			return DoH(context.Background(), wrongRoots, dohParams(dohURL("res.test", doh.port), "post", "auto", 1))
		}, false, proto.BootstrapUnexpectedPublic, both, false},
		{"doh resolve_ip", func() (*proto.EncDNSResult, error) {
			p := dohParams(dohURL("res.test", closedPort(t)), "post", "auto", 1)
			p.ResolveIP = "127.0.0.1"
			return DoH(context.Background(), env, p)
		}, false, "", nil, true},
		{"doh refused at the dial", func() (*proto.EncDNSResult, error) {
			e := env
			e.Guard = &flipGuard{inner: netguardtest.Loopback(t, lo)}
			return DoH(context.Background(), e, dohParams(dohURL("one.test", doh.port), "post", "auto", 1))
		}, false, "", nil, true},
		{"dot cancelled while connecting", func() (*proto.EncDNSResult, error) {
			ctx, cancel := context.WithCancel(context.Background())
			time.AfterFunc(200*time.Millisecond, cancel)
			return DoT(ctx, env, dotParams("res.test", silentServer(t), 1))
		}, false, "", nil, true},
	} {
		res, err := c.run()
		if (err == nil) != c.ok || res == nil {
			t.Errorf("%s: %+v, %v, want ok %v with data", c.name, res, err, c.ok)
			continue
		}
		if res.BootstrapClass != c.class || !slices.Equal(res.BootstrapIPs, c.ips) {
			t.Errorf("%s: class %q ips %v, want %q %v", c.name, res.BootstrapClass, res.BootstrapIPs, c.class, c.ips)
		}
		if c.noClass && (res.BootstrapClass != "" || res.BootstrapIPs != nil) {
			t.Errorf("%s: %+v, want no bootstrap fields", c.name, res)
		}
	}
}
