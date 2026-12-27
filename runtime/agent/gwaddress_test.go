package agent_test

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"

	"go.cloud.me/test-agent/internal/testcert"
	"go.cloud.me/test-agent/netguard"
	"go.cloud.me/test-agent/runtime/agent"
)

// A gateway the center names has a public address, or no connection is made: neither
// the router at home nor a service on the computer itself can be reached so. The fake
// addresses of a proxy's DNS stand for public ones. A center in a private network may
// have its gateways there.
func TestGatewaysAreNotAtHome(t *testing.T) {
	for _, c := range []struct {
		name, center string
		last         string // where the center's last answer came from
		address      string
		refused      bool
	}{
		{"a public address", "https://center.example.com", "203.0.114.9", "45.76.10.1:443", false},
		{"public IPv6", "https://center.example.com", "", "[2606:4700::1]:443", false},
		{"the home router", "https://center.example.com", "203.0.114.9", "192.168.1.1:443", true},
		{"before any answer of the center", "https://center.example.com", "", "192.168.1.1:443", true},
		{"this computer", "https://center.example.com", "203.0.114.9", "127.0.0.1:8080", true},
		{"this computer, IPv6", "https://center.example.com", "203.0.114.9", "[::1]:8080", true},
		{"this computer, IPv4 in IPv6", "https://center.example.com", "203.0.114.9", "[::ffff:127.0.0.1]:8080", true},
		{"a neighbour by its link", "https://center.example.com", "203.0.114.9", "[fe80::1%en0]:443", true},
		{"the home network's own IPv6", "https://center.example.com", "203.0.114.9", "[fd12:3456::1]:443", true},
		{"a cloud's data for its machines", "https://center.example.com", "203.0.114.9", "169.254.169.254:80", true},
		{"a fake address of a proxy", "https://center.example.com", "198.18.0.7", "198.18.3.4:443", false},
		{"behind a proxy, still not at home", "https://center.example.com", "198.18.0.7", "10.0.0.1:443", true},
		{"a company's center by its address", "https://10.1.1.1", "", "10.1.1.2:443", false},
		{"by a local name", "https://center.corp", "", "10.1.1.2:443", false},
		{"by a public name with a private address", "https://center.example.com", "10.1.1.1", "10.1.1.2:443", false},
		{"no address", "https://center.example.com", "", "gateway:443", true},
	} {
		control := agent.GatewayControlForTest(c.center, c.last)
		err := control("tcp", c.address, nil)
		if (err != nil) != c.refused || err != nil && !netguard.IsBlocked(err) {
			t.Errorf("%s: %v, want refused %v", c.name, err, c.refused)
		}
	}
}

// The check is made by every connection to a gateway: the measuring of the distances,
// the session and the probes.
func TestEveryGatewayConnectionIsChecked(t *testing.T) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	came := make(chan struct{}, 10)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			came <- struct{}{}
			c.Close()
		}
	}()
	for name, err := range agent.DialGatewayForTest(context.Background(), t.TempDir(), "https://center.example.com", netip.MustParseAddrPort(l.Addr().String())) {
		if !netguard.IsBlocked(err) {
			t.Errorf("%s: %v, want a refusal", name, err)
		}
	}
	select {
	case <-came:
		t.Error("a connection was made")
	default:
	}
	for name, err := range agent.DialGatewayForTest(context.Background(), t.TempDir(), "https://127.0.0.1", netip.MustParseAddrPort(l.Addr().String())) {
		if err == nil || netguard.IsBlocked(err) {
			t.Errorf("%s with a center on this computer: %v, want a connection that fails later", name, err)
		}
	}
}

// Whether the center is in a private network counts from an answer with its
// certificate, never from a connection: a wrong DNS answer leads that to any computer at
// home, and would switch the check off. It is kept with the gateway list, so that a
// company's node finds its gateways after a restart while its center is down.
func TestTheCenterIsInsideByItsAnswer(t *testing.T) {
	const center, atHome = "https://center.example.com", "192.168.1.1:443"
	ca, other := testcert.NewCA(t), testcert.NewCA(t)
	version := 1 // of HTTP
	serve := func(ca *testcert.CA, name string, status int) string {
		want := version
		srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.ProtoMajor != want {
				t.Errorf("asked by %s, want HTTP/%d", r.Proto, want)
			}
			w.WriteHeader(status)
			_, _ = io.WriteString(w, `{"gateways":[{"id":"gw1","url":"wss://gw1.example.com/v1/ws","region":"x"}],"fallback_url":"wss://agent.example.com/v1/ws","min_agent_version":"","upgrade":null}`)
		}))
		srv.TLS, srv.EnableHTTP2 = &tls.Config{Certificates: []tls.Certificate{ca.Leaf(t, time.Time{}, time.Time{}, name)}}, want == 2
		srv.StartTLS()
		t.Cleanup(srv.Close)
		return srv.Listener.Addr().String()
	}
	l, err := net.Listen("tcp4", "127.0.0.1:0") // takes connections and says nothing of TLS
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	http1 := serve(ca, "center.example.com", 200)
	version = 2
	http2, http2Bad := serve(ca, "center.example.com", 200), serve(other, "center.example.com", 200)
	version = 1
	for _, c := range []struct {
		name, at string
		inside   bool
	}{
		{"the center itself, in a private network", http1, true},
		{"the center itself, by HTTP/2", http2, true},
		{"by HTTP/2 without its certificate", http2Bad, false},
		{"a computer at home without its certificate", serve(other, "center.example.com", 200), false},
		{"one with a certificate for another name", serve(ca, "nas.example.com", 200), false},
		{"one that takes the connection and no more", l.Addr().String(), false},
		{"the center's error page", serve(ca, "center.example.com", 503), false},
	} {
		dir := t.TempDir()
		a := agent.NewCenterForTest(dir, center, ca.Pool, c.at)
		b := a.Bootstrap(t.Context())
		if a.Refuses(atHome) == c.inside {
			t.Errorf("%s: want a gateway at home refused %v", c.name, !c.inside)
		}
		if (len(b.Gateways) == 1) != c.inside {
			t.Errorf("%s: gateways %v", c.name, b.Gateways)
		}
		// After a restart, with a center that cannot be reached.
		a = agent.NewCenterForTest(dir, center, ca.Pool, "127.0.0.1:1")
		if !a.Refuses(atHome) {
			t.Errorf("%s: a gateway at home before the list is read", c.name)
		}
		if b = a.Bootstrap(t.Context()); a.Refuses(atHome) == c.inside || (len(b.Gateways) == 1) != c.inside {
			t.Errorf("%s, after a restart: want a gateway at home refused %v; gateways %v", c.name, !c.inside, b.Gateways)
		}
	}
}
