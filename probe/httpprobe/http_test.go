package httpprobe

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.cloud.me/test-agent/internal/testcert"
	"go.cloud.me/test-agent/netguard"
	"go.cloud.me/test-agent/netguard/netguardtest"
	"go.cloud.me/test-agent/probe/core"
	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/proto/schemacheck"
)

const testUA = "CloudMeTest/9.9.9 (+https://www.cloud.me/bot)"

var lo = netip.MustParseAddr("127.0.0.1")

// valid fails the test unless v, marshalled to JSON, matches the protocol
// schema file (proto/schemacheck).
func valid(t *testing.T, schema string, v any) {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if err := schemacheck.ValidateFile(schema, b); err != nil {
		t.Fatalf("%s: %v", schema, err)
	}
}

// mapResolver answers names from a table; the i-th lookup of a name gets
// the i-th address (the last one repeats). It counts lookups per name.
type mapResolver struct {
	mu    sync.Mutex
	names map[string][]string
	calls map[string]int
}

func newResolver(names map[string][]string) *mapResolver {
	return &mapResolver{names: names, calls: map[string]int{}}
}

func (r *mapResolver) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls[host]++
	seq := r.names[host]
	if len(seq) == 0 {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	return []netip.Addr{netip.MustParseAddr(seq[min(r.calls[host], len(seq))-1])}, nil
}

func (r *mapResolver) count(host string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.calls[host]
}

func testEnv(t *testing.T, r netguard.Resolver, roots *x509.CertPool) Env {
	return Env{Guard: netguardtest.Loopback(t, lo), Resolver: r, UserAgent: testUA, RootCAs: roots}
}

func params(url string) proto.HTTPParams {
	return proto.HTTPParams{URL: url, Method: "GET", HTTPVersion: "auto", TimeoutMs: proto.HTTPTimeoutMs}
}

const page = "<!doctype html><html><head><TITLE lang=en>\n  Hello &amp;\n World </TITLE></head><body>keyword-one</body></html>"

func TestGETPlainHTTP(t *testing.T) {
	var gotUA, gotCookie, gotReferer string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUA, gotCookie, gotReferer = r.UserAgent(), r.Header.Get("Cookie"), r.Header.Get("Referer")
		w.Header().Set("X-Test", "yes")
		fmt.Fprint(w, page)
	}))
	defer srv.Close()
	port := netip.MustParseAddrPort(srv.Listener.Addr().String()).Port()
	r := newResolver(map[string][]string{"site.test": {"127.0.0.1"}})
	p := params(fmt.Sprintf("http://site.test:%d/", port))
	p.Headers = []proto.Header{{Name: "User-Agent", Value: "MyTool/1.0"}, {Name: "Cookie", Value: "a=b"}, {Name: "Referer", Value: "https://ref.example/"}}
	p.Keywords = []string{"keyword-one", "absent"}
	res, err := Run(context.Background(), testEnv(t, r, nil), p)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(page))
	if res.Status != 200 || res.Proto != "HTTP/1.1" || res.RemoteIP != "127.0.0.1" || res.BodyBytes != int64(len(page)) ||
		res.Truncated || res.BodySHA256 != hex.EncodeToString(sum[:]) || res.Title != "Hello & World" {
		t.Fatalf("result = %+v", res)
	}
	if !slices.Equal(res.MatchedKeywords, []string{"keyword-one"}) {
		t.Fatalf("keywords = %v", res.MatchedKeywords)
	}
	if res.Headers["X-Test"][0] != "yes" || res.TLS != nil || len(res.Hops) != 0 {
		t.Fatalf("headers/tls/hops = %v %v %v", res.Headers, res.TLS, res.Hops)
	}
	if gotUA != testUA+" MyTool/1.0" || gotCookie != "a=b" || gotReferer != "https://ref.example/" {
		t.Fatalf("server saw UA %q cookie %q referer %q", gotUA, gotCookie, gotReferer)
	}
	tm := res.Timing
	if tm.ConnectMs <= 0 || tm.TLSMs != 0 || tm.TotalMs < tm.ConnectMs+tm.TTFBMs || res.SpeedBps <= 0 {
		t.Fatalf("timing = %+v speed %v", tm, res.SpeedBps)
	}
	if r.count("site.test") != 1 {
		t.Fatalf("lookups = %d, want 1", r.count("site.test"))
	}
	valid(t, "result-http.json", res)
}

// TestDefaultUserAgentAndHEAD: no user agent from the center, or one that
// does not start with CloudMeTest/, gives the default.
func TestDefaultUserAgentAndHEAD(t *testing.T) {
	var gotUA, gotMethod string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUA, gotMethod = r.UserAgent(), r.Method
		fmt.Fprint(w, page)
	}))
	defer srv.Close()
	for _, centerUA := range []string{"", "Mozilla/5.0 (Windows NT 10.0)", "cloudmetest/1.0"} {
		env := testEnv(t, net.DefaultResolver, nil)
		env.UserAgent = centerUA
		p := params(srv.URL)
		p.Method = "HEAD"
		res, err := Run(context.Background(), env, p)
		if err != nil {
			t.Fatal(err)
		}
		if gotMethod != "HEAD" || gotUA != DefaultUserAgent() || !strings.HasPrefix(gotUA, "CloudMeTest/") ||
			!strings.HasSuffix(gotUA, "(+https://www.cloud.me/bot)") {
			t.Fatalf("center UA %q: server saw %s with UA %q", centerUA, gotMethod, gotUA)
		}
		if res.BodyBytes != 0 || res.BodySHA256 != "" || res.Title != "" || res.Timing.DNSMs != 0 {
			t.Fatalf("HEAD result = %+v", res)
		}
	}
}

func TestBodyCapAndHash(t *testing.T) {
	big := strings.Repeat("0123456789abcdef", (3<<20)/16)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, big) }))
	defer srv.Close()
	res, err := Run(context.Background(), testEnv(t, net.DefaultResolver, nil), params(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(big[:proto.MaxBodyBytes]))
	if res.BodyBytes != proto.MaxBodyBytes || !res.Truncated || res.BodySHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("bytes %d truncated %v sha %s", res.BodyBytes, res.Truncated, res.BodySHA256)
	}
	exact := strings.Repeat("x", proto.MaxBodyBytes)
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, exact) }))
	defer srv2.Close()
	res, err = Run(context.Background(), testEnv(t, net.DefaultResolver, nil), params(srv2.URL))
	if err != nil || res.BodyBytes != proto.MaxBodyBytes || res.Truncated {
		t.Fatalf("exactly 2 MiB must not be truncated: %d %v %v", res.BodyBytes, res.Truncated, err)
	}
}

// TestBodyEndRecordedAtCap: the download ends when 2 MB are read; waiting for
// the one extra byte that tells "truncated" must not count.
func TestBodyEndRecordedAtCap(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(make([]byte, proto.MaxBodyBytes))
		w.(http.Flusher).Flush()
		time.Sleep(500 * time.Millisecond)
		w.Write([]byte("x"))
	}))
	defer srv.Close()
	res, err := Run(context.Background(), testEnv(t, net.DefaultResolver, nil), params(srv.URL))
	if err != nil || !res.Truncated || res.BodyBytes != proto.MaxBodyBytes {
		t.Fatalf("result = %+v, %v", res, err)
	}
	if res.Timing.TotalMs >= 400 || res.Timing.DownloadMs >= 400 {
		t.Fatalf("timing %+v: the download must end when 2 MB are read, not after the extra byte", res.Timing)
	}
}

// TestPortOutOfRange: uint16 would wrap 65616 to 80.
func TestPortOutOfRange(t *testing.T) {
	for _, u := range []string{"http://127.0.0.1:65616/", "http://127.0.0.1:0/", "http://site.test:99999/"} {
		_, err := Run(context.Background(), testEnv(t, newResolver(map[string][]string{"site.test": {"127.0.0.1"}}), nil), params(u))
		var f *core.Failure
		if !errors.As(err, &f) || f.Status != proto.StatusFailed || f.Code != proto.CodeHTTPFailed {
			t.Errorf("%s: err = %v, want failed/http_failed", u, err)
		}
	}
}

// tlsServer serves page over TLS for site.test and 127.0.0.1 with HTTP/2 enabled.
func tlsServer(t *testing.T, ca *testcert.CA) (*httptest.Server, uint16) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, page) }))
	srv.EnableHTTP2 = true
	srv.TLS = &tls.Config{
		Certificates: []tls.Certificate{ca.Leaf(t, time.Time{}, time.Time{}, "site.test", "127.0.0.1")},
		NextProtos:   []string{"h2", "http/1.1"},
	}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv, netip.MustParseAddrPort(srv.Listener.Addr().String()).Port()
}

func TestHTTPSVersionsAndCertChain(t *testing.T) {
	ca := testcert.NewCA(t)
	_, port := tlsServer(t, ca)
	r := newResolver(map[string][]string{"site.test": {"127.0.0.1"}})
	url := fmt.Sprintf("https://site.test:%d/", port)
	for _, c := range []struct{ version, proto, alpn string }{
		{"auto", "HTTP/2.0", "h2"},
		{"2", "HTTP/2.0", "h2"},
		{"1.1", "HTTP/1.1", "http/1.1"},
	} {
		p := params(url)
		p.HTTPVersion = c.version
		res, err := Run(context.Background(), testEnv(t, r, ca.Pool), p)
		if err != nil {
			t.Fatalf("%s: %v", c.version, err)
		}
		if res.Proto != c.proto || res.TLS == nil || res.TLS.ALPN != c.alpn || res.TLS.Version != "TLS 1.3" {
			t.Fatalf("%s: proto %s tls %+v", c.version, res.Proto, res.TLS)
		}
		if len(res.TLS.Certs) != 2 || !slices.Contains(res.TLS.Certs[0].SANs, "site.test") ||
			res.TLS.Certs[1].Subject != "CN=Cloud.me Test CA" || res.TLS.Certs[0].NotAfter <= time.Now().Unix() {
			t.Fatalf("%s: certs %+v", c.version, res.TLS.Certs)
		}
		if res.Timing.TLSMs <= 0 || res.Timing.ConnectMs <= 0 || res.Title != "Hello & World" {
			t.Fatalf("%s: timing %+v title %q", c.version, res.Timing, res.Title)
		}
		valid(t, "result-http.json", res)
	}
}

func TestHTTPSBadCertificates(t *testing.T) {
	ca := testcert.NewCA(t)
	_, port := tlsServer(t, ca)
	r := newResolver(map[string][]string{"site.test": {"127.0.0.1"}, "other.test": {"127.0.0.1"}})
	cases := []struct {
		name  string
		url   string
		roots *x509.CertPool
	}{
		{"unknown authority", fmt.Sprintf("https://site.test:%d/", port), x509.NewCertPool()},
		{"wrong host", fmt.Sprintf("https://other.test:%d/", port), ca.Pool},
	}
	for _, c := range cases {
		res, err := Run(context.Background(), testEnv(t, r, c.roots), params(c.url))
		var f *core.Failure
		if !errors.As(err, &f) || f.Code != proto.CodeTLSFailed || f.Status != proto.StatusFailed {
			t.Fatalf("%s: err = %v, want failed/tls_failed", c.name, err)
		}
		if res == nil || res.TLS == nil || len(res.TLS.Certs) == 0 || res.RemoteIP != "127.0.0.1" {
			t.Fatalf("%s: partial result must carry the chain: %+v", c.name, res)
		}
	}
	expired := testcert.NewCA(t)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{expired.Leaf(t, time.Now().Add(-48*time.Hour), time.Now().Add(-24*time.Hour), "127.0.0.1")}}
	srv.StartTLS()
	defer srv.Close()
	res, err := Run(context.Background(), testEnv(t, net.DefaultResolver, expired.Pool), params(srv.URL))
	if st, code := core.Classify(context.Background(), err, proto.CodeHTTPFailed); code != proto.CodeTLSFailed || st != proto.StatusFailed {
		t.Fatalf("expired: %v → %s/%s", err, st, code)
	}
	if res == nil || res.TLS == nil || res.TLS.Certs[0].NotAfter > time.Now().Unix() {
		t.Fatalf("expired: chain = %+v", res)
	}
}

func TestH2CPriorKnowledge(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, r.Proto) }))
	srv.Config.Protocols = new(http.Protocols)
	srv.Config.Protocols.SetHTTP1(true)
	srv.Config.Protocols.SetUnencryptedHTTP2(true)
	srv.Start()
	defer srv.Close()
	p := params(srv.URL)
	p.HTTPVersion = "2"
	res, err := Run(context.Background(), testEnv(t, net.DefaultResolver, nil), p)
	if err != nil || res.Proto != "HTTP/2.0" {
		t.Fatalf("h2c: %+v, %v", res, err)
	}
}

func TestResolveIPSkipsDNS(t *testing.T) {
	ca := testcert.NewCA(t)
	_, port := tlsServer(t, ca)
	r := newResolver(map[string][]string{}) // site.test does not resolve at all
	p := params(fmt.Sprintf("https://site.test:%d/", port))
	p.ResolveIP = "127.0.0.1"
	res, err := Run(context.Background(), testEnv(t, r, ca.Pool), p)
	if err != nil || res.Status != 200 || res.Timing.DNSMs != 0 || r.count("site.test") != 0 {
		t.Fatalf("resolve_ip: %+v, %v, lookups %d", res, err, r.count("site.test"))
	}
	p.ResolveIP = "10.0.0.1"
	if _, err := Run(context.Background(), testEnv(t, r, ca.Pool), p); !netguard.IsBlocked(err) {
		t.Fatalf("private resolve_ip: %v, want blocked", err)
	}
}

func TestDNSFailureAndRefused(t *testing.T) {
	r := newResolver(map[string][]string{})
	_, err := Run(context.Background(), testEnv(t, r, nil), params("http://nx.test/"))
	if st, code := core.Classify(context.Background(), err, proto.CodeHTTPFailed); code != proto.CodeDNSFailed || st != proto.StatusFailed {
		t.Fatalf("nx: %v → %s/%s", err, st, code)
	}
	l, _ := net.Listen("tcp4", "127.0.0.1:0")
	addr := l.Addr().String()
	l.Close()
	res, err := Run(context.Background(), testEnv(t, net.DefaultResolver, nil), params("http://"+addr+"/"))
	if st, code := core.Classify(context.Background(), err, proto.CodeHTTPFailed); code != proto.CodeConnectRefused || st != proto.StatusFailed {
		t.Fatalf("refused: %v → %s/%s", err, st, code)
	}
	if res == nil || res.RemoteIP != "127.0.0.1" {
		t.Fatalf("refused: partial result %+v", res)
	}
}

// flipGuard passes the first address check and refuses every later one: the
// target check in Resolve (or of resolve_ip) succeeds, the dialer's Control
// re-check refuses.
type flipGuard struct {
	mu    sync.Mutex
	inner netguard.Checker
	calls int
}

func (g *flipGuard) Check(ip netip.Addr) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.calls++
	if g.calls == 1 {
		return g.inner.Check(ip)
	}
	return &netguard.BlockedError{IP: ip, Reason: netguard.ReasonLocalSubnet}
}

func (g *flipGuard) count() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.calls
}

// TestBlockedAtDialIsBlockedByPolicy: a *netguard.BlockedError raised by the
// dialer's Control re-check inside http.Transport must reach the caller
// reachable through errors.As and classify as failed/blocked_by_policy, not as
// connect_failed or http_failed, on every transport path; the request must
// never be sent. The address the re-check refused is not reported as the
// remote IP either: the guard refused it, so it is the node's side of the
// network (its subnets, gateways or own public address) as far as the node
// knows.
func TestBlockedAtDialIsBlockedByPolicy(t *testing.T) {
	var served atomic.Int32
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		served.Add(1)
		fmt.Fprint(w, page)
	}))
	defer plain.Close()
	ca := testcert.NewCA(t)
	_, tlsPort := tlsServer(t, ca)
	plainPort := netip.MustParseAddrPort(plain.Listener.Addr().String()).Port()
	cases := []struct {
		name, url, version, resolveIP string
	}{
		{"http by name", fmt.Sprintf("http://site.test:%d/", plainPort), "auto", ""},
		{"http literal", plain.URL, "auto", ""},
		{"http pinned", fmt.Sprintf("http://site.test:%d/", plainPort), "auto", "127.0.0.1"},
		{"h2c", plain.URL, "2", ""},
		{"https auto", fmt.Sprintf("https://site.test:%d/", tlsPort), "auto", ""},
		{"https 1.1", fmt.Sprintf("https://site.test:%d/", tlsPort), "1.1", ""},
	}
	for _, c := range cases {
		g := &flipGuard{inner: netguardtest.Loopback(t, lo)}
		env := testEnv(t, newResolver(map[string][]string{"site.test": {"127.0.0.1"}}), ca.Pool)
		env.Guard = g
		p := params(c.url)
		p.HTTPVersion, p.ResolveIP = c.version, c.resolveIP
		res, err := Run(context.Background(), env, p)
		if !netguard.IsBlocked(err) {
			t.Errorf("%s: err = %v, want a *netguard.BlockedError in the chain", c.name, err)
		}
		if res != nil && res.RemoteIP != "" {
			t.Errorf("%s: remote_ip = %q, want none for a refused address", c.name, res.RemoteIP)
		}
		if st, code := core.Classify(context.Background(), err, proto.CodeHTTPFailed); st != proto.StatusFailed || code != proto.CodeBlockedByPolicy {
			t.Errorf("%s: %v → %s/%s, want failed/blocked_by_policy", c.name, err, st, code)
		}
		if g.count() != 2 {
			t.Errorf("%s: %d address checks, want 2 (target check, then the dialer's re-check)", c.name, g.count())
		}
	}
	if n := served.Load(); n != 0 {
		t.Errorf("%d requests reached the server, want 0", n)
	}
}

// TestBlockedTargetBeforeDial: a name that resolves to a blocked address is
// refused by Resolve already; nothing is dialed.
func TestBlockedTargetBeforeDial(t *testing.T) {
	r := newResolver(map[string][]string{"private.test": {"10.0.0.1"}})
	_, err := Run(context.Background(), testEnv(t, r, nil), params("http://private.test/"))
	if st, code := core.Classify(context.Background(), err, proto.CodeHTTPFailed); st != proto.StatusFailed || code != proto.CodeBlockedByPolicy {
		t.Fatalf("%v → %s/%s, want failed/blocked_by_policy", err, st, code)
	}
}

// tlsServerALPN serves page over TLS for site.test and 127.0.0.1 and answers
// ALPN like the given NextProtos say; nil means "no ALPN at all" (the server
// ignores the client's offer, like Apache mod_ssl without h2). A non-nil list
// without h2 makes a Go server reject an h2-only offer with the TLS alert
// no_application_protocol (like Go and nginx >= 1.21.4). served counts the
// HTTP requests that reached the handler.
func tlsServerALPN(t *testing.T, ca *testcert.CA, nextProtos []string, served *atomic.Int32) uint16 {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		served.Add(1)
		fmt.Fprint(w, page)
	}))
	// httptest's StartTLS always fills in NextProtos; wrapping the listener
	// ourselves keeps an empty list empty.
	srv.Listener = tls.NewListener(srv.Listener, &tls.Config{
		Certificates: []tls.Certificate{ca.Leaf(t, time.Time{}, time.Time{}, "site.test", "127.0.0.1")},
		NextProtos:   nextProtos,
	})
	srv.Start()
	t.Cleanup(srv.Close)
	return netip.MustParseAddrPort(srv.Listener.Addr().String()).Port()
}

// TestHTTP2OnlyNeedsH2OverTLS: http_version "2" means only h2. A server that
// does not negotiate h2 ends the task as failed/http_failed whether it
// answers the ALPN offer with nothing (the transport would have carried on
// over HTTP/1.1) or with the alert no_application_protocol, and no request
// is sent. The partial result keeps the remote IP and, when the handshake got
// that far, the certificate chain. Versions auto and 1.1 are not affected.
func TestHTTP2OnlyNeedsH2OverTLS(t *testing.T) {
	ca := testcert.NewCA(t)
	r := newResolver(map[string][]string{"site.test": {"127.0.0.1"}})
	cases := []struct {
		name       string
		nextProtos []string
		wantChain  bool // no ALPN: the handshake completes up to the certificates
	}{
		{"server without ALPN", nil, true},
		{"server alerts no_application_protocol", []string{"http/1.1"}, false},
	}
	for _, c := range cases {
		var served atomic.Int32
		url := fmt.Sprintf("https://site.test:%d/", tlsServerALPN(t, ca, c.nextProtos, &served))
		p := params(url)
		p.HTTPVersion = "2"
		res, err := Run(context.Background(), testEnv(t, r, ca.Pool), p)
		var f *core.Failure
		if !errors.As(err, &f) || f.Status != proto.StatusFailed || f.Code != proto.CodeHTTPFailed {
			t.Errorf("%s: err = %v, want failed/http_failed", c.name, err)
		}
		if msg := core.SafeMessage(err); !strings.Contains(msg, "HTTP/2") {
			t.Errorf("%s: message %q does not say HTTP/2 is unsupported", c.name, msg)
		}
		if res == nil || res.RemoteIP != "127.0.0.1" || res.Timing.ConnectMs <= 0 {
			t.Fatalf("%s: partial result = %+v", c.name, res)
		}
		if c.wantChain != (res.TLS != nil && len(res.TLS.Certs) > 0) {
			t.Errorf("%s: certificate chain in partial result = %+v, want present = %v", c.name, res.TLS, c.wantChain)
		}
		valid(t, "result-http.json", res)
		if n := served.Load(); n != 0 {
			t.Errorf("%s: %d requests reached the server, want 0", c.name, n)
		}
		// auto and 1.1 still work against the same server, over HTTP/1.1.
		for _, version := range []string{"auto", "1.1"} {
			p.HTTPVersion = version
			res, err := Run(context.Background(), testEnv(t, r, ca.Pool), p)
			if err != nil || res.Status != 200 || res.Proto != "HTTP/1.1" {
				t.Errorf("%s, version %s: %+v, %v", c.name, version, res, err)
			}
		}
	}
}
