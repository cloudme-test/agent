package dnsprobe

import (
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/miekg/dns"

	"go.cloud.me/test-agent/netguard"
	"go.cloud.me/test-agent/netguard/netguardtest"
	"go.cloud.me/test-agent/probe/core"
	"go.cloud.me/test-agent/proto"
)

// A DNS test that names no resolver, on a node whose own servers behave badly.
func TestQueryOwnServers(t *testing.T) {
	was := systemRounds
	systemRounds = nil
	for _, d := range was {
		systemRounds = append(systemRounds, d/5)
	}
	defer func() { systemRounds = was }()
	silent := func(dns.ResponseWriter, *dns.Msg) {}
	good := answerWith(t, map[string]string{"example.com. A": "example.com. 60 IN A 198.51.100.7"})
	fail := func(w dns.ResponseWriter, q *dns.Msg) {
		m := new(dns.Msg)
		m.SetRcode(q, dns.RcodeServerFailure)
		_ = w.WriteMsg(m)
	}
	loses := func() dns.HandlerFunc { // the first question
		var n atomic.Int32
		return func(w dns.ResponseWriter, q *dns.Msg) {
			if n.Add(1) > 1 {
				fail(w, q)
			}
		}
	}
	slow := func() dns.HandlerFunc { // answers all it was asked after 260 ms, the last asking first
		var once sync.Once
		var start time.Time
		var n atomic.Int32
		return func(w dns.ResponseWriter, q *dns.Msg) {
			once.Do(func() { start = time.Now() })
			i := n.Add(1)
			time.Sleep(time.Until(start.Add(270*time.Millisecond - time.Duration(i)*5*time.Millisecond)))
			fail(w, q)
		}
	}
	for _, c := range []struct {
		name      string
		servers   []dns.HandlerFunc
		leftOut   int // how many of the first are known to be silent
		rcode     string
		server    int
		wait, own [2]float64
		fails     proto.ErrorCode
	}{
		{"healthy", []dns.HandlerFunc{fail, good}, 0, "SERVFAIL", 0, [2]float64{0, 0}, [2]float64{0, 100}, ""},
		{"the first is silent", []dns.HandlerFunc{silent, fail}, 0, "SERVFAIL", 2, [2]float64{190, 300}, [2]float64{0, 100}, ""},
		{"the first is known to be silent", []dns.HandlerFunc{silent, fail}, 1, "SERVFAIL", 2, [2]float64{0, 0}, [2]float64{0, 100}, ""},
		{"a question is lost", []dns.HandlerFunc{loses()}, 0, "SERVFAIL", 0, [2]float64{190, 300}, [2]float64{0, 100}, ""},
		{"the only one is slow", []dns.HandlerFunc{slow()}, 0, "SERVFAIL", 0, [2]float64{0, 0}, [2]float64{200, 400}, ""},
		{"all are silent", []dns.HandlerFunc{silent, silent}, 0, "", 0, [2]float64{}, [2]float64{}, proto.CodeTimeout},
	} {
		t.Run(c.name, func(t *testing.T) {
			var all []netip.AddrPort
			for _, h := range c.servers {
				all = append(all, startDNS(t, "127.0.0.1:0", h).addr)
			}
			e := Env{Guard: netguardtest.Guard(t, netguard.LocalNets{}), QueryTimeout: 800 * time.Millisecond,
				SystemServers: func() ([]netip.AddrPort, []netip.AddrPort) { return all, all[c.leftOut:] }}
			start := time.Now()
			res, err := Query(t.Context(), e, proto.DNSParams{Name: "example.com", Type: "A", Transport: "udp"})
			if c.fails != "" {
				if err == nil || time.Since(start) < 1500*time.Millisecond || time.Since(start) > 2200*time.Millisecond {
					t.Fatalf("%+v, %v after %v", res, err, time.Since(start))
				}
				if says := core.SafeMessage(err); strings.Contains(says, "127.0.0.1") {
					t.Errorf("the message names a server of the node: %s", says)
				}
				return
			}
			if err != nil || res.Rcode != c.rcode || res.Resolver != "system" || res.SystemServer != c.server ||
				res.DNSWaitMs < c.wait[0] || res.DNSWaitMs > c.wait[1] || res.TimeMs < c.own[0] || res.TimeMs > c.own[1] {
				t.Errorf("%+v, %v", res, err)
			}
			valid(t, "result-dns.json", res)
		})
	}
}
