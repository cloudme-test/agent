package httpprobe

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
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
)

// redirectServer serves /r/<n> (n > 0) as a redirect to /r/<n-1> with
// status 308, 307, 301, 302 for n mod 4 = 3, 2, 1, 0, and /r/0 as 200.
// /to?u=<url>&code=<n> redirects to any location (default 302); /long
// redirects to a path longer than 2048 bytes. seen maps
// "<Host header><path>" to "<Cookie>|<User-Agent>|<method>".
func redirectServer(t *testing.T) (*httptest.Server, uint16, *sync.Map) {
	seen := &sync.Map{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen.Store(r.Host+r.URL.Path, r.Header.Get("Cookie")+"|"+r.UserAgent()+"|"+r.Method)
		if r.URL.Path == "/to" {
			code := http.StatusFound
			fmt.Sscan(r.URL.Query().Get("code"), &code)
			http.Redirect(w, r, r.URL.Query().Get("u"), code)
			return
		}
		if r.URL.Path == "/long" {
			http.Redirect(w, r, "/"+strings.Repeat("a", 2100), http.StatusFound)
			return
		}
		var n int
		if _, err := fmt.Sscanf(r.URL.Path, "/r/%d", &n); err == nil && n > 0 {
			codes := []int{http.StatusFound, http.StatusMovedPermanently, http.StatusTemporaryRedirect, http.StatusPermanentRedirect}
			http.Redirect(w, r, fmt.Sprintf("/r/%d", n-1), codes[n%len(codes)])
			return
		}
		fmt.Fprint(w, "done")
	}))
	t.Cleanup(srv.Close)
	return srv, netip.MustParseAddrPort(srv.Listener.Addr().String()).Port(), seen
}

func TestRedirectChain(t *testing.T) {
	_, port, _ := redirectServer(t)
	r := newResolver(map[string][]string{"site.test": {"127.0.0.1"}})
	p := params(fmt.Sprintf("http://site.test:%d/r/3", port))
	p.MaxRedirects = 5
	res, err := Run(context.Background(), testEnv(t, r, nil), p)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != 200 || len(res.Hops) != 3 || res.URL != fmt.Sprintf("http://site.test:%d/r/0", port) {
		t.Fatalf("result = %+v", res)
	}
	want := []int{http.StatusPermanentRedirect, http.StatusTemporaryRedirect, http.StatusMovedPermanently}
	for i, h := range res.Hops {
		if h.Status != want[i] || h.RemoteIP != "127.0.0.1" || h.Timing.TotalMs <= 0 {
			t.Errorf("hop %d = %+v", i, h)
		}
	}
	// The name is looked up once, and what took no lookup says so.
	if r.count("site.test") != 1 {
		t.Fatalf("lookups = %d, want 1", r.count("site.test"))
	}
	for i, tm := range []proto.HTTPTiming{res.Hops[0].Timing, res.Hops[1].Timing, res.Hops[2].Timing, res.Timing} {
		if known := tm.DNSClock == proto.DNSClockEarlier && tm.DNSMs == 0; known != (i > 0) || tm.DNSWaitMs != 0 {
			t.Errorf("request %d: %+v", i, tm)
		}
	}
	valid(t, "result-http.json", res)
}

func TestRedirectLimit(t *testing.T) {
	srv, _, _ := redirectServer(t)
	for _, c := range []struct {
		max, hops, status int
	}{
		{0, 0, http.StatusPermanentRedirect},
		{1, 1, http.StatusTemporaryRedirect},
		{2, 2, http.StatusMovedPermanently},
	} {
		p := params(srv.URL + "/r/3")
		p.MaxRedirects = c.max
		res, err := Run(context.Background(), testEnv(t, net.DefaultResolver, nil), p)
		if err != nil || len(res.Hops) != c.hops || res.Status != c.status {
			t.Errorf("max %d: hops %d status %d err %v", c.max, len(res.Hops), res.Status, err)
		}
	}
}

// TestRedirectToBlockedTargets is the "redirect to a private address" part of
// the "must block" suite: the first hop is allowed, every second hop must be
// refused before a packet is sent, and the hops so far are kept.
func TestRedirectToBlockedTargets(t *testing.T) {
	netguardtest.NeedLoopback(t, "127.0.0.2")
	srv, _, _ := redirectServer(t)
	trap, err := net.Listen("tcp4", "127.0.0.2:0")
	if err != nil {
		t.Fatal(err)
	}
	defer trap.Close()
	var trapped atomic.Int32
	go func() {
		for {
			c, err := trap.Accept()
			if err != nil {
				return
			}
			trapped.Add(1)
			c.Close()
		}
	}()
	trapPort := netip.MustParseAddrPort(trap.Addr().String()).Port()
	r := newResolver(map[string][]string{"lan.test": {"192.168.1.1"}, "meta.test": {"169.254.169.254"}})
	for _, loc := range []string{
		"http://10.0.0.1/",
		"http://192.168.1.1/admin",
		"http://169.254.169.254/latest/meta-data/",
		"http://100.100.100.200/latest/meta-data/",
		"http://[fd00:ec2::254]/latest/meta-data/",
		"http://[::1]/",
		"http://[::ffff:127.0.0.2]:" + fmt.Sprint(trapPort) + "/",
		"http://127.0.0.2:" + fmt.Sprint(trapPort) + "/",
		"http://2130706434:" + fmt.Sprint(trapPort) + "/", // 127.0.0.2 in decimal
		"http://0x7f000002:" + fmt.Sprint(trapPort) + "/",
		"http://0177.0.0.2:" + fmt.Sprint(trapPort) + "/",
		"http://0.0.0.0:" + fmt.Sprint(trapPort) + "/",
		"http://lan.test/",
		"http://meta.test/computeMetadata/v1/",
	} {
		p := params(srv.URL + "/to?u=" + loc)
		p.MaxRedirects = 3
		res, err := Run(context.Background(), testEnv(t, r, nil), p)
		var f *core.Failure
		if !errors.As(err, &f) || f.Code != proto.CodeBlockedByPolicy || f.Status != proto.StatusFailed {
			t.Errorf("%s: err = %v, want failed/blocked_by_policy", loc, err)
			continue
		}
		if res == nil || len(res.Hops) != 1 || res.Hops[0].Status != http.StatusFound {
			t.Errorf("%s: partial result = %+v", loc, res)
		}
	}
	if n := trapped.Load(); n != 0 {
		t.Fatalf("the trap listener on 127.0.0.2 accepted %d connections", n)
	}
}

func TestRedirectDropsCredentialsAcrossHosts(t *testing.T) {
	_, port, seen := redirectServer(t)
	r := newResolver(map[string][]string{"site.test": {"127.0.0.1"}, "other.test": {"127.0.0.1"}})
	target := fmt.Sprintf("http://other.test:%d/r/0", port)
	p := params(fmt.Sprintf("http://site.test:%d/to?u=%s&code=303", port, target))
	p.MaxRedirects = 1
	p.Method = "HEAD"
	p.Headers = []proto.Header{{Name: "Cookie", Value: "session=1"}, {Name: "Authorization", Value: "Bearer x"}}
	res, err := Run(context.Background(), testEnv(t, r, nil), p)
	if err != nil || res.Status != 200 {
		t.Fatalf("%+v, %v", res, err)
	}
	first, _ := seen.Load(fmt.Sprintf("site.test:%d/to", port))
	second, _ := seen.Load(fmt.Sprintf("other.test:%d/r/0", port))
	if first != "session=1|"+testUA+"|HEAD" || second != "|"+testUA+"|HEAD" {
		t.Fatalf("first hop saw %q, second hop saw %q", first, second)
	}
}

// credServer serves a table of redirects (path → Location, 302) and records
// the credentials every request carried, "<Cookie>|<Authorization>", by path.
// Over one listener it speaks TLS when the first byte is a TLS handshake and
// plain HTTP otherwise, so one host:port can be reached over https and http.
type credServer struct {
	port uint16
	mu   sync.Mutex
	seen map[string]string
}

func (c *credServer) creds(path string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.seen[path]
	return v, ok
}

// sniffListener hands out TLS connections for TLS clients and the raw
// connection for everyone else.
type sniffListener struct {
	net.Listener
	cfg *tls.Config
}

type replayConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *replayConn) Read(b []byte) (int, error) { return c.r.Read(b) }

func (l sniffListener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		br := bufio.NewReader(c)
		first, err := br.Peek(1)
		if err != nil {
			c.Close()
			continue
		}
		rc := &replayConn{Conn: c, r: br}
		if first[0] == 0x16 { // TLS handshake record
			return tls.Server(rc, l.cfg), nil
		}
		return rc, nil
	}
}

func newCredServer(t *testing.T, ca *testcert.CA, routes map[string]string) *credServer {
	t.Helper()
	cs := &credServer{seen: map[string]string{}}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	cfg := &tls.Config{Certificates: []tls.Certificate{ca.Leaf(t, time.Time{}, time.Time{}, "site.test", "other.test", "127.0.0.1")}, NextProtos: []string{"http/1.1"}}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cs.mu.Lock()
		cs.seen[r.URL.Path] = r.Header.Get("Cookie") + "|" + r.Header.Get("Authorization")
		cs.mu.Unlock()
		if loc, ok := routes[r.URL.Path]; ok {
			http.Redirect(w, r, strings.ReplaceAll(loc, "{port}", fmt.Sprint(cs.port)), http.StatusFound)
			return
		}
		fmt.Fprint(w, "done")
	})}
	cs.port = netip.MustParseAddrPort(l.Addr().String()).Port()
	go srv.Serve(sniffListener{Listener: l, cfg: cfg})
	t.Cleanup(func() { srv.Close() })
	return cs
}

// TestRedirectCredentialRules: Cookie and Authorization from the task go to
// the first hop and follow a redirect only while the host (ASCII
// case-insensitive, no Unicode folding), the port and the security of the
// scheme stay as they were (curl, CVE-2022-27776). Once dropped they are not
// sent again by a later hop, not even back on the first host (Go,
// CVE-2024-45336).
func TestRedirectCredentialRules(t *testing.T) {
	const both = "session=1|Bearer x"
	const none = "|"
	ca := testcert.NewCA(t)
	hosts := map[string][]string{"site.test": {"127.0.0.1"}, "other.test": {"127.0.0.1"}, "xn--ite-f3a.test": {"127.0.0.1"},
		"SITE.Test": {"127.0.0.1"}} // a real resolver ignores case
	run := func(t *testing.T, start string) *proto.HTTPResult {
		t.Helper()
		p := params(start)
		p.MaxRedirects = 5
		p.HTTPVersion = "1.1"
		p.Headers = []proto.Header{{Name: "Cookie", Value: "session=1"}, {Name: "Authorization", Value: "Bearer x"}}
		res, err := Run(context.Background(), testEnv(t, newResolver(hosts), ca.Pool), p)
		if err != nil || res.Status != 200 {
			t.Fatalf("%+v, %v", res, err)
		}
		return res
	}
	expect := func(t *testing.T, cs *credServer, want map[string]string) {
		t.Helper()
		for path, w := range want {
			if got, ok := cs.creds(path); !ok || got != w {
				t.Errorf("%s: server saw %q (reached: %v), want %q", path, got, ok, w)
			}
		}
	}

	t.Run("https to http on the same host and port", func(t *testing.T) {
		cs := newCredServer(t, ca, map[string]string{"/a": "http://site.test:{port}/b"})
		run(t, fmt.Sprintf("https://site.test:%d/a", cs.port))
		expect(t, cs, map[string]string{"/a": both, "/b": none})
	})
	t.Run("port change on the same host", func(t *testing.T) {
		other := newCredServer(t, ca, nil)
		cs := newCredServer(t, ca, map[string]string{"/a": fmt.Sprintf("http://site.test:%d/b", other.port)})
		run(t, fmt.Sprintf("http://site.test:%d/a", cs.port))
		expect(t, cs, map[string]string{"/a": both})
		expect(t, other, map[string]string{"/b": none})
	})
	t.Run("port change over https", func(t *testing.T) {
		other := newCredServer(t, ca, nil)
		cs := newCredServer(t, ca, map[string]string{"/a": fmt.Sprintf("https://site.test:%d/b", other.port)})
		run(t, fmt.Sprintf("https://site.test:%d/a", cs.port))
		expect(t, cs, map[string]string{"/a": both})
		expect(t, other, map[string]string{"/b": none})
	})
	t.Run("A to B to A stays dropped", func(t *testing.T) {
		cs := newCredServer(t, ca, map[string]string{
			"/a": "http://other.test:{port}/b",
			"/b": "http://site.test:{port}/c",
			"/c": "http://site.test:{port}/d",
		})
		run(t, fmt.Sprintf("http://site.test:%d/a", cs.port))
		expect(t, cs, map[string]string{"/a": both, "/b": none, "/c": none, "/d": none})
	})
	t.Run("a downgrade is not undone by going back to https", func(t *testing.T) {
		cs := newCredServer(t, ca, map[string]string{
			"/a": "http://site.test:{port}/b",
			"/b": "https://site.test:{port}/c",
		})
		run(t, fmt.Sprintf("https://site.test:%d/a", cs.port))
		expect(t, cs, map[string]string{"/a": both, "/b": none, "/c": none})
	})
	t.Run("same host, scheme and port keep both", func(t *testing.T) {
		cs := newCredServer(t, ca, map[string]string{
			"/a": "http://site.test:{port}/b",
			"/b": "http://SITE.Test:{port}/c", // case does not make another host
			"/c": "/d",
		})
		run(t, fmt.Sprintf("http://site.test:%d/a", cs.port))
		expect(t, cs, map[string]string{"/a": both, "/b": both, "/c": both, "/d": both})
		cs = newCredServer(t, ca, map[string]string{"/a": "https://site.test:{port}/b"})
		run(t, fmt.Sprintf("https://site.test:%d/a", cs.port))
		expect(t, cs, map[string]string{"/a": both, "/b": both})
	})
	t.Run("upgrade to https on the same port keeps both", func(t *testing.T) {
		cs := newCredServer(t, ca, map[string]string{"/a": "https://site.test:{port}/b"})
		run(t, fmt.Sprintf("http://site.test:%d/a", cs.port))
		expect(t, cs, map[string]string{"/a": both, "/b": both})
	})
	t.Run("each hop is compared with the one before it", func(t *testing.T) {
		// http to https keeps them (an upgrade); https to http drops them, though
		// the last hop alone looks like the first one.
		cs := newCredServer(t, ca, map[string]string{
			"/a": "https://site.test:{port}/b",
			"/b": "http://site.test:{port}/c",
			"/c": "http://site.test:{port}/d",
		})
		run(t, fmt.Sprintf("http://site.test:%d/a", cs.port))
		expect(t, cs, map[string]string{"/a": both, "/b": both, "/c": none, "/d": none})
	})
	t.Run("Unicode case folding does not make the same host", func(t *testing.T) {
		// U+017F (long s) folds to "s" under strings.EqualFold.
		cs := newCredServer(t, ca, map[string]string{"/a": "http://ſite.test:{port}/b"})
		run(t, fmt.Sprintf("http://site.test:%d/a", cs.port))
		expect(t, cs, map[string]string{"/a": both, "/b": none})
	})
}

// TestCredentialsFollow pins the single-step rule: same host (ASCII case
// aside), same effective port, no step from https down to http.
func TestCredentialsFollow(t *testing.T) {
	for _, c := range []struct {
		from, to string
		want     bool
	}{
		{"https://a.test/", "https://a.test/x", true},
		{"https://a.test/", "https://A.TEST:443/x", true},
		{"http://a.test:8080/", "https://a.test:8080/", true}, // upgrade on an explicit port
		{"http://a.test/", "http://a.test:80/", true},
		{"https://a.test/", "http://a.test/", false},           // downgrade, and 443 to 80
		{"https://a.test:8443/", "http://a.test:8443/", false}, // downgrade alone
		{"http://a.test/", "https://a.test/", false},           // 80 to 443
		{"http://a.test:80/", "http://a.test:8080/", false},
		{"https://a.test/", "https://b.test/", false},
		{"https://a.test/", "https://sub.a.test/", false},
		{"http://site.test/", "http://ſite.test/", false}, // no Unicode folding
		{"http://a.test/", "http://a.test:70000/", false},
	} {
		from, to := mustURL(t, c.from), mustURL(t, c.to)
		if got := credentialsFollow(from, to); got != c.want {
			t.Errorf("%s -> %s: %v, want %v", c.from, c.to, got, c.want)
		}
	}
}

func mustURL(t *testing.T, s string) *url.URL {
	t.Helper()
	u, err := url.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// TestUnusableRedirects: a Location the probe must not follow ends the
// test with failed/http_failed and keeps the first hop (the port range and the
// 2048-byte URL limit hold for every hop).
func TestUnusableRedirects(t *testing.T) {
	_, port, _ := redirectServer(t)
	r := newResolver(map[string][]string{"site.test": {"127.0.0.1"}})
	for name, start := range map[string]string{
		"other scheme": "/to?u=" + url.QueryEscape("ftp://example.com/file"),
		"credentials":  "/to?u=" + url.QueryEscape("http://user:pw@site.test/"),
		"too long":     "/long",
		"port 70000":   "/to?u=" + url.QueryEscape("http://site.test:70000/"),
		"port 0":       "/to?u=" + url.QueryEscape("http://site.test:0/"),
	} {
		p := params(fmt.Sprintf("http://site.test:%d%s", port, start))
		p.MaxRedirects = 2
		res, err := Run(context.Background(), testEnv(t, r, nil), p)
		var f *core.Failure
		if !errors.As(err, &f) || f.Status != proto.StatusFailed || f.Code != proto.CodeHTTPFailed || res == nil || len(res.Hops) != 1 {
			t.Errorf("%s: %+v, %v", name, res, err)
		}
	}
}

// TestUnusableLocationIsNotRepeated: what the server wrote stays out of the
// result and of the message: a user name and a password, the name of a host in
// its own network. The result names the URL that sent the redirect.
func TestUnusableLocationIsNotRepeated(t *testing.T) {
	var location string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", location)
		w.WriteHeader(http.StatusFound)
	}))
	defer srv.Close()
	start := fmt.Sprintf("http://site.test:%d/start", netip.MustParseAddrPort(srv.Listener.Addr().String()).Port())
	r := newResolver(map[string][]string{"site.test": {"127.0.0.1"}})
	for _, location = range []string{"https://alice:s3cret@site.test/cb?token=xyz", "ftp://alice:s3cret@files.corp/", "//alice:s3cret@site.test/",
		"ftp://files.corp/archive", "https://alice:s3cret@site.test/%zz", "https:///alice", "http://" + strings.Repeat("\u00fc", 70) + ".alice.test/"} {
		p := params(start)
		p.MaxRedirects = 2
		res, err := Run(context.Background(), testEnv(t, r, nil), p)
		var f *core.Failure
		if !errors.As(err, &f) || f.Status != proto.StatusFailed || f.Code != proto.CodeHTTPFailed || res == nil || len(res.Hops) != 1 || res.URL != start {
			t.Errorf("%s: %+v, %v", location, res, err)
			continue
		}
		said := fmt.Sprintf("%+v %s", res, core.SafeMessage(err))
		for _, word := range []string{"alice", "s3cret", "token", "corp"} {
			if strings.Contains(said, word) {
				t.Errorf("%s: %q is repeated: %s", location, word, said)
			}
		}
		valid(t, "result-http.json", res)
	}
}

// TestRedirectToANameInOtherLetters: a Location with a name in other letters,
// as they are or percent-encoded, is followed under its ASCII form, which is
// what is looked up and shown; the host the test named is the same host in
// either form, so the task's Cookie goes along.
func TestRedirectToANameInOtherLetters(t *testing.T) {
	var location, cookie string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cookie = r.Header.Get("Cookie")
		if r.URL.Path == "/start" {
			w.Header().Set("Location", location)
			w.WriteHeader(http.StatusFound)
		}
	}))
	defer srv.Close()
	port := netip.MustParseAddrPort(srv.Listener.Addr().String()).Port()
	r := newResolver(map[string][]string{"site.test": {"127.0.0.1"}, "xn--bcher-kva.test": {"127.0.0.1"}})
	for _, c := range []struct{ from, to, cookie string }{
		{"site.test", "b\u00fccher.test", ""},
		{"site.test", "B\u00dcCHER.test", ""},
		{"site.test", "b%C3%BCcher.test", ""},
		{"xn--bcher-kva.test", "b\u00fccher.test", "a=b"},
	} {
		location = fmt.Sprintf("http://%s:%d/end", c.to, port)
		p := params(fmt.Sprintf("http://%s:%d/start", c.from, port))
		p.MaxRedirects, p.Headers = 1, []proto.Header{{Name: "Cookie", Value: "a=b"}}
		res, err := Run(context.Background(), testEnv(t, r, nil), p)
		if err != nil || res.Status != http.StatusOK || res.URL != fmt.Sprintf("http://xn--bcher-kva.test:%d/end", port) || cookie != c.cookie {
			t.Errorf("%s to %s: %+v, %v, cookie %q", c.from, c.to, res, err, cookie)
		}
	}
}

// TestDNSRebinding: the name answers 127.0.0.1 (allowed here) first and a
// private address afterwards. One test looks a name up once and connects to the
// checked address only, a redirect to the same name included: the second answer
// is never asked for.
func TestDNSRebinding(t *testing.T) {
	_, port, _ := redirectServer(t)
	for n := range 2 {
		r := newResolver(map[string][]string{"rebind.test": {"127.0.0.1", "10.0.0.5"}})
		p := params(fmt.Sprintf("http://rebind.test:%d/r/%d", port, n))
		p.MaxRedirects = 1
		res, err := Run(context.Background(), testEnv(t, r, nil), p)
		if err != nil || res.RemoteIP != "127.0.0.1" || len(res.Hops) != n || r.count("rebind.test") != 1 {
			t.Fatalf("%d redirects: %+v, %v, lookups %d", n, res, err, r.count("rebind.test"))
		}
	}
}

// refuseAfter allows an address the first times it is asked for.
type refuseAfter struct {
	netguard.Checker
	left atomic.Int32
}

func (g *refuseAfter) Check(a netip.Addr) error {
	if g.left.Add(-1) < 0 {
		return &netguard.BlockedError{IP: a, Reason: netguard.ReasonPrivate}
	}
	return g.Checker.Check(a)
}

// The address of a name that was looked up is used for the same name in another way of
// writing and for another port, not for another name, and is checked each time.
func TestKnownAddress(t *testing.T) {
	_, port, _ := redirectServer(t)
	_, port2, _ := redirectServer(t)
	for _, c := range []struct {
		to      string
		lookups int
	}{
		{fmt.Sprintf("http://SITE.test:%d/", port), 1},
		{fmt.Sprintf("http://site.test.:%d/", port), 1},
		{fmt.Sprintf("http://site.test:%d/", port2), 1},
		{fmt.Sprintf("http://www.site.test:%d/", port), 2},
		{fmt.Sprintf("http://127.0.0.1:%d/", port), 1},
	} {
		r := newResolver(map[string][]string{"site.test": {"127.0.0.1"}, "www.site.test": {"127.0.0.1"}})
		p := params(fmt.Sprintf("http://site.test:%d/to?u=%s", port, url.QueryEscape(c.to)))
		p.MaxRedirects = 1
		res, err := Run(context.Background(), testEnv(t, r, nil), p)
		if err != nil || res.Status != 200 {
			t.Fatalf("%s: %+v, %v", c.to, res, err)
		}
		if n := r.count("site.test") + r.count("www.site.test") + r.count("SITE.test") + r.count("site.test."); n != c.lookups {
			t.Errorf("%s: %d lookups, want %d", c.to, n, c.lookups)
		}
	}
	// The first request takes two looks at the address, before the dial and at it. The
	// guard has changed its mind before the second request.
	r := newResolver(map[string][]string{"site.test": {"127.0.0.1"}})
	env := testEnv(t, r, nil)
	g := &refuseAfter{Checker: env.Guard}
	g.left.Store(2)
	env.Guard = g
	p := params(fmt.Sprintf("http://site.test:%d/r/1", port))
	p.MaxRedirects = 1
	res, err := Run(context.Background(), env, p)
	var f *core.Failure
	if !errors.As(err, &f) || f.Code != proto.CodeBlockedByPolicy || len(res.Hops) != 1 {
		t.Fatalf("a refused known address: %+v, %v", res, err)
	}
}

// TestHugeLocationIsNotEchoed: the Location header is the server's text and
// may be as long as the header limit allows (64 KB). Neither the result nor
// the error may carry it once it exceeds the 2048-byte hop limit, whatever
// makes it unusable.
func TestHugeLocationIsNotEchoed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", r.URL.Query().Get("scheme")+"://"+strings.Repeat("a", 50000)+"/")
		w.WriteHeader(http.StatusFound)
	}))
	defer srv.Close()
	port := netip.MustParseAddrPort(srv.Listener.Addr().String()).Port()
	r := newResolver(map[string][]string{"site.test": {"127.0.0.1"}})
	for _, scheme := range []string{"ftp", "http"} {
		p := params(fmt.Sprintf("http://site.test:%d/?scheme=%s", port, scheme))
		p.MaxRedirects = 2
		res, err := Run(context.Background(), testEnv(t, r, nil), p)
		var f *core.Failure
		if !errors.As(err, &f) || f.Status != proto.StatusFailed || f.Code != proto.CodeHTTPFailed || res == nil || len(res.Hops) != 1 {
			t.Fatalf("%s: %+v, %v", scheme, res, err)
		}
		if len(res.URL) > maxURLBytes || len(err.Error()) > 1024 {
			t.Errorf("%s: result URL of %d bytes, error of %d bytes", scheme, len(res.URL), len(err.Error()))
		}
		valid(t, "result-http.json", res)
	}
}

// TestRedirectHopsKeepHTTP2Rules: http_version "2" holds on every hop. A hop
// to http:// is carried over h2c, a hop to https:// must negotiate h2 and is
// refused (failed/http_failed, no request sent) when the server does not.
func TestRedirectHopsKeepHTTP2Rules(t *testing.T) {
	ca := testcert.NewCA(t)
	r := newResolver(map[string][]string{"site.test": {"127.0.0.1"}})
	var served atomic.Int32
	for _, c := range []struct {
		name     string
		tlsPort  func() uint16
		wantErr  bool
		wantALPN string
	}{
		{"h2 server", func() uint16 { _, p := tlsServer(t, ca); return p }, false, "h2"},
		{"server without ALPN", func() uint16 { return tlsServerALPN(t, ca, nil, &served) }, true, ""},
	} {
		target := fmt.Sprintf("https://site.test:%d/", c.tlsPort())
		h2c := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, target, http.StatusFound)
		}))
		h2c.Config.Protocols = new(http.Protocols)
		h2c.Config.Protocols.SetHTTP1(true)
		h2c.Config.Protocols.SetUnencryptedHTTP2(true)
		h2c.Start()
		p := params(fmt.Sprintf("http://site.test:%d/", netip.MustParseAddrPort(h2c.Listener.Addr().String()).Port()))
		p.HTTPVersion, p.MaxRedirects = "2", 1
		res, err := Run(context.Background(), testEnv(t, r, ca.Pool), p)
		h2c.Close()
		if res == nil || len(res.Hops) != 1 || res.Hops[0].Status != http.StatusFound {
			t.Fatalf("%s: result = %+v, %v", c.name, res, err)
		}
		if c.wantErr {
			var f *core.Failure
			if !errors.As(err, &f) || f.Status != proto.StatusFailed || f.Code != proto.CodeHTTPFailed ||
				!strings.Contains(core.SafeMessage(err), "HTTP/2") {
				t.Errorf("%s: err = %v, want failed/http_failed about HTTP/2", c.name, err)
			}
			continue
		}
		if err != nil || res.Status != 200 || res.Proto != "HTTP/2.0" || res.TLS == nil || res.TLS.ALPN != c.wantALPN {
			t.Errorf("%s: %+v, %v", c.name, res, err)
		}
	}
	if n := served.Load(); n != 0 {
		t.Errorf("%d requests reached the server without ALPN, want 0", n)
	}
}

// A redirect whose query names another method is not followed, whichever hop it
// is, whatever its status and however the name is written: nobody gets a
// request, and the result keeps the hops until then.
func TestRedirectThatNamesAMethodIsNotFollowed(t *testing.T) {
	var asked atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { asked.Add(1); fmt.Fprint(w, "done") }))
	defer target.Close()
	var code atomic.Int32
	var to atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/first": // to the second hop
			w.Header().Set("Location", "/second?a=1")
		case r.URL.Path == "/back":
			asked.Add(1)
			fmt.Fprint(w, "done")
			return
		default:
			w.Header().Set("Location", to.Load().(string))
		}
		w.WriteHeader(int(code.Load()))
	}))
	defer srv.Close()

	b, err := os.ReadFile("../../proto/testdata/api_header_names.json")
	if err != nil {
		t.Fatal(err)
	}
	var names []struct {
		Name        string
		Read, Write bool
	}
	if err := json.Unmarshal(b, &names); err != nil {
		t.Fatal(err)
	}
	named := []string{"_method=DELETE", "_METHOD=delete", "%5Fmethod=PUT", "a=1&_method=PATCH", "a=1;_method=PATCH", "_method[]=DELETE", "_method%5B%5D=DELETE",
		".method=DELETE", "%20_method=DELETE", "_method"}
	for _, n := range names {
		if !n.Read && n.Write { // the names of a method
			named = append(named, url.QueryEscape(n.Name)+"=DELETE")
		}
	}
	if len(named) < 20 {
		t.Fatalf("%d spellings", len(named))
	}
	run := func(path, location string, status int) (*proto.HTTPResult, error) {
		asked.Store(0)
		code.Store(int32(status))
		to.Store(location)
		p := params(srv.URL + path)
		p.MaxRedirects = 5
		return Run(context.Background(), testEnv(t, net.DefaultResolver, nil), p)
	}
	refused := func(name, path, location string, status, hops int) {
		t.Helper()
		res, err := run(path, location, status)
		if err == nil {
			t.Errorf("%s: followed, %d requests", name, asked.Load())
			return
		}
		st, c, reason := core.Explain(context.Background(), err, proto.CodeHTTPFailed)
		if st != proto.StatusFailed || c != proto.CodeHTTPFailed || reason != "" || core.SafeMessage(err) != "the redirect names another method in its query" {
			t.Errorf("%s: %s/%s/%s %v", name, st, c, reason, err)
		}
		if n := asked.Load(); n != 0 {
			t.Errorf("%s: %d requests", name, n)
		}
		if res == nil || len(res.Hops) != hops || res.Hops[hops-1].Status != status || res.URL != res.Hops[hops-1].URL || res.Status != 0 {
			t.Fatalf("%s: %+v", name, res)
		}
		valid(t, "result-http.json", res)
	}
	statuses := []int{http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect}
	for _, status := range statuses {
		for _, q := range named {
			refused(fmt.Sprintf("%d to another host with %s", status, q), "/", target.URL+"/items/7?"+q, status, 1)
		}
		refused(fmt.Sprintf("%d, a relative address", status), "/", "/back?_method=DELETE", status, 1)
		refused(fmt.Sprintf("%d, a query alone", status), "/back/", "?_method=DELETE", status, 1)
		refused(fmt.Sprintf("%d, the second hop", status), "/first", target.URL+"/?_method=DELETE", status, 2)
		for _, q := range []string{"method=1", "payment_method=card", "my_method=x", "_methods=x", "q=_method", "q=x-http-method-override%3DDELETE", "x-method=1", ""} {
			for _, location := range []string{target.URL + "/?" + q, "/back?" + q, "/back?" + q + "#_method=DELETE"} {
				res, err := run("/first", location, status)
				if err != nil || res.Status != 200 || len(res.Hops) != 2 || asked.Load() != 1 {
					t.Errorf("%d to %s: %v, %d requests, %+v", status, location, err, asked.Load(), res)
				}
			}
		}
	}
	// Where the limit ends the chain the redirect is the answer, as always.
	to.Store(target.URL + "/?_method=DELETE")
	p := params(srv.URL + "/")
	if res, err := Run(context.Background(), testEnv(t, net.DefaultResolver, nil), p); err != nil || res.Status != http.StatusPermanentRedirect || len(res.Hops) != 0 {
		t.Errorf("not followed at all: %+v, %v", res, err)
	}
}
