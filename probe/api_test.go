//go:build http3

package probe

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"go.cloud.me/test-agent/internal/testcert"
	"go.cloud.me/test-agent/netguard"
	"go.cloud.me/test-agent/proto"
)

// secret stands in every place of a request and an answer that may hold one.
const secret = "cmtsecret-7f3a"

// logs is a sink for everything that is logged.
type logs struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logs) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logs) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// captureLogs sends the default loggers to a sink until the test ends.
func captureLogs(t *testing.T) *logs {
	l := &logs{}
	oldS, oldW, oldF := slog.Default(), log.Writer(), log.Flags()
	slog.SetDefault(slog.New(slog.NewTextHandler(l, &slog.HandlerOptions{Level: slog.LevelDebug})))
	log.SetOutput(l)
	t.Cleanup(func() { slog.SetDefault(oldS); log.SetOutput(oldW); log.SetFlags(oldF) })
	return l
}

// answers is a TLS server that sends raw to every connection once it has read
// something, and then closes it.
func answers(t *testing.T, ca *testcert.CA, raw string) uint16 {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	conf := &tls.Config{Certificates: []tls.Certificate{ca.Leaf(t, time.Time{}, time.Time{}, "api.test")}, NextProtos: []string{"http/1.1"}}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = c.Close() }()
				s := tls.Server(c, conf)
				buf := make([]byte, 64<<10)
				if n, err := s.Read(buf); err != nil || n == 0 {
					return
				}
				_, _ = io.WriteString(s, raw)
				_ = s.Close()
			}()
		}
	}()
	return netip.MustParseAddrPort(ln.Addr().String()).Port()
}

// apiTask is a task with the secret in its query, headers, body and checks.
func apiTask(method, target string, more string) proto.Task {
	once := ""
	if proto.APIWriteMethod(method) {
		once = fmt.Sprintf(`,"once":true,"issued_at_ms":1,"body":"{\"password\":\"%s\"}"`, secret)
	}
	return task(proto.KindAPI, fmt.Sprintf(`{"url":"%s?key=%s","method":%q,"timeout_ms":1000,"capture":true,
		"headers":[{"name":"Authorization","value":"Bearer %s"},{"name":"Cookie","value":"%s"}],
		"checks":[{"type":"json","name":"token","op":"eq","want":"%s"},{"type":"body","op":"contains","want":"%s"}]%s%s}`,
		target, secret, method, secret, secret, secret, secret, once, more))
}

// However a task ends, nothing of its request or its answer is in the parts of
// the result that are logged and shown (all but Data), or in a log.
func TestAPIFailuresRepeatNothing(t *testing.T) {
	out := captureLogs(t)
	ca, other := testcert.NewCA(t), testcert.NewCA(t)
	e := New(Options{Caps: allCaps, LocalNets: noLocal, WrapGuardForTest: allowLo, RootCAs: ca.Pool,
		Resolver: fakeResolver{"api.test": "127.0.0.1", "inside.test": "10.0.0.1"}})
	at := func(raw string) string { return fmt.Sprintf("https://api.test:%d/v1", answers(t, ca, raw)) }
	closed, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	refused := fmt.Sprintf("https://api.test:%d/v1", netip.MustParseAddrPort(closed.Addr().String()).Port())
	_ = closed.Close()
	for _, c := range []struct {
		name, target, more string
		code               proto.ErrorCode
	}{
		{"no such name", "https://none.test/v1", "", proto.CodeDNSFailed},
		{"an internal address", "https://inside.test/v1", "", proto.CodeBlockedByPolicy},
		{"refused", refused, "", proto.CodeConnectRefused},
		{"not HTTP", at(secret + "\r\n\r\n"), "", proto.CodeHTTPFailed},
		{"a bad status", at("HTTP/1.1 " + secret + " OK\r\n\r\n"), "", proto.CodeHTTPFailed},
		{"a bad header", at("HTTP/1.1 200 OK\r\n" + secret + "\r\n\r\n"), "", proto.CodeHTTPFailed},
		{"a bad length", at("HTTP/1.1 200 OK\r\nContent-Length: " + secret + "\r\n\r\n"), "", proto.CodeHTTPFailed},
		{"a bad encoding", at("HTTP/1.1 200 OK\r\nTransfer-Encoding: " + secret + "\r\n\r\n"), "", proto.CodeHTTPFailed},
		{"a bad chunk", at("HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n" + secret + "\r\n"), "", proto.CodeHTTPFailed},
		{"broken off", at("HTTP/1.1 200 OK\r\nContent-Length: 100\r\n\r\n" + secret), "", proto.CodeHTTPFailed},
		{"another certificate", fmt.Sprintf("https://api.test:%d/v1", answers(t, other, "")), "", proto.CodeTLSFailed},
	} {
		for _, m := range []string{"GET", "POST"} {
			res := e.Run(context.Background(), apiTask(m, c.target, c.more), cfg, nil)
			if res.Status != proto.StatusFailed || res.Code != c.code || res.Message == "" {
				t.Errorf("%s, %s: %s/%s %q, want %s", c.name, m, res.Status, res.Code, res.Message, c.code)
			}
			var data proto.APIResult
			if err := json.Unmarshal(res.Data, &data); err != nil || len(data.Checks) != 2 {
				t.Errorf("%s, %s: data %s", c.name, m, res.Data)
			}
			wantNoSecret(t, c.name, res)
		}
	}
	for _, location := range []string{"https://user:" + secret + "@api.test/", "ftp://" + secret + "/", "https://api.test/%zz" + secret} {
		res := e.Run(context.Background(), apiTask("GET", at("HTTP/1.1 302 Found\r\nLocation: "+location+"\r\nContent-Length: 0\r\n\r\n"), `,"max_redirects":3,"redirect_within":"api.test"`), cfg, nil)
		if res.Status != proto.StatusFailed {
			t.Errorf("%s: %s", location, res.Status)
		}
		wantNoSecret(t, location, res)
	}
	// Refused before it ran: the same.
	for _, params := range []string{
		`{"url":"https://api.test/` + secret + `"`,
		`{"url":"https://api.test/","` + secret + `":1}`,
		`{"url":"https://api.test/%zz` + secret + `"}`,
		`{"url":"https://api.test/","headers":[{"name":"Host","value":"` + secret + `"}]}`,
	} {
		tk := task(proto.KindAPI, params)
		code, msg := e.Check(tk, cfg)
		if code != proto.CodeInvalidParams || strings.Contains(msg, secret) {
			t.Errorf("Check: %s %q", code, msg)
		}
		wantNoSecret(t, "refused", e.Run(context.Background(), tk, cfg, nil))
	}
	// And a bug that panics with a part of the request in its hands.
	e = New(Options{Caps: allCaps, LocalNets: noLocal, Resolver: fakeResolver{"api.test": "127.0.0.1"},
		WrapGuardForTest: func(netguard.Checker) netguard.Checker { return tellingGuard{} }})
	res := e.Run(context.Background(), apiTask("POST", "https://api.test/", ""), cfg, nil)
	if res.Status != proto.StatusFailed || res.Code != proto.CodeInternal {
		t.Errorf("panic: %s/%s", res.Status, res.Code)
	}
	wantNoSecret(t, "panic", res)
	if code, msg := e.Check(task(proto.KindAPI, `{"url":"https://192.0.2.1/"}`), cfg); code != proto.CodeInternal || strings.Contains(msg, secret) {
		t.Errorf("panic in Check: %s %q", code, msg)
	}
	if s := out.String(); strings.Contains(s, secret) {
		t.Errorf("the log repeats the request:\n%s", s)
	}
}

type tellingGuard struct{}

func (tellingGuard) Check(netip.Addr) error { panic("a bug with " + secret) }

func wantNoSecret(t *testing.T, name string, r proto.Result) {
	t.Helper()
	valid(t, "result.json", r)
	if len(r.Data) > 0 {
		valid(t, "result-api.json", r.Data)
		var d proto.APIResult
		if json.Unmarshal(r.Data, &d) != nil || strings.Contains(d.HTTP.URL, secret) {
			t.Errorf("%s: the URL %q in the data", name, d.HTTP.URL)
		}
		for _, h := range d.HTTP.Hops {
			if strings.Contains(h.URL, secret) {
				t.Errorf("%s: the URL %q of a hop", name, h.URL)
			}
		}
	}
	r.Data = nil
	if s := fmt.Sprintf("%+v", r); strings.Contains(s, secret) {
		t.Errorf("%s: the result repeats the request: %s", name, s)
	}
}

// A task that is cancelled or runs out of time says whether its request was
// sent.
func TestAPISentOnTimeoutAndCancel(t *testing.T) {
	ca := testcert.NewCA(t)
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	got := make(chan struct{}, 4)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				s := tls.Server(c, &tls.Config{Certificates: []tls.Certificate{ca.Leaf(t, time.Time{}, time.Time{}, "api.test")}})
				// The whole request: its headers and its body can come apart.
				if req, err := http.ReadRequest(bufio.NewReader(s)); err == nil {
					if _, err := io.Copy(io.Discard, req.Body); err == nil {
						got <- struct{}{}
					}
				}
				_, _ = io.Copy(io.Discard, s)
				_ = c.Close()
			}()
		}
	}()
	e := New(Options{Caps: allCaps, LocalNets: noLocal, WrapGuardForTest: allowLo, RootCAs: ca.Pool, Resolver: fakeResolver{"api.test": "127.0.0.1"}})
	tk := apiTask("POST", fmt.Sprintf("https://api.test:%d/", ln.Addr().(*net.TCPAddr).Port), "")
	sent := func(r proto.Result) bool {
		var d proto.APIResult
		if err := json.Unmarshal(r.Data, &d); err != nil {
			t.Errorf("%s without data: %v", r.Status, err)
		}
		return d.Sent
	}
	res := e.Run(context.Background(), tk, cfg, nil)
	if res.Status != proto.StatusTimeout || res.Reason != proto.ReasonHTTPTimeout || !sent(res) {
		t.Errorf("%s/%s/%s, sent %v", res.Status, res.Code, res.Reason, sent(res))
	}
	<-got
	ctx, cancel := context.WithCancel(context.Background())
	go func() { <-got; cancel() }()
	if res := e.Run(ctx, tk, cfg, nil); res.Status != proto.StatusCancelled || !sent(res) {
		t.Errorf("cancelled: %s, sent %v", res.Status, sent(res))
	}
	if res := e.Run(ctx, tk, cfg, nil); res.Status != proto.StatusCancelled || sent(res) {
		t.Errorf("cancelled before it began: %s, sent %v", res.Status, sent(res))
	}
	select {
	case <-got:
		t.Error("a request of a task that was cancelled before it began")
	case <-time.After(150 * time.Millisecond):
	}
}

// The node runs the kind only when its config names it: neither an empty list
// nor that of a center which does not know the kind lets it send anything.
func TestAPINeedsAConfigThatNamesIt(t *testing.T) {
	ca := testcert.NewCA(t)
	port, trapped := trapListener(t, "127.0.0.1:0")
	e := New(Options{Caps: allCaps, LocalNets: noLocal, WrapGuardForTest: allowLo, RootCAs: ca.Pool, Resolver: fakeResolver{"api.test": "127.0.0.1"}})
	for name, kinds := range map[string][]proto.Kind{"no list": nil, "an empty list": {}, "a community node's": proto.DefaultKinds()} {
		c := cfg
		c.AllowedKinds = kinds
		for _, m := range []string{"GET", "POST"} {
			tk := apiTask(m, fmt.Sprintf("https://api.test:%d/", port), "")
			if code, _ := e.Check(tk, c); code != proto.CodeUnsupported {
				t.Errorf("%s, %s: Check = %q, want unsupported", name, m, code)
			}
			if res := e.Run(context.Background(), tk, c, nil); res.Status != proto.StatusFailed || res.Code != proto.CodeUnsupported {
				t.Errorf("%s, %s: %s/%s", name, m, res.Status, res.Code)
			}
		}
		if code, msg := e.Check(task(proto.KindHTTP, `{"url":"https://api.test/"}`), c); code != "" {
			t.Errorf("%s, http: %s %s", name, code, msg)
		}
	}
	if n := trapped.Load(); n != 0 {
		t.Errorf("%d connections", n)
	}
	if code, msg := e.Check(apiTask("GET", "https://api.test/", ""), cfg); code != "" {
		t.Errorf("named: %s %s", code, msg)
	}
}
