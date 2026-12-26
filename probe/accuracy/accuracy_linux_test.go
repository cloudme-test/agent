//go:build linux && netlab && !race

// Timing-accuracy checks are meaningless under the race detector (it inflates
// TLS handshake CPU time past the 3 ms baseline cap), so they skip -race builds.

package accuracy

import (
	"context"
	"crypto/tls"
	"fmt"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/miekg/dns"

	"go.cloud.me/test-agent/internal/netlab"
	"go.cloud.me/test-agent/internal/testcert"
	"go.cloud.me/test-agent/netguard/netguardtest"
	"go.cloud.me/test-agent/probe/dnsprobe"
	"go.cloud.me/test-agent/probe/httpprobe"
	"go.cloud.me/test-agent/probe/pingprobe"
	"go.cloud.me/test-agent/probe/traceprobe"
	"go.cloud.me/test-agent/proto"
)

// delays are added once per direction, so every round trip grows by
// 2·delay. 5 ms exercises the 2 ms floor of the tolerance, 50 ms the 5 % part.
var delays = []time.Duration{5 * time.Millisecond, 50 * time.Millisecond}

// maxTLSBaselineMs caps the zero-delay TLS handshake time that is added to the
// expected TLS phase.
const maxTLSBaselineMs = 3.0

var (
	lo     = netip.MustParseAddr("127.0.0.1")
	runs   = 5
	slowMs = 200.0 // server-side pause in the middle of the body
)

// rttMs is the round trip added by delay d per direction.
func rttMs(d time.Duration) float64 { return float64(2*d) / float64(time.Millisecond) }

// within checks |got-want| ≤ max(2 ms, 5 % of want).
func within(t *testing.T, what string, got, want float64) {
	t.Helper()
	tol := math.Max(2, 0.05*want)
	if math.Abs(got-want) > tol {
		t.Errorf("%s = %.3f ms, want %.1f ± %.1f ms", what, got, want, tol)
	} else {
		t.Logf("%s = %.3f ms (want %.1f ± %.1f)", what, got, want, tol)
	}
}

// median of several runs: the check is about systematic error, not about
// scheduling noise on the test host.
func median(xs []float64) float64 {
	s := slices.Clone(xs)
	slices.Sort(s)
	return s[len(s)/2]
}

func startDNS(t *testing.T) netip.AddrPort {
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &dns.Server{PacketConn: pc, Handler: dns.HandlerFunc(func(w dns.ResponseWriter, r *dns.Msg) {
		m := new(dns.Msg)
		m.SetReply(r)
		// Go's resolver treats an empty NOERROR answer that is neither
		// authoritative nor recursion-available (the AAAA reply here) as a lame
		// referral and asks again: a second round trip that is the test
		// server's doing, not the probe's.
		m.Authoritative, m.RecursionAvailable = true, true
		if r.Question[0].Qtype == dns.TypeA {
			rr, _ := dns.NewRR(r.Question[0].Name + " 0 IN A 127.0.0.1")
			m.Answer = append(m.Answer, rr)
		}
		w.WriteMsg(m)
	})}
	started := make(chan struct{})
	srv.NotifyStartedFunc = func() { close(started) }
	go srv.ActivateAndServe()
	<-started
	t.Cleanup(func() { srv.Shutdown() })
	return netip.MustParseAddrPort(pc.LocalAddr().String())
}

func TestHTTPPhases(t *testing.T) {
	for _, d := range delays {
		t.Run(d.String(), func(t *testing.T) {
			rtt := rttMs(d)
			ca := testcert.NewCA(t)
			// The part after the pause has to fit into the ten packets a new TCP
			// connection may send unanswered, or the download takes a round trip
			// more, and rightly so. crypto/tls starts a connection with small
			// records, a packet each on lo: 64 KiB took eleven.
			body := strings.Repeat("x", 16<<10)
			srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprint(w, body[:1024])
				w.(http.Flusher).Flush()
				time.Sleep(time.Duration(slowMs) * time.Millisecond)
				fmt.Fprint(w, body[1024:])
			}))
			// The handshake's own CPU time (client and server share the host) counts
			// towards the TLS phase: on the netlab CI host it exceeds one round trip by
			// 1.2–1.6 ms, the probe's certificate check included, and the 5 ms
			// group allows only 2 ms of error. So the test server does as little
			// as it can: X25519 alone (no ML-KEM work of the default hybrid
			// group; the client still sends an X25519 key share, so there is no
			// HelloRetryRequest round trip), no session tickets, and only the
			// leaf in the chain.
			leaf := ca.Leaf(t, time.Time{}, time.Time{}, "site.test")
			leaf.Certificate = leaf.Certificate[:1] // the CA is in the client's roots
			srv.TLS = &tls.Config{
				Certificates:           []tls.Certificate{leaf},
				NextProtos:             []string{"http/1.1"},
				CurvePreferences:       []tls.CurveID{tls.X25519},
				SessionTicketsDisabled: true,
			}
			srv.StartTLS()
			defer srv.Close()
			httpPort := netip.MustParseAddrPort(srv.Listener.Addr().String()).Port()
			dnsAddr := startDNS(t)

			resolver := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var nd net.Dialer
				return nd.DialContext(ctx, "udp", dnsAddr.String())
			}}
			env := httpprobe.Env{Guard: netguardtest.Loopback(t, lo), Resolver: resolver, Family: 4, RootCAs: ca.Pool}
			p := proto.HTTPParams{URL: fmt.Sprintf("https://site.test:%d/", httpPort), Method: "GET", HTTPVersion: "1.1", TimeoutMs: proto.HTTPTimeoutMs}
			do := func() *proto.HTTPResult {
				res, err := httpprobe.Run(context.Background(), env, p)
				if err != nil {
					t.Fatal(err)
				}
				return res
			}
			// One discarded request first: the first handshake of a process pays
			// for lazy initialisation (crypto self-tests, tables, cold caches)
			// that a steady probe does not.
			do()
			// The TLS baseline: the handshake's own CPU time and wake-ups,
			// 1.2–1.8 ms on the netlab CI host, are part of the TLS phase. They are
			// measured here, against this very server and before DelayPorts adds
			// any delay (DelayPorts takes netlab.Lock, which is not re-entrant, so
			// nothing else may lock around this), and added to the expected value.
			// A baseline above maxTLSBaselineMs fails the subtest, so a constant
			// offset in the probe's TLS timing cannot hide in it. Only the TLS
			// phase has a baseline; the others, and the total, are compared with
			// the bare round trips.
			var baseTLS []float64
			for i := 0; i < runs; i++ {
				baseTLS = append(baseTLS, do().Timing.TLSMs)
			}
			baseline := median(baseTLS)
			t.Logf("tls baseline (no netem delay) = %.3f ms, median of %d handshakes %v (cap %.1f ms)", baseline, runs, baseTLS, maxTLSBaselineMs)
			if baseline > maxTLSBaselineMs {
				t.Errorf("tls baseline = %.3f ms exceeds %.1f ms: the handshake without any network delay is too slow to tell a timing error from its own cost", baseline, maxTLSBaselineMs)
			}

			netlab.DelayPorts(t, d, int(httpPort), int(dnsAddr.Port()))
			var dnsMs, conn, kconn, tlsMs, ttfb, dl, total []float64
			for i := 0; i < runs; i++ {
				tm := do().Timing
				dnsMs, conn, tlsMs, ttfb = append(dnsMs, tm.DNSMs), append(conn, tm.ConnectMs), append(tlsMs, tm.TLSMs), append(ttfb, tm.TTFBMs)
				dl, total = append(dl, tm.DownloadMs), append(total, tm.TotalMs)
				if tm.TCPRTTMicros <= 0 {
					t.Fatalf("connect without the kernel's round trip: %+v", tm)
				}
				kconn = append(kconn, float64(tm.TCPRTTMicros)/1000)
			}
			t.Logf("tls: baseline %.3f ms + one round trip %.1f ms = %.3f ms expected, measured median %.3f ms", baseline, rtt, rtt+baseline, median(tlsMs))
			within(t, "dns", median(dnsMs), rtt)
			within(t, "connect", median(conn), rtt)
			// The kernel's round trip of the connect (tcp_rtt_us), recorded next
			// to connect_ms.
			within(t, "connect (kernel tcp_rtt_us)", median(kconn), rtt)
			within(t, "tls", median(tlsMs), rtt+baseline)
			within(t, "ttfb", median(ttfb), rtt)
			within(t, "download", median(dl), slowMs)
			within(t, "total", median(total), 4*rtt+slowMs)
		})
	}
}

func TestDNSAndTCPing(t *testing.T) {
	for _, d := range delays {
		t.Run(d.String(), func(t *testing.T) {
			rtt := rttMs(d)
			dnsAddr := startDNS(t)
			l, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			go func() {
				for {
					c, err := l.Accept()
					if err != nil {
						return
					}
					c.Close()
				}
			}()
			tcpPort := l.Addr().(*net.TCPAddr).Port
			netlab.DelayPorts(t, d, int(dnsAddr.Port()), tcpPort)

			de := dnsprobe.Env{Guard: netguardtest.Loopback(t, lo)}
			var q []float64
			for i := 0; i < runs; i++ {
				res, err := dnsprobe.Query(context.Background(), de, proto.DNSParams{Name: "example.com", Type: "A", Resolver: dnsAddr.String(), Transport: "udp"})
				if err != nil {
					t.Fatal(err)
				}
				q = append(q, res.TimeMs)
			}
			within(t, "dns query", median(q), rtt)

			pe := pingprobe.Env{Guard: netguardtest.Loopback(t, lo), Resolver: net.DefaultResolver, Interval: 300 * time.Millisecond}
			res, err := pingprobe.TCPing(context.Background(), pe, proto.TCPingParams{Host: "127.0.0.1", Port: tcpPort, Count: runs, TimeoutMs: 2000})
			if err != nil {
				t.Fatal(err)
			}
			within(t, "tcping", median(res.Stats.RTTs), rtt)
			// The kernel's round trips of the same connects.
			if res.RxClock != proto.RxClockUser || len(res.TCPRTTMicros) != runs {
				t.Fatalf("tcping: rx_clock %q, kernel round trips %v", res.RxClock, res.TCPRTTMicros)
			}
			var k []float64
			for _, us := range res.TCPRTTMicros {
				if us < 0 {
					t.Fatalf("tcping: a connect without the kernel's round trip: %v", res.TCPRTTMicros)
				}
				k = append(k, float64(us)/1000)
			}
			within(t, "tcping (kernel tcp_rtt_us)", median(k), rtt)
		})
	}
}

func TestICMPPingTraceMTR(t *testing.T) {
	for _, d := range delays {
		t.Run(d.String(), func(t *testing.T) {
			rtt := rttMs(d)
			c := netlab.NewChain(t, 2, d)
			guard := netguardtest.Loopback(t, c.Target)
			pe := pingprobe.Env{Guard: guard, Resolver: net.DefaultResolver}
			pres, err := pingprobe.Ping(context.Background(), pe, proto.PingParams{Host: c.Target.String(), Count: runs, IntervalMs: 200, SizeBytes: 56})
			if err != nil {
				t.Fatal(err)
			}
			within(t, "ping", median(pres.Stats.RTTs), rtt)

			te := traceprobe.Env{Guard: guard, Resolver: net.DefaultResolver, ProbeTimeout: time.Second, RoundInterval: 300 * time.Millisecond}
			for _, protocol := range []string{"icmp", "udp", "tcp"} {
				port := map[string]int{"icmp": 0, "udp": 33434, "tcp": 80}[protocol]
				tres, err := traceprobe.Trace(context.Background(), te, proto.TraceParams{Host: c.Target.String(), Protocol: protocol, Port: port, MaxHops: 30, Queries: 3}, func(proto.TraceHop) {})
				if err != nil {
					t.Fatal(err)
				}
				if len(tres.Hops) != 3 {
					t.Fatalf("%s: hops %+v", protocol, tres.Hops)
				}
				for _, h := range tres.Hops {
					within(t, fmt.Sprintf("%s hop %d", protocol, h.TTL), median(h.RTTs), rtt)
				}
				// The routers' and the target's ICMP answers carry the kernel's stamp;
				// the target's answer to a TCP probe ends the connect.
				if want := map[string]string{"icmp": proto.RxClockKernel, "udp": proto.RxClockKernel, "tcp": proto.RxClockMixed}[protocol]; tres.RxClock != want {
					t.Errorf("%s: rx_clock %q, want %q", protocol, tres.RxClock, want)
				}
			}
			mres, err := traceprobe.MTR(context.Background(), te, proto.MTRParams{Host: c.Target.String(), Protocol: "icmp", MaxHops: 30, Rounds: runs}, func(proto.MTRRound) {})
			if err != nil {
				t.Fatal(err)
			}
			for _, h := range mres.Hops {
				within(t, fmt.Sprintf("mtr hop %d avg", h.TTL), h.AvgMs, rtt)
			}
			if mres.RxClock != proto.RxClockKernel {
				t.Errorf("mtr: rx_clock %q, want kernel", mres.RxClock)
			}
		})
	}
}
