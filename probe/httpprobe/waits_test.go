package httpprobe

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"go.cloud.me/test-agent/internal/testcert"
	"go.cloud.me/test-agent/probe/core"
	"go.cloud.me/test-agent/proto"
)

// long is a wait no test here comes to.
const long = 20 * time.Second

// paced runs p with the given waits, and says how long it took and how it ended.
func paced(t *testing.T, ctx context.Context, env Env, p proto.HTTPParams, w core.Waits) (res *proto.HTTPResult, took time.Duration, st proto.Status, code proto.ErrorCode, why proto.FailReason, err error) {
	t.Helper()
	begin := time.Now()
	res, err = (&prober{env: env, params: p, waits: w}).run(ctx)
	took = time.Since(begin)
	if err != nil {
		st, code, why = core.Explain(ctx, err, proto.CodeHTTPFailed)
	}
	if res != nil {
		valid(t, "result-http.json", res)
	}
	return res, took, st, code, why, err
}

func within(t *testing.T, name string, took, from, to time.Duration) {
	t.Helper()
	if took < from || took > to {
		t.Errorf("%s: %v, want %v to %v", name, took, from, to)
	}
}

// A server that takes the ClientHello and says nothing holds the test for the wait for
// its first byte, not for the whole limit; one that begins its answer has longer.
func TestSilentHandshakeEndsEarly(t *testing.T) {
	const answer, whole = time.Second, 2 * time.Second
	w := core.Waits{Connect: long, Answer: answer, Handshake: whole, Body: long}
	silent := rawServer(t, func(c *net.TCPConn) { readClientHello(t, c); hold(c) })
	halfway := rawServer(t, func(c *net.TCPConn) {
		readClientHello(t, c)
		_, _ = c.Write([]byte{22, 3, 3, 0, 122, 2}) // the beginning of a ServerHello
		hold(c)
	})
	ctx, cancel := context.WithTimeout(t.Context(), long)
	defer cancel()
	for _, call := range []bool{false, true} {
		name := fmt.Sprintf("silent (call %v)", call)
		run := func(port uint16) (*proto.HTTPResult, time.Duration, proto.Status, proto.ErrorCode, proto.FailReason, error) {
			p := params(fmt.Sprintf("https://127.0.0.1:%d/", port))
			if !call {
				return paced(t, ctx, testEnv(t, nil, nil), p, w)
			}
			begin := time.Now()
			res, err := (&prober{env: testEnv(t, nil, nil), params: p, waits: w, call: &Call{Params: p}}).run(ctx)
			st, code, why := core.Explain(ctx, err, proto.CodeHTTPFailed)
			return res, time.Since(begin), st, code, why, err
		}
		res, took, st, code, why, err := run(silent)
		wantReason(t, name, st, code, why, proto.StatusTimeout, proto.CodeTimeout, proto.ReasonTLSTimeout)
		within(t, name, took, answer, answer+3*time.Second)
		if res == nil || res.RemoteIP != "127.0.0.1" || res.Timing.ConnectMs <= 0 {
			t.Errorf("%s: partial result %+v", name, res)
		}
		if msg := core.SafeMessage(err); msg != "no answer to the ClientHello within 1s" {
			t.Errorf("%s: %q", name, msg)
		}
		_, took, st, code, why, err = run(halfway)
		wantReason(t, "halfway", st, code, why, proto.StatusTimeout, proto.CodeTimeout, proto.ReasonTLSTimeout)
		within(t, "halfway", took, whole, whole+3*time.Second)
		if msg := core.SafeMessage(err); msg != "TLS handshake not finished within 2s" {
			t.Errorf("halfway: %q", msg)
		}
	}
}

// A limit that is shorter than a wait ends the test at that time, with the step it hung
// in as the reason.
func TestAShortLimitStillEndsTheTest(t *testing.T) {
	w := core.WaitsWithin(300 * time.Millisecond)
	for _, c := range []struct {
		name, scheme string
		serve        func(*net.TCPConn)
		why          proto.FailReason
	}{
		{"handshake", "https", func(c *net.TCPConn) { readClientHello(t, c); hold(c) }, proto.ReasonTLSTimeout},
		{"header", "http", func(c *net.TCPConn) { readRequest(t, c); hold(c) }, proto.ReasonHTTPTimeout},
		{"body", "http", func(c *net.TCPConn) {
			readRequest(t, c)
			_, _ = io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Length: 1000\r\n\r\nx")
			hold(c)
		}, proto.ReasonHTTPTimeout},
	} {
		port := rawServer(t, c.serve)
		ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
		_, took, st, code, why, _ := paced(t, ctx, testEnv(t, nil, nil), params(fmt.Sprintf("%s://127.0.0.1:%d/", c.scheme, port)), w)
		cancel()
		wantReason(t, c.name, st, code, why, proto.StatusTimeout, proto.CodeTimeout, c.why)
		within(t, c.name, took, 290*time.Millisecond, 3*time.Second)
	}
}

// A handshake that is slow but goes on, a header that is late and a body that comes in
// drops are what the test is there to measure.
func TestSlowAnswersAreMeasured(t *testing.T) {
	ca := testcert.NewCA(t)
	cert := ca.Leaf(t, time.Time{}, time.Time{}, "site.test", "127.0.0.1")
	const step = 500 * time.Millisecond
	port := rawServer(t, func(c *net.TCPConn) {
		time.Sleep(step)
		tc := tls.Server(slowWrites{c, step}, &tls.Config{Certificates: []tls.Certificate{cert}, NextProtos: []string{"http/1.1"}})
		buf := make([]byte, 4096)
		if _, err := tc.Read(buf); err != nil {
			t.Errorf("server: %v", err)
			return
		}
		time.Sleep(4 * step) // longer than any wait below
		_, _ = io.WriteString(tc, "HTTP/1.1 200 OK\r\nContent-Length: 4\r\n\r\n")
		for range 4 {
			time.Sleep(step)
			_, _ = io.WriteString(tc, "x")
		}
	})
	w := core.Waits{Connect: 3 * step, Answer: 3 * step, Handshake: long, Body: 3 * step}
	r := newResolver(map[string][]string{"site.test": {"127.0.0.1"}})
	res, _, _, _, _, err := paced(t, t.Context(), testEnv(t, r, ca.Pool), params(fmt.Sprintf("https://site.test:%d/", port)), w)
	if err != nil || res.Status != 200 || res.BodyBytes != 4 {
		t.Fatalf("%+v, %v", res, err)
	}
}

type slowWrites struct {
	net.Conn
	d time.Duration
}

func (c slowWrites) Write(b []byte) (int, error) {
	time.Sleep(c.d / 4)
	return c.Conn.Write(b)
}

// The limits of the handshake end with it: a header that comes later than any of them,
// and than the wait for a body, is what the test measures.
func TestAHeaderLaterThanEveryStep(t *testing.T) {
	ca := testcert.NewCA(t)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(5 * time.Second)
		fmt.Fprint(w, page)
	}))
	srv.EnableHTTP2 = true
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{ca.Leaf(t, time.Time{}, time.Time{}, "site.test", "127.0.0.1")}}
	srv.StartTLS()
	t.Cleanup(srv.Close) // after the subtests, which run side by side
	env := testEnv(t, newResolver(map[string][]string{"site.test": {"127.0.0.1"}}), ca.Pool)
	const step = 2 * time.Second
	w := core.Waits{Connect: step, Answer: step, Handshake: step, Body: step}
	for _, version := range []string{"1.1", "2"} {
		for _, call := range []bool{false, true} {
			t.Run(fmt.Sprintf("HTTP %s, call %v", version, call), func(t *testing.T) {
				t.Parallel()
				p := params(fmt.Sprintf("https://site.test:%d/", srv.Listener.Addr().(*net.TCPAddr).Port))
				p.HTTPVersion = version
				pr := &prober{env: env, params: p, waits: w}
				if call {
					pr.call = &Call{Params: p}
				}
				ctx, cancel := context.WithTimeout(t.Context(), long)
				defer cancel()
				res, err := pr.run(ctx)
				if err != nil || res.Status != 200 || res.BodyBytes != int64(len(page)) || res.Timing.TTFBMs < 4900 {
					t.Errorf("%v, %+v", err, res)
				}
			})
		}
	}
}

// A body that stops ends the test after the wait for more of it. What has come is
// reported.
func TestABodyThatStops(t *testing.T) {
	port := rawServer(t, func(c *net.TCPConn) {
		readRequest(t, c)
		_, _ = io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\n\r\ndata: 1\n\n")
		hold(c)
	})
	w := core.Waits{Connect: long, Answer: long, Handshake: long, Body: 300 * time.Millisecond}
	res, took, st, code, why, err := paced(t, t.Context(), testEnv(t, nil, nil), params(fmt.Sprintf("http://127.0.0.1:%d/", port)), w)
	wantReason(t, "a body that stops", st, code, why, proto.StatusTimeout, proto.CodeTimeout, proto.ReasonHTTPTimeout)
	within(t, "a body that stops", took, 300*time.Millisecond, 4*time.Second)
	if res == nil || res.Status != 200 || res.BodyBytes != 9 {
		t.Errorf("%+v", res)
	}
	if msg := core.SafeMessage(err); msg != "no more of the body within 300ms" {
		t.Errorf("%q", msg)
	}
}

// When the probe has read as much as it reads, the measurement is made: a body that
// neither ends nor goes on then does not hold it, let alone spoil it.
func TestABodyThatStopsWhereTheProbeDoes(t *testing.T) {
	big := strings.Repeat("x", proto.MaxBodyBytes)
	for _, c := range []struct {
		name, header string
		ends         bool // the server ends the body there; else it says nothing more
		truncated    bool
	}{
		{"no length, silent", "", false, true},
		{"no length, ended", "", true, false},
		{"longer by its length, silent", fmt.Sprintf("Content-Length: %d\r\n", len(big)+1), false, true},
		{"as long as is read", fmt.Sprintf("Content-Length: %d\r\n", len(big)), false, false},
	} {
		port := rawServer(t, func(s *net.TCPConn) {
			readRequest(t, s)
			_, _ = io.WriteString(s, "HTTP/1.1 200 OK\r\nConnection: close\r\n"+c.header+"\r\n"+big)
			if !c.ends {
				hold(s)
			}
		})
		ctx, cancel := context.WithTimeout(t.Context(), long)
		w := core.Waits{Connect: long, Answer: long, Handshake: long, Body: long}
		res, took, _, _, _, err := paced(t, ctx, testEnv(t, nil, nil), params(fmt.Sprintf("http://127.0.0.1:%d/", port)), w)
		cancel()
		if err != nil || res.BodyBytes != proto.MaxBodyBytes || res.Truncated != c.truncated {
			t.Errorf("%s: %v, %+v", c.name, err, res)
		}
		within(t, c.name, took, 0, 8*time.Second)
		if res != nil && res.Timing.DownloadMs > float64(took.Milliseconds())-100 && c.header == "" && !c.ends {
			t.Errorf("%s: the look for more is in the download's time: %v of %v", c.name, res.Timing.DownloadMs, took)
		}
	}
}

// Each hop has its waits for itself.
func TestEveryHopHasItsWaits(t *testing.T) {
	silent := rawServer(t, func(c *net.TCPConn) { readClientHello(t, c); hold(c) })
	first := rawServer(t, func(c *net.TCPConn) {
		readRequest(t, c)
		fmt.Fprintf(c, "HTTP/1.1 302 Found\r\nLocation: https://127.0.0.1:%d/\r\nContent-Length: 0\r\n\r\n", silent)
	})
	p := params(fmt.Sprintf("http://127.0.0.1:%d/", first))
	p.MaxRedirects = 3
	w := core.Waits{Connect: long, Answer: 300 * time.Millisecond, Handshake: long, Body: long}
	res, took, st, code, why, _ := paced(t, t.Context(), testEnv(t, nil, nil), p, w)
	wantReason(t, "second hop", st, code, why, proto.StatusTimeout, proto.CodeTimeout, proto.ReasonTLSTimeout)
	within(t, "second hop", took, 300*time.Millisecond, 4*time.Second)
	if res == nil || len(res.Hops) != 1 || res.Hops[0].Status != http.StatusFound {
		t.Errorf("%+v", res)
	}
}

// The end of the task is not the end of a step.
func TestACancelledTestDidNotGiveUp(t *testing.T) {
	port := rawServer(t, func(c *net.TCPConn) { readClientHello(t, c); hold(c) })
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(200*time.Millisecond, cancel)
	_, _, st, code, why, err := paced(t, ctx, testEnv(t, nil, nil), params(fmt.Sprintf("https://127.0.0.1:%d/", port)), core.WaitsWithin(long))
	wantReason(t, "cancelled", st, code, why, proto.StatusCancelled, "", "")
	if f := (*core.Failure)(nil); errors.As(err, &f) && f.Status == proto.StatusTimeout {
		t.Errorf("%v", err)
	}
}
