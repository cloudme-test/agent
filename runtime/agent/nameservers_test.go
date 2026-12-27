package agent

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

	"go.cloud.me/test-agent/nameservers"
	"go.cloud.me/test-agent/proto"
)

// The heartbeats of a session tell the state of the name servers at first, after a change
// and once an hour; the status file has it with the addresses, the heartbeat never.
func TestNameServersInHeartbeatAndStatus(t *testing.T) {
	list := []netip.AddrPort{netip.MustParseAddrPort("192.0.2.1:53"), netip.MustParseAddrPort("192.168.7.1:53")}
	k := nameservers.New(nameservers.Options{Lookups: func() []netip.AddrPort { return list },
		Dial: func(context.Context, string, string) (net.Conn, error) { return nil, errors.New("no network") }})
	now := time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC)
	a := &agent{c: Config{NameServers: k, Now: func() time.Time { return now }}}
	news := a.nameServerNews()
	if news() != nil {
		t.Error("told before the first check")
	}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	go k.Run(ctx)
	var first *proto.DNSState
	for end := time.Now().Add(20 * time.Second); first == nil && time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		first = news()
	}
	if first == nil || !first.WellFormed() || len(first.Servers) != 2 || first.Servers[0].Net != "public" || first.Servers[1].Net != "private" {
		t.Fatalf("%+v", first)
	}
	if b, _ := json.Marshal(first); strings.Contains(string(b), "192.") {
		t.Errorf("the heartbeat has an address: %s", b)
	}
	if news() != nil {
		t.Error("told again without news")
	}
	now = now.Add(time.Hour)
	if news() == nil || news() != nil {
		t.Error("not told once after an hour")
	}
	list = list[:1]
	if d := news(); d == nil || len(d.Servers) != 1 {
		t.Errorf("after a change: %+v", d)
	}
	kept := list
	list = nil
	now = now.Add(2 * time.Hour)
	if d := news(); d != nil {
		t.Errorf("told an empty list: %+v", d)
	}
	list = kept
	if a.nameServerNews()() == nil {
		t.Error("a new session is not told")
	}
	if (&agent{}).nameServerNews()() != nil {
		t.Error("without a Keeper there is nothing to tell")
	}
	st := Status{NameServers: k.Status()}
	if len(st.NameServers) != 1 || st.NameServers[0].Address != "192.0.2.1:53" || st.NameServers[0].Since == "" {
		t.Errorf("%+v", st.NameServers)
	}
	// Counts alone are nothing new for a phone's status file.
	more := Status{NameServers: k.Status()}
	more.NameServers[0].Asked, more.NameServers[0].Ms = 7, 12
	all, rest := st.texts()
	all2, rest2 := more.texts()
	if all == all2 || rest != rest2 || more.NameServers[0].Asked != 7 {
		t.Errorf("%s\n%s", rest, rest2)
	}
}

// A server goes from good to errors and back: nothing that is told has changed, so nothing
// is told again. When it falls silent, it is.
func TestErrorsAreNoNews(t *testing.T) {
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var rcode atomic.Int32
	s := &dns.Server{PacketConn: pc, Handler: dns.HandlerFunc(func(w dns.ResponseWriter, q *dns.Msg) {
		if rcode.Load() >= 0 {
			_ = w.WriteMsg(new(dns.Msg).SetRcode(q, int(rcode.Load())))
		}
	})}
	go func() { _ = s.ActivateAndServe() }()
	defer func() { _ = s.Shutdown() }()
	server := netip.MustParseAddrPort(pc.LocalAddr().String())
	k := nameservers.New(nameservers.Options{Name: "x.example", Lookups: func() []netip.AddrPort { return []netip.AddrPort{server} },
		Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, address)
		}})
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	go k.Run(ctx)
	now := time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC)
	a := &agent{c: Config{NameServers: k, Now: func() time.Time { return now }}}
	news := a.nameServerNews()
	becomes := func(rc int32, state string) {
		t.Helper()
		rcode.Store(rc)
		k.Changed()
		for end := time.Now().Add(20 * time.Second); k.Status()[0].State != state; time.Sleep(10 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("the server's state is %s, want %s", k.Status()[0].State, state)
			}
		}
	}
	becomes(dns.RcodeRefused, "errors")
	if d := news(); d == nil || d.Servers[0].State != "ok" {
		t.Fatalf("the first heartbeat: %+v", d)
	}
	for _, c := range []struct {
		rcode int32
		state string
	}{{dns.RcodeNameError, "ok"}, {dns.RcodeRefused, "errors"}, {dns.RcodeNameError, "ok"}} {
		becomes(c.rcode, c.state)
		if d := news(); d != nil {
			t.Errorf("told again when the state on the node became %s: %+v", c.state, d)
		}
	}
	becomes(-1, "silent")
	if d := news(); d == nil || d.Servers[0].State != "silent" {
		t.Errorf("not told that the server is silent: %+v", d)
	}
}
