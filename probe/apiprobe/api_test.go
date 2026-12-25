package apiprobe

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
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
	"unicode/utf8"

	"golang.org/x/net/http2"

	"go.cloud.me/test-agent/internal/testcert"
	"go.cloud.me/test-agent/netguard"
	"go.cloud.me/test-agent/netguard/netguardtest"
	"go.cloud.me/test-agent/probe/caps"
	"go.cloud.me/test-agent/probe/core"
	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/proto/schemacheck"
)

// once asserts what holds for every server: it got the request at most as often
// as said, on one connection, and Sent says so.
func once(t *testing.T, name string, s *target, res *proto.APIResult, requests int32) {
	t.Helper()
	settle()
	if n := s.requests.Load(); n != requests {
		t.Errorf("%s: the server got %d requests, want %d", name, n, requests)
	}
	if n := s.conns.Load(); n != 1 {
		t.Errorf("%s: %d connections, want 1", name, n)
	}
	if res.Sent != (requests > 0) {
		t.Errorf("%s: sent %v with %d requests at the server", name, res.Sent, requests)
	}
}

// An HTTP/1.1 server that has read the request and then misbehaves.
func TestOneRequestHTTP1(t *testing.T) {
	ca := testcert.NewCA(t)
	for _, c := range []struct {
		name   string
		act    func(c *tls.Conn, tcp *net.TCPConn, req *http.Request) bool
		status int // 0: no answer
		reason proto.FailReason
	}{
		{"reset", func(_ *tls.Conn, tcp *net.TCPConn, _ *http.Request) bool { cutOff(tcp); return false }, 0, proto.ReasonConnReset},
		{"closed", func(c *tls.Conn, _ *net.TCPConn, _ *http.Request) bool { _ = c.Close(); return false }, 0, proto.ReasonConnClosed},
		{"no answer", func(c *tls.Conn, _ *net.TCPConn, _ *http.Request) bool { hold(c); return false }, 0, proto.ReasonHTTPTimeout},
		{"half an answer", func(c *tls.Conn, tcp *net.TCPConn, _ *http.Request) bool {
			_, _ = io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Le")
			_ = c.Close()
			return false
		}, 0, ""},
		{"not HTTP", func(c *tls.Conn, _ *net.TCPConn, _ *http.Request) bool {
			_, _ = io.WriteString(c, secret+"\r\n\r\n")
			return true
		}, 0, ""},
		{"307 to itself", func(c *tls.Conn, _ *net.TCPConn, _ *http.Request) bool {
			_, _ = io.WriteString(c, "HTTP/1.1 307 Temporary Redirect\r\nLocation: /again\r\nContent-Length: 0\r\n\r\n")
			return true
		}, 307, ""},
		{"308 to itself", func(c *tls.Conn, _ *net.TCPConn, _ *http.Request) bool {
			_, _ = io.WriteString(c, "HTTP/1.1 308 Permanent Redirect\r\nLocation: /again\r\nContent-Length: 0\r\n\r\n")
			return true
		}, 308, ""},
		{"408 and closed", func(c *tls.Conn, _ *net.TCPConn, _ *http.Request) bool {
			_, _ = io.WriteString(c, "HTTP/1.1 408 Request Timeout\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
			return false
		}, 408, ""},
		{"425 and 103", func(c *tls.Conn, _ *net.TCPConn, _ *http.Request) bool {
			_, _ = io.WriteString(c, "HTTP/1.1 103 Early Hints\r\nLink: </x>\r\n\r\nHTTP/1.1 425 Too Early\r\nContent-Length: 0\r\nRetry-After: 0\r\n\r\n")
			return true
		}, 425, ""},
		{"a slow answer", func(c *tls.Conn, _ *net.TCPConn, _ *http.Request) bool {
			time.Sleep(300 * time.Millisecond)
			_, _ = io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\nok")
			return true
		}, 200, ""},
		{"101 and silence", func(c *tls.Conn, _ *net.TCPConn, _ *http.Request) bool {
			_, _ = io.WriteString(c, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: x\r\n\r\n")
			hold(c)
			return false
		}, 101, proto.ReasonHTTPTimeout},
	} {
		for _, sh := range shapes {
			for _, version := range []string{"auto", "1.1"} {
				t.Run(c.name+"/"+sh.name+"/"+version, func(t *testing.T) {
					t.Parallel()
					s := http1(t, ca, c.act)
					p := request(sh.method, s.port, sh.body)
					p.HTTPVersion = version
					ctx, cancel := context.WithTimeout(context.Background(), 800*time.Millisecond)
					defer cancel()
					res, err := call(t, ctx, testEnv(t, ca.Pool), p)
					once(t, c.name, s, res, 1)
					var reason proto.FailReason
					if err != nil {
						_, _, reason = core.Explain(ctx, err, proto.CodeHTTPFailed)
					}
					if res.HTTP.Status != c.status || reason != c.reason || (err == nil) != (c.status > 101) {
						t.Errorf("status %d, %v, reason %q; want %d, %q", res.HTTP.Status, err, reason, c.status, c.reason)
					}
				})
			}
		}
	}
}

// An HTTP/2 server that answers with the errors after which a transport sends a
// request again.
func TestOneRequestHTTP2(t *testing.T) {
	ca := testcert.NewCA(t)
	reset := func(code http2.ErrCode) func(*h2conn, uint32) bool {
		return func(c *h2conn, id uint32) bool { _ = c.fr.WriteRSTStream(id, code); return true }
	}
	for _, c := range []struct {
		name   string
		act    func(c *h2conn, id uint32) bool
		status int
	}{
		{"REFUSED_STREAM", reset(http2.ErrCodeRefusedStream), 0},
		{"PROTOCOL_ERROR", reset(http2.ErrCodeProtocol), 0},
		{"ENHANCE_YOUR_CALM", reset(http2.ErrCodeEnhanceYourCalm), 0},
		{"HTTP_1_1_REQUIRED", reset(http2.ErrCodeHTTP11Required), 0},
		{"GOAWAY before the stream", func(c *h2conn, _ uint32) bool { _ = c.fr.WriteGoAway(0, http2.ErrCodeNo, nil); return true }, 0},
		{"GOAWAY and closed", func(c *h2conn, _ uint32) bool { _ = c.fr.WriteGoAway(0, http2.ErrCodeNo, nil); return false }, 0},
		{"GOAWAY with the stream, then silence", func(c *h2conn, id uint32) bool { _ = c.fr.WriteGoAway(id, http2.ErrCodeNo, nil); return true }, 0},
		{"GOAWAY with an error", func(c *h2conn, _ uint32) bool {
			_ = c.fr.WriteGoAway(0, http2.ErrCodeInternal, []byte(secret))
			return true
		}, 0},
		{"reset", func(c *h2conn, _ uint32) bool { cutOff(c.tcp); return false }, 0},
		{"closed", func(*h2conn, uint32) bool { return false }, 0},
		{"no answer", func(*h2conn, uint32) bool { return true }, 0},
		{"307", func(c *h2conn, id uint32) bool { c.respond(id, "307", ""); return true }, 307},
		{"421", func(c *h2conn, id uint32) bool { c.respond(id, "421", ""); return true }, 421},
		{"an answer, then GOAWAY", func(c *h2conn, id uint32) bool {
			c.respond(id, "201", "ok")
			_ = c.fr.WriteGoAway(id, http2.ErrCodeNo, nil)
			return true
		}, 201},
	} {
		for _, sh := range shapes {
			for _, version := range []string{"auto", "2"} {
				t.Run(c.name+"/"+sh.name+"/"+version, func(t *testing.T) {
					t.Parallel()
					s := http2server(t, ca, c.act)
					p := request(sh.method, s.port, sh.body)
					p.HTTPVersion = version
					ctx, cancel := context.WithTimeout(context.Background(), 800*time.Millisecond)
					defer cancel()
					res, err := call(t, ctx, testEnv(t, ca.Pool), p)
					once(t, c.name, s, res, 1)
					if res.HTTP.Status != c.status || (err == nil) != (c.status != 0) {
						t.Errorf("status %d, %v; want %d", res.HTTP.Status, err, c.status)
					}
				})
			}
		}
	}
}

// The backoff of the transport that repeats is a second and more: over that
// time too there is one request.
func TestOneRequestHTTP2OverTime(t *testing.T) {
	ca := testcert.NewCA(t)
	s := http2server(t, ca, func(c *h2conn, id uint32) bool { _ = c.fr.WriteRSTStream(id, http2.ErrCodeRefusedStream); return true })
	res, _ := call(t, context.Background(), testEnv(t, ca.Pool), request("DELETE", s.port, ""))
	time.Sleep(2500 * time.Millisecond)
	once(t, "after a while", s, res, 1)
}

// A server that gives no window for a body: whether the body was on its way
// before the server said so or not, Sent agrees with what the server got.
func TestServerWithoutAWindow(t *testing.T) {
	ca := testcert.NewCA(t)
	act := func(*h2conn, uint32) bool { return true }
	for _, c := range []struct {
		name string
		body string
	}{
		{"a body", strings.Repeat("x", 16384)},
		{"no body", ""},
	} {
		s := http2server(t, ca, act, http2.Setting{ID: http2.SettingInitialWindowSize, Val: 0})
		ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
		res, err := call(t, ctx, testEnv(t, ca.Pool), request("POST", s.port, c.body))
		cancel()
		if err == nil {
			t.Errorf("%s: an answer from a server that gives none", c.name)
		}
		if n := s.requests.Load(); n > 1 || n > 0 && !res.Sent {
			t.Errorf("%s: sent %v with %d requests", c.name, res.Sent, n)
		}
	}
}

// Whenever a task is cancelled, a server that got the whole request finds Sent
// true, and none arrives after Run has returned.
func TestSentIsTrueWhenTheServerGotIt(t *testing.T) {
	ca := testcert.NewCA(t)
	var mu sync.Mutex
	got := map[string]int{}
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := io.Copy(io.Discard, r.Body); err != nil {
			return
		}
		mu.Lock()
		got[r.Header.Get("X-Id")]++
		mu.Unlock()
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Millisecond):
		}
	})
	srv := httptest.NewUnstartedServer(h)
	srv.Config.ErrorLog = quiet
	srv.EnableHTTP2 = true
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{ca.Leaf(t, time.Time{}, time.Time{}, host)}, NextProtos: []string{"h2", "http/1.1"}}
	srv.StartTLS()
	defer srv.Close()
	port := netip.MustParseAddrPort(srv.Listener.Addr().String()).Port()
	checkCancelled(t, ca, port, []string{"1.1", "2"}, func(id string) int {
		mu.Lock()
		defer mu.Unlock()
		return got[id]
	})
}

func checkCancelled(t *testing.T, ca *testcert.CA, port uint16, versions []string, got func(id string) int) {
	t.Helper()
	const rounds = 150
	type outcome struct {
		id   string
		sent bool
	}
	var out []outcome
	env := testEnv(t, ca.Pool)
	// How long a whole call takes here, to spread the cancels over it.
	begin := time.Now()
	for range 10 {
		if _, err := call(t, context.Background(), env, request("GET", port, "")); err != nil {
			t.Fatal(err)
		}
	}
	whole := time.Since(begin) / 10
	for _, version := range versions {
		for _, sh := range shapes[:4] {
			for i := range rounds {
				id := fmt.Sprintf("%s-%s-%d", version, sh.name, i)
				p := request(sh.method, port, sh.body)
				p.HTTPVersion = version
				p.Headers = append(p.Headers, proto.Header{Name: "X-Id", Value: id})
				if sh.body == "x" {
					p.Body = strings.Repeat("x", 16384)
				}
				ctx, cancel := context.WithCancel(context.Background())
				timer := time.AfterFunc(whole*time.Duration(i)/rounds, cancel)
				res, _ := call(t, ctx, env, p)
				timer.Stop()
				cancel()
				out = append(out, outcome{id, res.Sent})
			}
		}
	}
	time.Sleep(300 * time.Millisecond) // what was on its way has arrived
	sent, arrived := 0, 0
	for _, o := range out {
		n := got(o.id)
		if n > 1 {
			t.Errorf("%s: %d requests", o.id, n)
		}
		if n > 0 && !o.sent {
			t.Errorf("%s: the server got the request, sent is false", o.id)
		}
		if o.sent {
			sent++
		}
		arrived += n
	}
	t.Logf("%d calls, %d sent, %d arrived", len(out), sent, arrived)
	if sent == 0 || sent == len(out) {
		t.Errorf("%d of %d sent: the cancels did not spread over the call", sent, len(out))
	}
}

// Expect cannot be set by a task; should it get here all the same, nothing the
// server does with it makes a second request.
func TestExpectContinue(t *testing.T) {
	ca := testcert.NewCA(t)
	for _, c := range []struct {
		name   string
		answer string
		wait   time.Duration
		status int
	}{
		{"100 at once", "HTTP/1.1 100 Continue\r\n\r\nHTTP/1.1 200 OK\r\nContent-Length: 0\r\n\r\n", 0, 200},
		{"100 late", "HTTP/1.1 100 Continue\r\n\r\nHTTP/1.1 200 OK\r\nContent-Length: 0\r\n\r\n", 300 * time.Millisecond, 200},
		{"417", "HTTP/1.1 417 Expectation Failed\r\nContent-Length: 0\r\n\r\n", 0, 417},
	} {
		s := http1(t, ca, func(c2 *tls.Conn, _ *net.TCPConn, _ *http.Request) bool {
			time.Sleep(c.wait)
			_, _ = io.WriteString(c2, c.answer)
			return true
		})
		p := request("POST", s.port, "body")
		p.Normalize()
		if p.Headers = append(p.Headers, proto.Header{Name: "Expect", Value: "100-continue"}); p.Validate() == nil {
			t.Error("Expect passed")
		}
		res, err := Run(context.Background(), testEnv(t, ca.Pool), p)
		if err != nil || res.HTTP.Status != c.status {
			t.Errorf("%s: %d, %v", c.name, res.HTTP.Status, err)
		}
		once(t, c.name, s, res, 1)
	}
}

// A redirect is the answer to a write: nobody else gets a request.
func TestWriteIsNotRedirected(t *testing.T) {
	ca := testcert.NewCA(t)
	ok := func(c *tls.Conn, _ *net.TCPConn, _ *http.Request) bool {
		_, _ = io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Length: 0\r\n\r\n")
		return true
	}
	for _, status := range []string{"301", "302", "303", "307", "308"} {
		other := http1(t, ca, ok)
		s := http1(t, ca, func(c *tls.Conn, _ *net.TCPConn, _ *http.Request) bool {
			_, _ = fmt.Fprintf(c, "HTTP/1.1 %s Moved\r\nLocation: https://%s/\r\nContent-Length: 0\r\n\r\n", status, hostPort(other.port))
			return true
		})
		p := request("POST", s.port, "body")
		p.Normalize()
		p.MaxRedirects = 5 // refused by Validate, and of no effect here either
		if p.Validate() == nil {
			t.Error("a write with redirects passed")
		}
		res, err := Run(context.Background(), testEnv(t, ca.Pool), p)
		if err != nil || fmt.Sprint(res.HTTP.Status) != status || len(res.HTTP.Hops) != 0 {
			t.Errorf("%s: %+v, %v", status, res.HTTP, err)
		}
		once(t, status, s, res, 1)
		if n := other.conns.Load(); n != 0 {
			t.Errorf("%s: %d connections to the other server", status, n)
		}
	}
}

// flipGuard lets the first check pass and refuses the ones after it: what the
// name points to has changed for the worse before the connection.
type flipGuard struct {
	netguard.Checker
	n atomic.Int32
}

func (g *flipGuard) Check(a netip.Addr) error {
	if g.n.Add(1) > 1 {
		return &netguard.BlockedError{IP: a, Reason: netguard.ReasonLocalSubnet}
	}
	return g.Checker.Check(a)
}

func versions() []string {
	if caps.HTTP3 {
		return []string{"auto", "1.1", "2", "3"}
	}
	return []string{"auto", "1.1", "2"}
}

// The name is looked up once, and the connection goes to the address that was
// checked; an internal address gets nothing.
func TestOnlyTheCheckedAddress(t *testing.T) {
	ca := testcert.NewCA(t)
	ok := func(c *tls.Conn, _ *net.TCPConn, _ *http.Request) bool {
		_, _ = io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Length: 0\r\n\r\n")
		return true
	}
	s := http1(t, ca, ok)
	env := testEnv(t, ca.Pool)
	r := resolver(map[string][]string{host: {"127.0.0.1", "10.0.0.1", "169.254.169.254"}})
	env.Resolver = r
	res, err := call(t, context.Background(), env, request("POST", s.port, "x"))
	if err != nil || r.lookups(host) != 1 {
		t.Errorf("%v, %d lookups", err, r.lookups(host))
	}
	once(t, "a name that changes", s, res, 1)

	for _, version := range versions() {
		for _, addr := range []string{"10.0.0.1", "192.168.1.1", "169.254.169.254", "::1", "fd00::1", "100.64.0.1", "0.0.0.0", "64:ff9b::7f00:1"} {
			env.Resolver = resolver(map[string][]string{host: {addr}})
			p := request("POST", s.port, "x")
			p.HTTPVersion = version
			res, err := call(t, context.Background(), env, p)
			if !netguard.IsBlocked(err) || res.Sent || res.HTTP.RemoteIP != "" {
				t.Errorf("%s over %s: %v, sent %v, ip %q", addr, version, err, res.Sent, res.HTTP.RemoteIP)
			}
		}
		env.Resolver = resolver(map[string][]string{host: {"127.0.0.1"}})
		env.Guard = &flipGuard{Checker: netguardtest.Loopback(t, lo)}
		p := request("POST", s.port, "x")
		p.HTTPVersion = version
		res, err := call(t, context.Background(), env, p)
		if !netguard.IsBlocked(err) || res.Sent || res.HTTP.RemoteIP != "" {
			t.Errorf("changed before the dial, %s: %v, sent %v, ip %q", version, err, res.Sent, res.HTTP.RemoteIP)
		}
		env.Guard = netguardtest.Loopback(t, lo)
	}
	if n := s.conns.Load(); n != 1 {
		t.Errorf("%d connections, want the first one only", n)
	}
}

// Proxies of the environment are not asked.
func TestNoProxyFromTheEnvironment(t *testing.T) {
	ln, port := listen(t)
	var asked atomic.Int32
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			asked.Add(1)
			_ = c.Close()
		}
	}()
	for _, v := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy"} {
		t.Setenv(v, fmt.Sprintf("http://127.0.0.1:%d", port))
	}
	t.Setenv("NO_PROXY", "")
	t.Setenv("no_proxy", "")
	ca := testcert.NewCA(t)
	s := http1(t, ca, func(c *tls.Conn, _ *net.TCPConn, _ *http.Request) bool {
		_, _ = io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Length: 0\r\n\r\n")
		return true
	})
	res, err := call(t, context.Background(), testEnv(t, ca.Pool), request("POST", s.port, "x"))
	if err != nil {
		t.Error(err)
	}
	once(t, "direct", s, res, 1)
	if n := asked.Load(); n != 0 {
		t.Errorf("the proxy was asked %d times", n)
	}
}

// Nothing is sent to a server whose certificate is not valid for the host.
func TestCertificateMustBeValid(t *testing.T) {
	ca, other := testcert.NewCA(t), testcert.NewCA(t)
	for _, c := range []struct {
		name string
		cert tls.Certificate
	}{
		{"another authority", other.Leaf(t, time.Time{}, time.Time{}, host)},
		{"another name", ca.Leaf(t, time.Time{}, time.Time{}, "other.test", "127.0.0.1")},
		{"expired", ca.Leaf(t, time.Now().Add(-48*time.Hour), time.Now().Add(-24*time.Hour), host)},
	} {
		var requests atomic.Int32
		srv := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { requests.Add(1) }))
		srv.EnableHTTP2 = true
		srv.TLS = &tls.Config{Certificates: []tls.Certificate{c.cert}, NextProtos: []string{"h2", "http/1.1"}}
		srv.Config.ErrorLog = quiet
		srv.StartTLS()
		port := netip.MustParseAddrPort(srv.Listener.Addr().String()).Port()
		for _, version := range []string{"auto", "1.1", "2"} {
			for _, sh := range shapes {
				p := request(sh.method, port, sh.body)
				p.HTTPVersion = version
				res, err := call(t, context.Background(), testEnv(t, ca.Pool), p)
				st, code, reason := core.Explain(context.Background(), err, proto.CodeHTTPFailed)
				if st != proto.StatusFailed || code != proto.CodeTLSFailed || reason != proto.ReasonTLSCertInvalid || res.Sent {
					t.Errorf("%s, %s over %s: %s/%s/%s, sent %v", c.name, sh.name, version, st, code, reason, res.Sent)
				}
				if res.HTTP.TLS == nil || res.HTTP.TLS.Verified == nil || *res.HTTP.TLS.Verified {
					t.Errorf("%s: the chain is not reported", c.name)
				}
			}
		}
		srv.Close()
		if n := requests.Load(); n != 0 {
			t.Errorf("%s: %d requests", c.name, n)
		}
	}
}

// A write that should not have come this far is not sent.
func TestWriteNeedsHTTPS(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { requests.Add(1) }))
	defer srv.Close()
	p := request("POST", netip.MustParseAddrPort(srv.Listener.Addr().String()).Port(), "x")
	p.URL = strings.Replace(p.URL, "https:", "http:", 1)
	p.Normalize()
	res, err := Run(context.Background(), testEnv(t, nil), p)
	if err == nil || res.Sent || requests.Load() != 0 {
		t.Errorf("%v, sent %v, %d requests", err, res.Sent, requests.Load())
	}
	// To the address of its host only, whatever resolve_ip says.
	ca := testcert.NewCA(t)
	s := http1(t, ca, func(c *tls.Conn, _ *net.TCPConn, _ *http.Request) bool {
		_, _ = io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Length: 0\r\n\r\n")
		return true
	})
	env := testEnv(t, ca.Pool)
	env.Resolver = resolver(map[string][]string{host: {"10.0.0.1"}})
	p = request("POST", s.port, "x")
	p.Normalize()
	p.ResolveIP = "127.0.0.1"
	if res, err := Run(context.Background(), env, p); !netguard.IsBlocked(err) || res.Sent || s.conns.Load() != 0 {
		t.Errorf("resolve_ip on a write: %v, sent %v, %d connections", err, res.Sent, s.conns.Load())
	}
}

// echo answers with the request it got.
func echo(t *testing.T, ca *testcert.CA) (port uint16, last func() *http.Request, body func() string) {
	t.Helper()
	var mu sync.Mutex
	var req *http.Request
	var text string
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		req, text = r, string(b)
		mu.Unlock()
		w.Header().Set("X-Answer", secret)
		w.WriteHeader(201)
		_, _ = io.WriteString(w, `{"id":10000000000000001,"text":"`+secret+`"}`)
	}))
	srv.EnableHTTP2 = true
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{ca.Leaf(t, time.Time{}, time.Time{}, host)}, NextProtos: []string{"h2", "http/1.1"}}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return netip.MustParseAddrPort(srv.Listener.Addr().String()).Port(),
		func() *http.Request { mu.Lock(); defer mu.Unlock(); return req },
		func() string { mu.Lock(); defer mu.Unlock(); return text }
}

func valid(t *testing.T, res *proto.APIResult) {
	t.Helper()
	b, err := jsonOf(res)
	if err != nil {
		t.Fatal(err)
	}
	if err := schemacheck.ValidateFile(schemacheck.ResultSchemaFile(proto.KindAPI), b); err != nil {
		t.Error(err)
	}
	if strings.Contains(res.HTTP.URL, secret) {
		t.Errorf("the result's URL has the query: %s", res.HTTP.URL)
	}
}

// What the server gets is what was asked, and the result says what came back.
func TestRequestAndResult(t *testing.T) {
	ca := testcert.NewCA(t)
	port, last, body := echo(t, ca)
	for _, version := range []string{"1.1", "2"} {
		for _, sh := range shapes {
			p := request(sh.method, port, sh.body)
			p.HTTPVersion = version
			p.URL += "&id={{$uuid}}"
			p.Headers = append(p.Headers, proto.Header{Name: "X-Key", Value: "{{$uuid}}"},
				proto.Header{Name: "X-Many", Value: "1"}, proto.Header{Name: "X-Many", Value: "2"})
			if !proto.APIWriteMethod(sh.method) {
				p.Headers = append(p.Headers, proto.Header{Name: "User-Agent", Value: "Mine/1"})
			}
			p.Checks = []proto.APICheck{{Type: "status", Op: "in", Want: "201"}, {Type: "json", Name: "id", Op: "eq", Want: "10000000000000001"},
				{Type: "header", Name: "x-answer", Op: "eq", Want: secret}, {Type: "json", Name: "id", Op: "lt", Want: "5"}}
			p.Capture = true
			res, err := call(t, context.Background(), testEnv(t, ca.Pool), p)
			if err != nil {
				t.Fatalf("%s over %s: %v", sh.name, version, err)
			}
			valid(t, res)
			r := last()
			key := r.Header.Get("X-Key")
			if r.Method != sh.method || body() != sh.body || r.Host != hostPort(port) || r.URL.Query().Get("key") != secret ||
				r.URL.Query().Get("id") != key || len(key) != 36 || r.Header.Get("Authorization") != "Bearer "+secret ||
				!slices.Equal(r.Header.Values("X-Many"), []string{"1", "2"}) || r.Header.Get("Accept-Encoding") != "identity" {
				t.Errorf("%s over %s: the server got %s %s %v, body %q", sh.name, version, r.Method, r.URL, r.Header, body())
			}
			ua, mark := "CloudMeTest/9.9.9 (+https://www.cloud.me/bot) Mine/1", ""
			if proto.APIWriteMethod(sh.method) {
				ua, mark = "CloudMeTest/9.9.9 (+https://www.cloud.me/bot)", "tTEST1"
			}
			if r.UserAgent() != ua || r.Header.Get("X-CloudMe-Test") != mark {
				t.Errorf("%s: User-Agent %q, X-CloudMe-Test %q", sh.name, r.UserAgent(), r.Header.Get("X-CloudMe-Test"))
			}
			if want := fmt.Sprintf(`HTTP/%s`, map[string]string{"1.1": "1.1", "2": "2.0"}[version]); res.HTTP.Proto != want {
				t.Errorf("%s, want %s", res.HTTP.Proto, want)
			}
			tm := res.HTTP.Timing
			if !res.Sent || res.HTTP.Status != 201 || res.HTTP.URL != "https://"+hostPort(port)+"/v1/items" || res.HTTP.RemoteIP != "127.0.0.1" ||
				res.HTTP.TLS == nil || tm.ConnectMs <= 0 || tm.TLSMs <= 0 || tm.TTFBMs <= 0 || tm.TotalMs < tm.ConnectMs+tm.TLSMs+tm.TTFBMs {
				t.Errorf("%s over %s: %+v", sh.name, version, res)
			}
			if res.Excerpt != `{"id":10000000000000001,"text":"`+secret+`"}` {
				t.Errorf("excerpt %q", res.Excerpt)
			}
			for i, ok := range []bool{true, true, true, false} {
				if res.Checks[i].OK != ok {
					t.Errorf("check %d: %+v", i+1, res.Checks[i])
				}
			}
		}
	}
	// The largest request goes out whole, in every version.
	for _, version := range []string{"1.1", "2"} {
		p := request("PUT", port, strings.Repeat("b", 16384))
		p.HTTPVersion = version
		for len(p.Headers) < 20 {
			p.Headers = append(p.Headers, proto.Header{Name: fmt.Sprintf("X-H%d", len(p.Headers)), Value: strings.Repeat("h", 1024)})
		}
		res, err := call(t, context.Background(), testEnv(t, ca.Pool), p)
		if err != nil || !res.Sent || body() != p.Body || len(last().Header.Get("X-H19")) != 1024 {
			t.Errorf("%s: %v, sent %v, %d bytes", version, err, res.Sent, len(body()))
		}
	}
}

// A read follows redirects within its domain. To another origin it takes along
// nothing that may be a key, and what comes from another host is not shown.
// Everywhere else the redirect is the answer, and nobody gets a request.
func TestReadRedirects(t *testing.T) {
	ca := testcert.NewCA(t)
	var mu sync.Mutex
	var seen []*http.Request
	note := func(r *http.Request) { mu.Lock(); seen = append(seen, r); mu.Unlock() }
	serve := func(h http.HandlerFunc) uint16 {
		srv := httptest.NewUnstartedServer(h)
		srv.TLS = &tls.Config{Certificates: []tls.Certificate{ca.Leaf(t, time.Time{}, time.Time{}, host, "api.site.test", "myshop.site.test", "xn--bcher-kva.site.test", "other.test")}}
		srv.StartTLS()
		t.Cleanup(srv.Close)
		return netip.MustParseAddrPort(srv.Listener.Addr().String()).Port()
	}
	second := serve(func(w http.ResponseWriter, r *http.Request) { note(r); _, _ = io.WriteString(w, "elsewhere") })
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { note(r) }))
	defer plain.Close()
	plainPort := netip.MustParseAddrPort(plain.Listener.Addr().String()).Port()
	var to string
	first := serve(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/end" {
			note(r)
			_, _ = io.WriteString(w, "here")
			return
		}
		w.Header().Set("Location", to)
		w.WriteHeader(302)
		_, _ = io.WriteString(w, "moved")
	})
	env := testEnv(t, ca.Pool)
	env.Resolver = resolver(map[string][]string{host: {"127.0.0.1"}, "api.site.test": {"127.0.0.1"}, "xn--bcher-kva.site.test": {"127.0.0.1"},
		"shop.site.test": {"127.0.0.1"}, "x.shop.site.test": {"127.0.0.1"}, "myshop.site.test": {"127.0.0.1"},
		"other.test": {"127.0.0.1"}, "site.test.other.test": {"127.0.0.1"}, "notsite.test": {"127.0.0.1"}, "inside.site.test": {"192.168.1.1"}})
	read := func() proto.APIParams {
		p := request("GET", first, "")
		p.MaxRedirects, p.RedirectWithin, p.RedirectExcept, p.Capture = 3, ".site.test", []string{"shop.site.test"}, true
		p.Headers = append(p.Headers, proto.Header{Name: "X-API-Key", Value: secret}, proto.Header{Name: "Cookie", Value: secret},
			proto.Header{Name: "Accept", Value: "application/json"})
		return p
	}
	for _, c := range []struct {
		name, to string
		within   string // "": .site.test
		host     string // that got the request; "": nobody
		keys     bool
		excerpt  string
		outside  string
	}{
		{"the same origin", "/end?token=" + secret, "", host, true, "here", ""},
		{"a name below", fmt.Sprintf("https://api.site.test:%d/?token=%s", second, secret), "", "api.site.test", false, "", ""},
		{"in capitals, with a dot", fmt.Sprintf("https://API.Site.TEST.:%d/", second), "", "api.site.test", false, "", ""},
		{"in other letters", fmt.Sprintf("https://B\u00dccher.site.test:%d/", second), "", "xn--bcher-kva.site.test", false, "", ""},
		{"another port", fmt.Sprintf("https://%s:%d/", host, second), "", host, false, "elsewhere", ""},
		{"another domain", fmt.Sprintf("https://other.test:%d/?token=%s", second, secret), "", "", false, "moved", "other.test"},
		{"another domain, this one in front", fmt.Sprintf("https://site.test.other.test:%d/", second), "", "", false, "moved", "site.test.other.test"},
		{"another domain, this one at the end", fmt.Sprintf("https://notsite.test:%d/", second), "", "", false, "moved", "notsite.test"},
		{"a name that is excepted", fmt.Sprintf("https://shop.site.test:%d/?token=%s", second, secret), "", "", false, "moved", "shop.site.test"},
		{"below one, in capitals", fmt.Sprintf("https://X.Shop.site.test:%d/", second), "", "", false, "moved", "x.shop.site.test"},
		{"beside one", fmt.Sprintf("https://myshop.site.test:%d/", second), "", "myshop.site.test", false, "", ""},
		{"an address", fmt.Sprintf("https://127.0.0.1:%d/", second), "", "", false, "moved", "127.0.0.1"},
		{"without https", fmt.Sprintf("http://%s:%d/", host, plainPort), "", "", false, "moved", host},
		{"a name below, where only the host itself counts", fmt.Sprintf("https://api.site.test:%d/", second), host, "", false, "moved", "api.site.test"},
		{"the host itself, where only that counts", fmt.Sprintf("https://%s:%d/", host, second), host, host, false, "elsewhere", ""},
	} {
		to, seen = c.to, nil
		p := read()
		if c.within != "" {
			p.RedirectWithin, p.RedirectExcept = c.within, nil
		}
		res, err := call(t, context.Background(), env, p)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		valid(t, res)
		if res.RedirectOutside != c.outside || res.Excerpt != c.excerpt || !res.Sent {
			t.Errorf("%s: outside %q, excerpt %q, sent %v", c.name, res.RedirectOutside, res.Excerpt, res.Sent)
		}
		if c.host == "" {
			if len(seen) != 0 || res.HTTP.Status != 302 || len(res.HTTP.Hops) != 0 || !res.Checks[0].OK {
				t.Errorf("%s: %d requests, status %d, %d hops, %+v", c.name, len(seen), res.HTTP.Status, len(res.HTTP.Hops), res.Checks)
			}
			continue
		}
		if len(seen) != 1 || res.HTTP.Status != 200 || len(res.HTTP.Hops) != 1 || strings.Contains(res.HTTP.Hops[0].URL, secret) {
			t.Fatalf("%s: %d requests, %+v", c.name, len(seen), res.HTTP)
		}
		h := seen[0].Header
		if name, _, _ := net.SplitHostPort(seen[0].Host); name != c.host || strings.Contains(fmt.Sprint(h), secret) != c.keys || h.Get("Accept") != "application/json" {
			t.Errorf("%s: host %s, headers %v", c.name, seen[0].Host, h)
		}
	}

	to, seen = "https://inside.site.test/", nil
	if res, err := call(t, context.Background(), env, read()); !netguard.IsBlocked(err) || res.Sent || res.HTTP.RemoteIP != "" {
		t.Errorf("to an internal address: %v, sent %v, ip %q", err, res.Sent, res.HTTP.RemoteIP)
	}
	to = fmt.Sprintf("https://api.site.test:%d/?_method=DELETE", second)
	if res, err := call(t, context.Background(), env, read()); err == nil || Message(err, proto.CodeHTTPFailed, "") != "the redirect names another method in its query" {
		t.Errorf("a redirect that names a method: %v, %+v", err, res.HTTP)
	}
	to = "https://" + secret + "!/"
	if res, err := call(t, context.Background(), env, read()); err == nil || Message(err, proto.CodeHTTPFailed, "") != "the redirect leads to no usable URL" ||
		res.Checks[0] != (proto.APICheckResult{Reason: "no_response"}) || res.Excerpt != "" {
		t.Errorf("a redirect to no host: %v, %+v", err, res)
	}
	to = "/end"
	p := read()
	p.MaxRedirects, p.RedirectWithin, p.RedirectExcept = 0, "", nil
	if res, err := call(t, context.Background(), env, p); err != nil || res.HTTP.Status != 302 || res.RedirectOutside != "" {
		t.Errorf("not followed: %d, %q, %v", res.HTTP.Status, res.RedirectOutside, err)
	}
	// Without the domain nothing is followed, should such a task get here.
	p = read()
	p.Normalize()
	p.RedirectWithin = ""
	if res, err := Run(context.Background(), env, p); err != nil || res.HTTP.Status != 302 || res.RedirectOutside != host {
		t.Errorf("no domain: %d, %q, %v", res.HTTP.Status, res.RedirectOutside, err)
	}
	if len(seen) != 0 {
		t.Errorf("%d requests of redirects that were not followed", len(seen))
	}
}

func TestBodies(t *testing.T) {
	ca := testcert.NewCA(t)
	var answer func(w http.ResponseWriter)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { answer(w) }))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{ca.Leaf(t, time.Time{}, time.Time{}, host)}}
	srv.Config.ErrorLog = quiet
	srv.StartTLS()
	defer srv.Close()
	port := netip.MustParseAddrPort(srv.Listener.Addr().String()).Port()
	text := func(s string) func(http.ResponseWriter) {
		return func(w http.ResponseWriter) { _, _ = io.WriteString(w, s) }
	}
	for _, c := range []struct {
		name    string
		answer  func(http.ResponseWriter)
		excerpt string
		check   proto.APICheckResult // body contains "end"
		failed  bool
	}{
		{"short", text("the end"), "the end", proto.APICheckResult{OK: true}, false},
		{"none", text(""), "", proto.APICheckResult{}, false},
		{"long", text(strings.Repeat("a", 5000) + "end"), strings.Repeat("a", 4096), proto.APICheckResult{OK: true}, false},
		{"cut in a character", text("a" + strings.Repeat("é", 3000)), "a" + strings.Repeat("é", 2047), proto.APICheckResult{}, false},
		{"not text", text("\xff\xfe end"), "", proto.APICheckResult{OK: true}, false},
		{"a zero byte", text("a\x00end"), "", proto.APICheckResult{OK: true}, false},
		{"2 MB", text(strings.Repeat("a", proto.MaxBodyBytes-3) + "end"), strings.Repeat("a", 4096), proto.APICheckResult{OK: true}, false},
		{"more than 2 MB", text(strings.Repeat("a", proto.MaxBodyBytes) + "end"), strings.Repeat("a", 4096),
			proto.APICheckResult{Reason: "truncated"}, false},
		{"compressed", func(w http.ResponseWriter) {
			w.Header().Set("Content-Encoding", "gzip")
			_, _ = io.WriteString(w, "the end")
		}, "", proto.APICheckResult{Reason: "encoded"}, false},
		{"identity", func(w http.ResponseWriter) {
			w.Header().Set("Content-Encoding", "Identity")
			_, _ = io.WriteString(w, "the end")
		}, "the end", proto.APICheckResult{OK: true}, false},
		{"broken off", func(w http.ResponseWriter) {
			w.Header().Set("Content-Length", "100")
			_, _ = io.WriteString(w, "the end")
			w.(http.Flusher).Flush()
			panic(http.ErrAbortHandler)
		}, "the end", proto.APICheckResult{Reason: "no_response"}, true},
	} {
		answer = c.answer
		p := request("GET", port, "")
		p.Capture = true
		p.Checks = []proto.APICheck{{Type: "status", Op: "in", Want: "200"}, {Type: "body", Op: "contains", Want: "end"}}
		res, err := call(t, context.Background(), testEnv(t, ca.Pool), p)
		if (err != nil) != c.failed || res.Excerpt != c.excerpt || res.Checks[1] != c.check || !res.Checks[0].OK || !res.Sent {
			t.Errorf("%s: %v, excerpt of %d bytes, checks %+v, sent %v", c.name, err, len(res.Excerpt), res.Checks, res.Sent)
		}
		p.Capture = false
		if res, _ := call(t, context.Background(), testEnv(t, ca.Pool), p); res.Excerpt != "" {
			t.Errorf("%s: an excerpt nobody asked for", c.name)
		}
	}
	answer = text("the end")
	p := request("HEAD", port, "")
	p.Checks = []proto.APICheck{{Type: "status", Op: "in", Want: "200"}, {Type: "body", Op: "not_contains", Want: "end"}, {Type: "json", Name: "a", Op: "exists"}}
	res, err := call(t, context.Background(), testEnv(t, ca.Pool), p)
	if err != nil || !res.Checks[0].OK || !res.Checks[1].OK || res.Checks[2].Reason != "not_json" {
		t.Errorf("HEAD: %+v, %v", res.Checks, err)
	}
}

// http_version 2 is HTTP/2 or nothing, and a server without it gets no request.
func TestHTTP2Only(t *testing.T) {
	ca := testcert.NewCA(t)
	s := http1(t, ca, func(*tls.Conn, *net.TCPConn, *http.Request) bool { return false })
	for _, sh := range shapes {
		p := request(sh.method, s.port, sh.body)
		p.HTTPVersion = "2"
		res, err := call(t, context.Background(), testEnv(t, ca.Pool), p)
		if m := Message(err, proto.CodeHTTPFailed, ""); err == nil || res.Sent || m != "server does not support HTTP/2" {
			t.Errorf("%s: %v, sent %v, message %q", sh.name, err, res.Sent, m)
		}
	}
	if n := s.requests.Load(); n != 0 {
		t.Errorf("%d requests", n)
	}
}

// Reads may go over plain HTTP, in both versions.
func TestPlainHTTP(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_, _ = io.WriteString(w, r.Proto)
	}))
	srv.Config.Protocols = new(http.Protocols)
	srv.Config.Protocols.SetHTTP1(true)
	srv.Config.Protocols.SetUnencryptedHTTP2(true)
	srv.Start()
	defer srv.Close()
	for version, want := range map[string]string{"auto": "HTTP/1.1", "1.1": "HTTP/1.1", "2": "HTTP/2.0"} {
		requests.Store(0)
		res, err := call(t, context.Background(), testEnv(t, nil), proto.APIParams{URL: srv.URL + "/?key=" + secret, HTTPVersion: version, Capture: true})
		if err != nil || res.Excerpt != want || res.HTTP.Proto != want || !res.Sent || !res.Checks[0].OK || requests.Load() != 1 {
			t.Errorf("%s: %+v, %v, %d requests", version, res, err, requests.Load())
		}
		valid(t, res)
	}
}

// FuzzAnswer: whatever a server answers, every check gets a result, and what is
// kept of the answer is text within its limits.
func FuzzAnswer(f *testing.F) {
	f.Add([]byte(doc), "a.b[0].c", "x", true, false)
	f.Add([]byte("\xff\x00"), "a", "1", false, false)
	f.Add([]byte(strings.Repeat("é", 3000)), "[0]", "é", true, true)
	f.Add([]byte(`{"a":1e999999999999}`), "a", "-1", true, false)
	f.Add([]byte(`{"a":"\ud800"}`), "a", "", true, false)
	f.Fuzz(func(t *testing.T, body []byte, path, want string, complete, truncated bool) {
		var checks []proto.APICheck
		for _, c := range []proto.APICheck{{Type: "status", Op: "in", Want: "200"}, {Type: "time", Op: "lte", Want: "5"},
			{Type: "header", Name: "X-A", Op: "exists"}, {Type: "header", Name: "X-A", Op: "eq", Want: want},
			{Type: "body", Op: "contains", Want: want}, {Type: "body", Op: "not_contains", Want: want},
			{Type: "json", Name: path, Op: "exists"}, {Type: "json", Name: path, Op: "eq", Want: want}, {Type: "json", Name: path, Op: "ne", Want: want},
			{Type: "json", Name: path, Op: "contains", Want: want}, {Type: "json", Name: path, Op: "gt", Want: want}, {Type: "json", Name: path, Op: "lt", Want: want}} {
			p := proto.APIParams{URL: "https://example.com/", Checks: []proto.APICheck{c}}
			if p.Normalize(); p.Validate() == nil {
				checks = append(checks, c)
			}
		}
		r := response{got: true, complete: complete, truncated: truncated, status: 200, body: body, header: http.Header{"X-A": {string(body)}}}
		out := evaluate(context.Background(), checks, r)
		if len(out) != len(checks) {
			t.Fatalf("%d results for %d checks", len(out), len(checks))
		}
		result := map[string]proto.APICheckResult{}
		for i, c := range out {
			if len(c.Actual) > proto.MaxAPIActualBytes || !utf8.ValidString(c.Actual) || c.OK && c.Reason != "" {
				t.Errorf("%+v: %+v", checks[i], c)
			}
			result[checks[i].Type+" "+checks[i].Op] = c
		}
		for _, pair := range [][2]string{{"body contains", "body not_contains"}, {"json eq", "json ne"}, {"json gt", "json lt"}} {
			a, ok1 := result[pair[0]]
			b, ok2 := result[pair[1]]
			if ok1 && ok2 && a.OK && b.OK {
				t.Errorf("%s and its opposite both hold", pair[0])
			}
		}
		if eq, ok := result["json eq"]; ok && eq.Reason == "" && eq.OK == result["json ne"].OK {
			t.Errorf("eq %+v, ne %+v", eq, result["json ne"])
		}
		e := excerpt(body)
		if len(e) > proto.MaxAPIExcerptBytes || !utf8.ValidString(e) || !strings.HasPrefix(string(body), e) || strings.IndexByte(e, 0) >= 0 {
			t.Errorf("excerpt %q", e)
		}
		if utf8.Valid(body) && len(body) <= proto.MaxAPIExcerptBytes && !strings.Contains(string(body), "\x00") && e != string(body) {
			t.Errorf("the excerpt of a short text is not all of it")
		}
	})
}

// The time of a check is that of the whole task, redirects included.
func TestTimeOfAllHops(t *testing.T) {
	ca := testcert.NewCA(t)
	s := http1(t, ca, func(c *tls.Conn, _ *net.TCPConn, req *http.Request) bool {
		time.Sleep(200 * time.Millisecond)
		if req.URL.Path == "/end" {
			_, _ = io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Length: 0\r\n\r\n")
		} else {
			_, _ = io.WriteString(c, "HTTP/1.1 302 Found\r\nLocation: /end\r\nContent-Length: 0\r\n\r\n")
		}
		return true
	})
	p := request("GET", s.port, "")
	p.MaxRedirects, p.RedirectWithin = 1, host
	p.Checks = []proto.APICheck{{Type: "time", Op: "lte", Want: "350"}, {Type: "time", Op: "lte", Want: "30000"}}
	res, err := call(t, context.Background(), testEnv(t, ca.Pool), p)
	if err != nil || res.Checks[0].OK || !res.Checks[1].OK {
		t.Errorf("%+v, %v", res.Checks, err)
	}
}

// stoppedCtx is a context of a machine that slept: its deadline has passed on
// the wall clock, its timer has not fired.
type stoppedCtx struct {
	context.Context
	slept atomic.Bool
}

func (c *stoppedCtx) Deadline() (time.Time, bool) {
	if c.slept.Load() {
		return time.Now().Add(-time.Hour).Round(0), true
	}
	return time.Now().Add(time.Hour), true
}

// sleepyGuard puts the machine to sleep while the connection is made.
type sleepyGuard struct {
	netguard.Checker
	n   atomic.Int32
	ctx *stoppedCtx
}

func (g *sleepyGuard) Check(a netip.Addr) error {
	if g.n.Add(1) == 2 { // right before the connection
		time.AfterFunc(50*time.Millisecond, func() { g.ctx.slept.Store(true) })
	}
	return g.Checker.Check(a)
}

func TestNothingIsSentAfterASleep(t *testing.T) {
	ca := testcert.NewCA(t)
	s := &target{}
	ln, port := listen(t)
	s.port = port
	go func() {
		tcp, err := ln.Accept()
		if err != nil {
			return
		}
		s.conns.Add(1)
		time.Sleep(200 * time.Millisecond) // the handshake outlasts the moment the machine falls asleep
		c := tls.Server(tcp, &tls.Config{Certificates: []tls.Certificate{ca.Leaf(t, time.Time{}, time.Time{}, host)}})
		if _, err := http.ReadRequest(newReader(c)); err == nil {
			s.requests.Add(1)
		}
		_ = c.Close()
	}()
	ctx := &stoppedCtx{Context: context.Background()}
	env := testEnv(t, ca.Pool)
	env.Guard = &sleepyGuard{Checker: env.Guard, ctx: ctx}
	res, err := call(t, ctx, env, request("POST", port, "x"))
	if st, code := core.Classify(context.Background(), err, proto.CodeHTTPFailed); st != proto.StatusFailed || code != proto.CodeTimeout {
		t.Errorf("%s/%s: %v", st, code, err)
	}
	once(t, "after a sleep", s, res, 0)
}

func TestMessageHasNothingOfTheRequest(t *testing.T) {
	for _, code := range proto.TaskErrorCodes() {
		for _, reason := range append(proto.FailReasons(), "", secret) {
			if m := Message(errors.New(secret), code, reason); m == "" || strings.Contains(m, secret) {
				t.Errorf("%s/%s: %q", code, reason, m)
			}
		}
	}
	if m := Message(errors.New(secret), "", ""); m != "" {
		t.Errorf("cancelled: %q", m)
	}
}
