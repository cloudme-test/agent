package probe

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/http2"

	"go.cloud.me/test-agent/internal/testcert"
	"go.cloud.me/test-agent/proto"
)

// heldServer accepts connections, over TLS when conf is set, waits for the
// client's first bytes when asks is set, lets say write what it likes, and then
// holds the connection until the client closes it. open counts the connections
// the client has not closed.
func heldServer(t *testing.T, conf *tls.Config, asks bool, say func(c net.Conn)) (port uint16, open *atomic.Int32) {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	open = &atomic.Int32{}
	go func() {
		for {
			raw, err := ln.Accept()
			if err != nil {
				return
			}
			open.Add(1)
			t.Cleanup(func() { _ = raw.Close() })
			go func() {
				defer open.Add(-1)
				c := raw
				if conf != nil {
					c = tls.Server(raw, conf)
				}
				if asks {
					if _, err := c.Read(make([]byte, 16<<10)); err != nil {
						return
					}
				}
				say(c)
				_, _ = io.Copy(io.Discard, c)
			}()
		}
	}()
	return netip.MustParseAddrPort(ln.Addr().String()).Port(), open
}

func says(s string) func(net.Conn) { return func(c net.Conn) { _, _ = io.WriteString(c, s) } }

// drips writes first and then a byte every few milliseconds, for as long as
// anybody listens.
func drips(first, b string) func(net.Conn) {
	return func(c net.Conn) {
		_, err := io.WriteString(c, first)
		for ; err == nil; _, err = io.WriteString(c, b) {
			time.Sleep(20 * time.Millisecond)
		}
	}
}

// h2Headers answers the first stream of an HTTP/2 connection with headers and
// no body.
func h2Headers(c net.Conn) {
	fr := http2.NewFramer(c, nil)
	_ = fr.WriteSettings()
	_ = fr.WriteSettingsAck()
	_ = fr.WriteHeaders(http2.HeadersFrameParam{StreamID: 1, BlockFragment: []byte{0x88}, EndHeaders: true}) // :status 200
}

type heldCase struct {
	name string
	kind proto.Kind
	// params takes the port.
	params string
	alpn   []string // nil: no TLS at the server
	asks   bool
	say    func(net.Conn)
}

const (
	switching = "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: x\r\n\r\n"
	halfBody  = "HTTP/1.1 200 OK\r\nContent-Type: application/dns-message\r\nContent-Length: 100\r\n\r\nhalf"
	openEnd   = "HTTP/1.1 200 OK\r\nContent-Type: application/dns-message\r\nConnection: close\r\n\r\n"
)

func heldCases() []heldCase {
	var out []heldCase
	h1, h2 := []string{"http/1.1"}, []string{"h2"}
	const (
		plain  = `{"url":"http://127.0.0.1:%d/"}`
		secure = `{"url":"https://127.0.0.1:%d/"}`
		doh    = `{"url":"https://127.0.0.1:%d/dns-query","name":"example.com","count":1}`
		dot    = `{"host":"127.0.0.1","port":%d,"name":"example.com","count":1}`
		smtp   = `{"host":"127.0.0.1","port":%d,"starttls":"smtp"}`
		insp   = `{"host":"127.0.0.1","port":%d}`
		dnsTCP = `{"name":"example.com","resolver":"127.0.0.1:%d","transport":"tcp"}`
	)
	for _, k := range []struct {
		name   string
		kind   proto.Kind
		params string
		alpn   []string
	}{{"http", proto.KindHTTP, plain, nil}, {"https", proto.KindHTTP, secure, h1}, {"doh", proto.KindDoH, doh, h1}} {
		for _, a := range []struct {
			name string
			say  func(net.Conn)
		}{{"nothing", says("")}, {"101", says(switching)}, {"101 and some bytes", says(switching + "x")}, {"half a head", says("HTTP/1.1 200 OK\r\nContent-Le")},
			{"half a body", says(halfBody)}, {"a body without an end", says(openEnd + "x")}, {"a slow body without an end", drips(openEnd, "x")},
			{"a slow head", drips("HTTP/1.1 200 OK\r\nX-A: ", "x")}, {"103 for ever", drips("", "HTTP/1.1 103 Early Hints\r\n\r\n")}} {
			out = append(out, heldCase{k.name + ", " + a.name, k.kind, k.params, k.alpn, true, a.say})
		}
	}
	return append(out,
		heldCase{"http/2, nothing", proto.KindHTTP, secure, h2, true, says("")},
		heldCase{"http/2, headers only", proto.KindHTTP, secure, h2, true, h2Headers},
		heldCase{"doh over http/2, nothing", proto.KindDoH, doh, h2, true, says("")},
		heldCase{"doh over http/2, headers only", proto.KindDoH, doh, h2, true, h2Headers},
		heldCase{"https, no handshake", proto.KindHTTP, secure, nil, true, says("")},
		heldCase{"dot, no handshake", proto.KindDoT, dot, nil, true, says("")},
		heldCase{"dot, nothing", proto.KindDoT, dot, []string{"dot"}, true, says("")},
		heldCase{"dot, half an answer", proto.KindDoT, dot, []string{"dot"}, true, says("\x00\x40half")},
		heldCase{"dot, a slow answer", proto.KindDoT, dot, []string{"dot"}, true, drips("\xff\xff", "x")},
		heldCase{"tls, nothing", proto.KindTLS, insp, nil, true, says("")},
		heldCase{"tls, half a record", proto.KindTLS, insp, nil, true, says("\x16\x03\x03\x10\x00half")},
		heldCase{"tls, a slow record", proto.KindTLS, insp, nil, true, drips("\x16\x03\x03\x3f\x00", "x")},
		heldCase{"starttls, no greeting", proto.KindTLS, smtp, nil, false, says("")},
		heldCase{"starttls, half a greeting", proto.KindTLS, smtp, nil, false, says("220-mail\r\n220")},
		heldCase{"starttls, a slow greeting", proto.KindTLS, smtp, nil, false, drips("220 ", "x")},
		heldCase{"dns over tcp, nothing", proto.KindDNS, dnsTCP, nil, true, says("")},
		heldCase{"dns over tcp, half an answer", proto.KindDNS, dnsTCP, nil, true, says("\x00\x40half")},
	)
}

// endsInTime runs tk twice against a server that holds the line, once until its
// time is up and once until it is cancelled, and checks that it ends then.
func endsInTime(t *testing.T, e *Executor, tk proto.Task) {
	t.Helper()
	const slack = 3 * time.Second // of a busy host
	for _, c := range []struct {
		name  string
		after time.Duration
		want  proto.Status
		ctx   func() (context.Context, context.CancelFunc)
	}{
		{"time up", time.Second, proto.StatusTimeout, func() (context.Context, context.CancelFunc) {
			return context.WithTimeout(context.Background(), time.Second)
		}},
		{"cancelled", 500 * time.Millisecond, proto.StatusCancelled, func() (context.Context, context.CancelFunc) {
			ctx, cancel := context.WithCancel(context.Background())
			time.AfterFunc(500*time.Millisecond, cancel)
			return ctx, cancel
		}},
	} {
		ctx, cancel := c.ctx()
		done := make(chan proto.Result, 1)
		begin := time.Now()
		go func() { done <- e.Run(ctx, tk, cfg, nil) }()
		select {
		case r := <-done:
			// A slow greeting or head may run into a limit of the probe first.
			if r.Status != c.want && !(r.Status == proto.StatusFailed && time.Since(begin) < c.after) {
				t.Errorf("%s: %s/%s %s after %v, want %s", c.name, r.Status, r.Code, r.Message, time.Since(begin), c.want)
			}
		case <-time.After(c.after + slack):
			t.Errorf("%s: the task still runs %v later", c.name, slack)
		}
		cancel()
	}
}

// A task ends when its time is up or when it is cancelled, whatever the server
// does, and its connections are closed then.
func TestTasksEndWhileTheServerHoldsTheLine(t *testing.T) {
	ca := testcert.NewCA(t)
	leaf := ca.Leaf(t, time.Time{}, time.Time{}, "127.0.0.1")
	e := encExec(ca)
	for _, c := range heldCases() {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			var conf *tls.Config
			if c.alpn != nil {
				conf = &tls.Config{Certificates: []tls.Certificate{leaf}, NextProtos: c.alpn}
			}
			port, open := heldServer(t, conf, c.asks, c.say)
			tk := task(c.kind, fmt.Sprintf(c.params, port))
			if code, msg := e.Check(tk, cfg); code != "" {
				t.Fatalf("Check: %s %s", code, msg)
			}
			endsInTime(t, e, tk)
			for end := time.Now().Add(3 * time.Second); open.Load() > 0; time.Sleep(10 * time.Millisecond) {
				if time.Now().After(end) {
					t.Fatalf("%d connections are still open", open.Load())
				}
			}
		})
	}
}
