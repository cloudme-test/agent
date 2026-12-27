package probe

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/miekg/dns"

	"go.cloud.me/test-agent/internal/testcert"
	"go.cloud.me/test-agent/nameservers"
	"go.cloud.me/test-agent/proto"
)

// losing is a name server that loses the first question of each type for each name and
// gives 127.0.0.1 after 20 ms to the next.
func losing(t *testing.T) string {
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	asked := map[string]bool{}
	s := &dns.Server{PacketConn: pc, Handler: dns.HandlerFunc(func(w dns.ResponseWriter, q *dns.Msg) {
		mu.Lock()
		again := asked[q.Question[0].String()]
		asked[q.Question[0].String()] = true
		mu.Unlock()
		if !again {
			return
		}
		time.Sleep(20 * time.Millisecond)
		m := new(dns.Msg)
		m.SetReply(q)
		m.RecursionAvailable = true
		if q.Question[0].Qtype == dns.TypeA {
			m.Answer = []dns.RR{&dns.A{Hdr: dns.RR_Header{Name: q.Question[0].Name, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 60}, A: net.IPv4(127, 0, 0, 1)}}
		}
		_ = w.WriteMsg(m)
	})}
	go func() { _ = s.ActivateAndServe() }()
	t.Cleanup(func() { _ = s.Shutdown() })
	return pc.LocalAddr().String()
}

// A question to the node's own name server is lost. No kind of test calls the second the
// node waited then the target's: it is in a field of its own, and in no other time. The
// second request of a redirect has no lookup and does not wait again.
func TestWaitingForTheNodesServersIsNotTheTargets(t *testing.T) {
	ca := testcert.NewCA(t)
	web := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/from" {
			http.Redirect(w, r, "/to", http.StatusFound)
		}
	}))
	web.TLS = &tls.Config{Certificates: []tls.Certificate{ca.Leaf(t, time.Now().Add(-time.Hour), time.Now().Add(time.Hour), "lost.example.com")}}
	web.StartTLS()
	t.Cleanup(web.Close)
	port := netip.MustParseAddrPort(web.Listener.Addr().String()).Port()
	type timing struct {
		DNSMs     float64 `json:"dns_ms"`
		TotalMs   float64 `json:"total_ms"`
		DNSWaitMs float64 `json:"dns_wait_ms"`
		DNSClock  string  `json:"dns_clock"`
	}
	for kind, params := range map[proto.Kind]string{
		proto.KindHTTP: fmt.Sprintf(`{"url":"https://lost.example.com:%d/from","max_redirects":3}`, port),
		proto.KindTLS:  fmt.Sprintf(`{"host":"lost.example.com","port":%d}`, port),
		proto.KindDoT:  fmt.Sprintf(`{"host":"lost.example.com","port":%d,"name":"x.example","type":"A"}`, port),
	} {
		t.Run(string(kind), func(t *testing.T) {
			t.Parallel()
			server := losing(t)
			k := nameservers.New(nameservers.Options{
				Lookups: func() []netip.AddrPort { return []netip.AddrPort{netip.MustParseAddrPort("192.0.2.1:53")} },
				Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
					return (&net.Dialer{}).DialContext(ctx, network, server)
				}})
			e := New(Options{Caps: allCaps, LocalNets: noLocal, WrapGuardForTest: allowLo, RootCAs: ca.Pool, Resolver: k})
			start := time.Now()
			res := e.Run(t.Context(), task(kind, params), cfg, nil)
			wall := float64(time.Since(start).Milliseconds())
			valid(t, "result-"+string(kind)+".json", res.Data)
			var got struct {
				Timing timing                    `json:"timing"`
				Hops   []struct{ Timing timing } `json:"hops"`
			}
			if err := json.Unmarshal(res.Data, &got); err != nil {
				t.Fatalf("%+v: %v", res, err)
			}
			tm := got.Timing
			if kind == proto.KindHTTP {
				if res.Status != proto.StatusOK || len(got.Hops) != 1 || tm.DNSClock != proto.DNSClockEarlier || tm.DNSMs != 0 || tm.DNSWaitMs != 0 {
					t.Fatalf("%s %s: %s", res.Status, res.Message, res.Data)
				}
				tm = got.Hops[0].Timing
			}
			if tm.DNSClock != proto.DNSClockAnswer || tm.DNSWaitMs < 950 || tm.DNSWaitMs > 1500 || tm.DNSMs < 19 || tm.DNSMs > 400 ||
				tm.TotalMs < tm.DNSMs || tm.TotalMs > wall-tm.DNSWaitMs+2 {
				t.Errorf("%+v in a test of %v ms", tm, wall)
			}
		})
	}
}
