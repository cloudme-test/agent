//go:build linux

package httpprobe

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"

	"go.cloud.me/test-agent/internal/testcert"
)

// The HTTP probe records the kernel's own measurement of the TCP connect's
// round trip (TCP_INFO tcpi_rtt, tcp_rtt_us) next to connect_ms, for plain
// HTTP and over TLS, and on every hop of a redirect. The kernel's round trip
// lies inside the agent's connect time.
func TestHTTPConnectKernelRTT(t *testing.T) {
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/moved" {
			http.Redirect(w, r, "/", http.StatusFound)
			return
		}
		fmt.Fprint(w, page)
	}))
	defer plain.Close()
	ca := testcert.NewCA(t)
	_, securePort := tlsServer(t, ca)
	r := newResolver(map[string][]string{"site.test": {"127.0.0.1"}})
	port := netip.MustParseAddrPort(plain.Listener.Addr().String()).Port()
	for _, u := range []string{fmt.Sprintf("http://site.test:%d/moved", port), fmt.Sprintf("https://site.test:%d/", securePort)} {
		p := params(u)
		p.MaxRedirects = 2
		res, err := Run(context.Background(), testEnv(t, r, ca.Pool), p)
		if err != nil {
			t.Fatalf("%s: %v", u, err)
		}
		tms := []float64{res.Timing.ConnectMs}
		uss := []int64{res.Timing.TCPRTTMicros}
		for _, h := range res.Hops {
			tms, uss = append(tms, h.Timing.ConnectMs), append(uss, h.Timing.TCPRTTMicros)
		}
		for i := range tms {
			if uss[i] <= 0 || float64(uss[i]) > tms[i]*1000+1 {
				t.Fatalf("%s: connect %d: kernel %d µs, agent %v ms (%+v)", u, i, uss[i], tms[i], res)
			}
		}
		t.Logf("%s: kernel %v µs, agent %v ms", u, uss, tms)
		if res.Status != 200 || (len(res.Hops) == 0) != (u[:5] == "https") {
			t.Fatalf("%s: status %d, hops %+v", u, res.Status, res.Hops)
		}
		valid(t, "result-http.json", res)
	}
}
