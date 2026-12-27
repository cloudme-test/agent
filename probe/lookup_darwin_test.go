package probe

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/miekg/dns"

	"go.cloud.me/test-agent/netguard"
	"go.cloud.me/test-agent/proto"
)

// systemSays is the system's resolver with one answer for every name.
type systemSays struct {
	addrs []netip.Addr
	err   error
}

func (s systemSays) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	return s.addrs, s.err
}

// nameServer answers on a loopback port, by the first label of the name, and
// counts the queries.
func nameServer(t *testing.T) (netip.AddrPort, *atomic.Int32) {
	t.Helper()
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var asked atomic.Int32
	srv := &dns.Server{PacketConn: pc, Handler: dns.HandlerFunc(func(w dns.ResponseWriter, q *dns.Msg) {
		asked.Add(1)
		m := new(dns.Msg).SetReply(q)
		m.RecursionAvailable = true
		switch label, _, _ := strings.Cut(q.Question[0].Name, "."); label {
		case "servfail":
			m.Rcode = dns.RcodeServerFailure
		case "refused":
			m.Rcode = dns.RcodeRefused
		case "nxdomain":
			m.Rcode = dns.RcodeNameError
		case "nodata":
		case "silent":
			return
		case "address":
			if q.Question[0].Qtype == dns.TypeA {
				rr, _ := dns.NewRR(q.Question[0].Name + " 60 IN A 203.0.113.7")
				m.Answer = append(m.Answer, rr)
			}
		}
		_ = w.WriteMsg(m)
	})}
	go func() { _ = srv.ActivateAndServe() }()
	t.Cleanup(func() { _ = srv.Shutdown() })
	return netip.MustParseAddrPort(pc.LocalAddr().String()), &asked
}

// macOS says "no such host" whatever its name server answered. A test's reason
// must be what that was.
func TestSecondLook(t *testing.T) {
	server, asked := nameServer(t)
	notFound := &net.DNSError{Err: "no such host", Name: "x", IsNotFound: true}
	for _, c := range []struct {
		name   string
		host   string
		system systemSays
		plain  bool // the system asks this server in the clear
		reason proto.FailReason
		class  string // of the bootstrap of a DNS over HTTPS test
		asks   bool
	}{
		{"SERVFAIL", "servfail", systemSays{err: notFound}, true, proto.ReasonDNSFailed, proto.BootstrapServFail, true},
		{"REFUSED", "refused", systemSays{err: notFound}, true, proto.ReasonDNSFailed, proto.BootstrapServFail, true},
		{"the name does not exist", "nxdomain", systemSays{err: notFound}, true, proto.ReasonDNSNotFound, proto.BootstrapNXDomain, true},
		{"no address", "nodata", systemSays{err: notFound}, true, proto.ReasonDNSNotFound, proto.BootstrapNXDomain, true},
		{"no answer", "silent", systemSays{err: notFound}, true, proto.ReasonDNSTimeout, proto.BootstrapTimeout, true},
		{"an address after all", "address", systemSays{err: notFound}, true, proto.ReasonDNSFailed, "", true},
		{"another way than in the clear", "servfail", systemSays{err: notFound}, false, proto.ReasonDNSNotFound, proto.BootstrapNXDomain, false},
		{"the system's own timeout", "servfail", systemSays{err: &net.DNSError{Err: "i/o timeout", IsTimeout: true}}, true, proto.ReasonDNSTimeout, proto.BootstrapTimeout, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			host := c.host + ".example.com"
			x := New(Options{Caps: []proto.Capability{proto.CapDoH}, Resolver: &secondLook{system: c.system,
				server: func(name string) (netip.AddrPort, bool) {
					if strings.TrimSuffix(name, ".") != host {
						t.Errorf("asked for the server of %q", name)
					}
					return server, c.plain
				}}})
			asked.Store(0)
			run := func(kind proto.Kind, params string) proto.Result {
				ctx, stop := context.WithTimeout(t.Context(), 20*time.Second)
				defer stop()
				return x.Run(ctx, proto.Task{TaskID: "t", TestID: "t", Kind: kind, Ref: "r", Params: json.RawMessage(params), DeadlineUnixMs: time.Now().Add(time.Minute).UnixMilli()},
					proto.NodeConfig{}.Normalized(), func(int, any) {})
			}
			r := run(proto.KindTCPing, `{"host":"`+host+`","port":443}`)
			if r.Status != proto.StatusFailed || r.Code != proto.CodeDNSFailed && r.Code != proto.CodeTimeout || r.Reason != c.reason {
				t.Errorf("%s, %s, reason %q; want reason %q", r.Status, r.Code, r.Reason, c.reason)
			}
			if strings.Contains(r.Message, "127.0.0.1") {
				t.Errorf("the message names the node's name server: %s", r.Message)
			}
			if (asked.Load() > 0) != c.asks {
				t.Errorf("%d queries", asked.Load())
			}
			var d proto.EncDNSResult // without a class the result has no data
			if b := run(proto.KindDoH, `{"url":"https://`+host+`/dns-query","name":"example.com","type":"A"}`).Data; len(b) > 0 {
				if err := json.Unmarshal(b, &d); err != nil {
					t.Fatal(err)
				}
			}
			if d.BootstrapClass != c.class {
				t.Errorf("class %q; want %q", d.BootstrapClass, c.class)
			}
		})
	}
}

// A lookup that works is the system's alone, and a cancelled one is not taken up
// again.
func TestSecondLookOnlyAfterNotFound(t *testing.T) {
	want := netip.MustParseAddr("198.51.100.4")
	no := func(string) (netip.AddrPort, bool) {
		t.Error("the name server was looked for")
		return netip.AddrPort{}, false
	}
	l := &secondLook{system: systemSays{addrs: []netip.Addr{want}}, server: no}
	if a, err := l.LookupNetIP(t.Context(), "ip", "servfail.example.com."); err != nil || len(a) != 1 || a[0] != want {
		t.Errorf("%v, %v; want the system's address", a, err)
	}
	ctx, stop := context.WithCancel(t.Context())
	stop()
	notFound := &net.DNSError{Err: "no such host", IsNotFound: true}
	if _, err := (&secondLook{system: systemSays{err: notFound}, server: no}).LookupNetIP(ctx, "ip", "servfail.example.com."); !errors.Is(err, notFound) {
		t.Errorf("%v; want the system's error", err)
	}
	if _, ok := systemLookups().(*secondLook); !ok {
		t.Error("the probes do not look twice")
	}
	var _ netguard.Resolver = l
}
