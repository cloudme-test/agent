package httpprobe

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.cloud.me/test-agent/probe/core"
	"go.cloud.me/test-agent/proto"
)

// Call is a request of the API check (package apiprobe): one of the http
// kind's, with any method and a body.
//
// Every exchange of a Call has a connection of its own and is made exactly
// once on it. The transport of net/http sends a request again when a server
// answers with certain HTTP/2 or HTTP/3 errors, on the same connection or on a
// new one, also a POST as long as it has no body; that of HTTP/3 does so too. A
// Call uses neither: it opens one connection and gives the request to that
// (http.ClientConn, http3.ClientConn), which has no way to repeat it.
type Call struct {
	// Params are the http kind's; Keywords is not used, and a deadline is the
	// context's. Its headers can hold anything: on a redirect to another origin
	// only the ones that say what answer is wanted go along (travels).
	Params proto.HTTPParams
	Body   string
	// Write marks a request that may change something on the server. It needs
	// https and is the only request of its Call: a redirect is an answer.
	Write bool
	// TestID goes into proto.APITestHeader of a Write.
	TestID string
	// Keep is how much of the last response's body Reply.Body holds, at most.
	Keep int
	// RedirectWithin and RedirectExcept say where a redirect may lead
	// (proto.APIParams). One that leads elsewhere, or from https to http, is the
	// answer.
	RedirectWithin string
	RedirectExcept []string

	body    []byte
	made    bool   // a Write has been handed over
	outside string // the host of the redirect that was not followed
}

// Reply is what became of a Call. On an error it holds what there was until
// then.
type Reply struct {
	HTTP *proto.HTTPResult // nil when it failed before the first connection
	Body []byte
	// Sent: the last request went out to its last byte. It is never false for a
	// request that the server may have got whole.
	Sent bool
	// Answered: HTTP has the status and headers of the last response.
	Answered bool
	// Moved: the last request went to another host than the URL's.
	Moved bool
	// Outside is the host of a redirect that was not followed because of where it
	// leads (Call.RedirectWithin).
	Outside string
}

var (
	errWriteTwice = errors.New("a request with a write method is made once")
	errWritePlain = errors.New("a request with a write method needs https")
	errNoTarget   = errors.New("the redirect leads to no usable URL")
)

// FixedText returns the text of err when it is one of the few errors of this
// package that say something of their own and nothing of the request or the
// server's answer, "" otherwise.
func FixedText(err error) string {
	for _, e := range []error{errNoH2, errH3Plain, errNoTarget, errRedirectMethod} {
		if errors.Is(err, e) {
			return e.Error()
		}
	}
	return ""
}

// Do makes the call. The connection is closed when it returns, so nothing of
// the request can go out later.
func Do(ctx context.Context, env Env, c Call) (*Reply, error) {
	if c.Write {
		c.Params.MaxRedirects, c.Params.ResolveIP = 0, ""
	}
	pr := &prober{env: env, params: c.Params, call: &c}
	res, err := pr.run(ctx)
	r := &Reply{HTTP: res, Body: c.body, Outside: c.outside}
	if h := pr.last; h != nil {
		r.Sent, r.Answered = h.wire.sent.Load(), h.resp != nil
		if u, perr := url.Parse(c.Params.URL); perr == nil {
			r.Moved = lowerASCII(u.Hostname()) != lowerASCII(h.url.Hostname())
		}
	}
	return r, err
}

// target returns the URL to go on to for a redirect from cur.
func (c *Call) target(cur *url.URL, location string) (*url.URL, error) {
	u := redirected(cur, location)
	if u == nil {
		return nil, errNoTarget
	}
	return u, nil
}

// redirected returns the URL a redirect from cur leads to, its host in ASCII and
// lower case, which is what is compared and connected to. nil: it names nothing
// a probe can go to.
func redirected(cur *url.URL, location string) *url.URL {
	if len(location) > maxURLBytes {
		return nil
	}
	u, err := cur.Parse(location)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil {
		return nil
	}
	host := asciiHost(u.Hostname())
	if host == "" {
		return nil
	}
	setHost(u, host)
	return u
}

// setHost puts host in the place of u's, the port kept.
func setHost(u *url.URL, host string) {
	if port := u.Port(); port != "" {
		u.Host = net.JoinHostPort(host, port)
	} else if strings.Contains(host, ":") {
		u.Host = "[" + host + "]"
	} else {
		u.Host = host
	}
}

// follows reports whether a redirect is to be followed, and notes the host of
// one that is not. One without a usable target counts as one to follow, which
// then fails.
func (c *Call) follows(cur *url.URL, location string) bool {
	u := redirected(cur, location)
	if u == nil || proto.RedirectAllowed(u.Hostname(), c.RedirectWithin, c.RedirectExcept) && (cur.Scheme != "https" || u.Scheme == "https") {
		return true
	}
	c.outside = u.Hostname()
	return false
}

// asciiHost returns host in lower case, a name in other letters in its ASCII form
// (IDN), without a dot at the end; "" when it is no host. net/http converts
// names, but shows the result only in the Host line of a request it writes.
func asciiHost(host string) string {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if strings.ContainsFunc(host, func(r rune) bool { return r >= 0x80 }) {
		var b strings.Builder
		req := http.Request{Method: http.MethodGet, URL: &url.URL{Scheme: "http", Host: host, Path: "/"}}
		if req.Write(&b) != nil {
			return ""
		}
		_, line, _ := strings.Cut(b.String(), "\r\nHost: ")
		host, _, _ = strings.Cut(line, "\r\n")
	}
	if !proto.ValidHost(host) {
		return ""
	}
	return host
}

// travels reports whether a header of a Call goes along to another origin: only
// those that say what answer is wanted. Which of the others carries a key the
// agent cannot tell.
func (c *Call) travels(name string) bool {
	switch strings.ToLower(name) {
	case "accept", "accept-encoding", "accept-language":
		return true
	}
	return false
}

// userAgent leaves a write to say who sends it, and nothing else.
func (c *Call) userAgent(given string) string {
	if c.Write {
		return ""
	}
	return given
}

// complete adds to req what only a Call has.
func (c *Call) complete(req *http.Request, w *wire) {
	if req.Header.Get("Accept-Encoding") == "" {
		// Without the header a server may compress; the checks read text.
		req.Header.Set("Accept-Encoding", "identity")
	}
	if c.Write {
		req.Header.Set(proto.APITestHeader, c.TestID)
	}
	if c.Body != "" {
		// Read once: no GetBody, and nothing left to read a second time.
		req.Body = &onceBody{left: c.Body, wire: w}
		req.ContentLength = int64(len(c.Body))
	}
}

// keep passes body on and copies its first Keep bytes.
func (c *Call) keep(body io.ReadCloser) io.ReadCloser { return &keptBody{ReadCloser: body, c: c} }

type keptBody struct {
	io.ReadCloser
	c *Call
}

func (k *keptBody) Read(b []byte) (int, error) {
	n, err := k.ReadCloser.Read(b)
	if room := k.c.Keep - len(k.c.body); room > 0 {
		k.c.body = append(k.c.body, b[:min(n, room)]...)
	}
	return n, err
}

// onceBody is the body of a request, which can be read once.
type onceBody struct {
	left string
	wire *wire
}

func (b *onceBody) Read(p []byte) (int, error) {
	if b.left == "" {
		return 0, io.EOF
	}
	n := copy(p, b.left)
	b.left = b.left[n:]
	if b.left == "" {
		b.wire.whole.Store(true)
	}
	return n, nil
}

func (b *onceBody) Close() error { return nil }

// wire follows the bytes of one request out of the agent, to tell whether the
// server may have got all of it (Reply.Sent).
type wire struct {
	h2     bool
	frames frameWatch // HTTP/2: under the connection's lock
	// whole: the HTTP code has taken the last byte of the request. It has not
	// written it yet.
	whole atomic.Bool
	sent  atomic.Bool
}

// wrote notes that b was written. whole is the value from before the write:
// HTTP/1.1 writes nothing but the request, so the first write that began with
// all of it in hand ends it.
func (w *wire) wrote(b []byte, whole, ok bool) {
	if w.h2 && w.frames.ended(b) || !w.h2 && whole && ok {
		w.sent.Store(true)
	}
}

// frameWatch reads the frames a client writes on an HTTP/2 connection with one
// request, and finds the end of the request: the frame with END_STREAM, or the
// CONTINUATION that completes the header block when that is where the flag
// stood.
type frameWatch struct {
	begun  bool // past the connection preface
	skip   int  // bytes left of the frame's payload (or of the preface)
	head   []byte
	last   bool // the stream ends with this header block
	ending bool // the request ends with this frame
}

const (
	h2Preface      = len("PRI * HTTP/2.0\r\n\r\nSM\r\n\r\n")
	h2FrameHeader  = 9
	h2Data         = 0x0
	h2Headers      = 0x1
	h2Continuation = 0x9
	h2EndStream    = 0x1
	h2EndHeaders   = 0x4
)

// ended takes the bytes written next and reports whether the request ended in
// them.
func (f *frameWatch) ended(b []byte) bool {
	if !f.begun {
		f.begun, f.skip = true, h2Preface
	}
	for {
		n := min(f.skip, len(b))
		f.skip -= n
		b = b[n:]
		if f.skip == 0 && f.ending {
			return true
		}
		if len(b) == 0 {
			return false
		}
		n = min(h2FrameHeader-len(f.head), len(b))
		f.head = append(f.head, b[:n]...)
		b = b[n:]
		if len(f.head) < h2FrameHeader {
			return false
		}
		f.skip = int(f.head[0])<<16 | int(f.head[1])<<8 | int(f.head[2])
		kind, flags := f.head[3], f.head[4]
		f.head = f.head[:0]
		switch kind {
		case h2Data:
			f.ending = flags&h2EndStream != 0
		case h2Headers:
			f.last = flags&h2EndStream != 0
			f.ending = f.last && flags&h2EndHeaders != 0
		case h2Continuation:
			f.ending = f.last && flags&h2EndHeaders != 0
		}
	}
}

// onceConn is the connection of one exchange: the TCP connection, or the TLS
// session on it. Close leaves no Write behind that could still send something.
type onceConn struct {
	net.Conn
	raw  net.Conn // the TCP connection
	wire *wire

	mu     sync.Mutex // held while something is written
	closed atomic.Bool
}

func (c *onceConn) Write(b []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed.Load() {
		return 0, net.ErrClosed
	}
	whole := c.wire.whole.Load()
	n, err := c.Conn.Write(b)
	c.wire.wrote(b[:max(n, 0)], whole, err == nil)
	return n, err
}

// closeWait is how long closing a TLS session may take before the TCP
// connection is cut: a peer that reads nothing would hold it for seconds.
const closeWait = 250 * time.Millisecond

func (c *onceConn) Close() error {
	c.closed.Store(true)
	t := time.AfterFunc(closeWait, func() { _ = c.raw.Close() })
	err := c.Conn.Close() // ends a Write that is under way
	t.Stop()
	_ = c.raw.Close()
	c.mu.Lock() // and that Write has returned
	defer c.mu.Unlock()
	return err
}

// onceTLSConn is an onceConn over TLS, with what the transport asks a TLS
// connection for.
type onceTLSConn struct {
	*onceConn
	tls *tls.Conn
}

func (c onceTLSConn) HandshakeContext(ctx context.Context) error {
	err := c.tls.HandshakeContext(ctx)
	if err == nil {
		c.wire.h2 = c.tls.ConnectionState().NegotiatedProtocol == "h2"
	}
	return err
}

func (c onceTLSConn) ConnectionState() tls.ConnectionState { return c.tls.ConnectionState() }

// closingBody ends the exchange with its body.
type closingBody struct {
	io.ReadCloser
	end func()
}

func (b *closingBody) Close() error {
	err := b.ReadCloser.Close()
	b.end()
	return err
}

// singleH3 is Call.exchange over HTTP/3, set in builds with the http3 tag.
var singleH3 func(ctx context.Context, p *prober, h *hop, req *http.Request, tlsCfg *tls.Config) (*http.Response, error)

// alpn is the protocols offered for http_version.
func alpn(version string) []string {
	switch version {
	case "1.1":
		return []string{"http/1.1"}
	case "2":
		return []string{"h2"}
	}
	return []string{"h2", "http/1.1"}
}

// exchange sends req, the request of h, on a connection of its own and returns
// the response. When it returns an error the connection is closed; otherwise it
// is closed with the response's body.
func (c *Call) exchange(ctx context.Context, p *prober, h *hop, req *http.Request, tlsCfg *tls.Config) (*http.Response, error) {
	c.complete(req, &h.wire)
	if c.Write {
		if h.url.Scheme != "https" {
			return nil, core.Fail(proto.StatusFailed, proto.CodeInvalidParams, errWritePlain)
		}
		if c.made {
			return nil, core.Fail(proto.StatusFailed, proto.CodeInternal, errWriteTwice)
		}
		c.made = true
	}
	trace := h.trace()
	if req.Body == nil {
		trace.WroteHeaders = func() { h.wire.whole.Store(true) }
	}
	ctx = httptrace.WithClientTrace(ctx, trace)
	req = req.WithContext(ctx)
	if p.params.HTTPVersion == "3" {
		if singleH3 == nil {
			// Check already refused it (no http3 capability); this is a fallback.
			return nil, core.Failf(proto.StatusFailed, proto.CodeUnsupported, "HTTP/3 is not built into this agent")
		}
		return singleH3(ctx, p, h, req, tlsCfg)
	}

	task := ctx
	var conn *onceConn
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			raw, err := p.dial(ctx, task, h)
			if err != nil {
				return nil, err
			}
			h.wire.h2 = p.params.HTTPVersion == "2" // without TLS: by prior knowledge
			conn = &onceConn{Conn: raw, raw: raw, wire: &h.wire}
			return conn, nil
		},
		DialTLSContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			raw, err := p.dial(ctx, task, h)
			if err != nil {
				return nil, err
			}
			tlsCfg.NextProtos = alpn(p.params.HTTPVersion)
			sess := tls.Client(raw, tlsCfg)
			conn = &onceConn{Conn: sess, raw: raw, wire: &h.wire}
			return onceTLSConn{onceConn: conn, tls: sess}, nil // the transport starts the handshake
		},
		Protocols:              Protocols(p.params.HTTPVersion, h.url.Scheme),
		HTTP2:                  http2Config(req.Method),
		DisableKeepAlives:      true,
		DisableCompression:     true,
		MaxResponseHeaderBytes: MaxHeaderBytes,
		Proxy:                  nil, // never use proxy environment variables
	}
	cc, err := tr.NewClientConn(ctx, h.url.Scheme, net.JoinHostPort(h.url.Hostname(), strconv.Itoa(h.port)))
	if err != nil {
		if conn != nil {
			_ = conn.Close()
		}
		return nil, err
	}
	end := func() {
		_ = cc.Close()
		_ = conn.Close()
	}
	if err := inTime(ctx); err != nil {
		end()
		return nil, err
	}
	resp, err := cc.RoundTrip(req)
	if err != nil {
		end()
		return nil, err
	}
	h.m.set(&h.m.firstByte) // fallback if the trace hook did not fire
	if resp.TLS != nil {
		h.setTLS(*resp.TLS, nil)
	}
	resp.Body = &closingBody{ReadCloser: resp.Body, end: end}
	return resp, nil
}

// inTime is asked right before a request goes out: the task must still run, by
// the wall clock too. Timers stand still while a machine is suspended, and a
// request that was about to go out would go out when it wakes up, hours late.
func inTime(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if end, ok := ctx.Deadline(); ok && time.Now().Round(0).After(end.Round(0)) {
		return context.DeadlineExceeded
	}
	return nil
}
