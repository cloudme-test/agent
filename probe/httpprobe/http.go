// Package httpprobe implements the HTTP/HTTPS probe: GET or HEAD, HTTP/1.1, 2
// (and 3 in builds with the http3 tag), phase timing, redirects re-checked hop
// by hop, a 2 MB body cap, body SHA-256, <title>, keyword matching and the
// certificate chain. The body itself is never returned.
package httpprobe

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.cloud.me/test-agent/nameservers"
	"go.cloud.me/test-agent/netguard"
	"go.cloud.me/test-agent/probe/core"
	"go.cloud.me/test-agent/probe/rxstamp"
	"go.cloud.me/test-agent/probe/tlsx"
	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/version"
)

const (
	// MaxHeaderBytes bounds the response header block.
	MaxHeaderBytes = 64 << 10
	titleScanBytes = 64 << 10
	maxTitleRunes  = 256
	// maxURLBytes bounds the URL of every hop, redirects included (the same
	// limit proto applies to HTTPParams.URL).
	maxURLBytes = 2048
	// uaPrefix starts every User-Agent the agent sends.
	uaPrefix = "CloudMeTest/"
)

// Env is what the HTTP probe needs from the executor.
type Env struct {
	Guard    netguard.Checker
	Resolver netguard.Resolver
	Family   netguard.Family
	// UserAgent is proto.NodeConfig.UserAgent. It must start with
	// "CloudMeTest/"; anything else (or "") means DefaultUserAgent(), so a
	// node never measures under someone else's name. A User-Agent from the
	// task's headers is appended after it, never replacing it.
	UserAgent string
	// RootCAs verifies server certificates; nil means the system roots.
	RootCAs *x509.CertPool
}

// DefaultUserAgent is used when the center sent no usable user agent.
func DefaultUserAgent() string {
	return uaPrefix + version.String() + " (+https://www.cloud.me/bot)"
}

// UserAgent is the User-Agent a probe sends: configured
// (proto.NodeConfig.UserAgent) when it starts with "CloudMeTest/", otherwise
// DefaultUserAgent(). The DoH probe sends it too.
func UserAgent(configured string) string {
	if !strings.HasPrefix(configured, uaPrefix) {
		return DefaultUserAgent()
	}
	return configured
}

func (e Env) userAgent(extra string) string {
	ua := UserAgent(e.UserAgent)
	if extra != "" {
		ua += " " + extra
	}
	return ua
}

// marks records the phase boundaries of one request, and the phase it is in
// (stage: what a failure is marked with, core.InPhase). Transport callbacks
// run on other goroutines, hence the mutex.
type marks struct {
	mu                                                                         sync.Mutex
	start, dnsDone, connStart, connDone, tlsStart, tlsDone, firstByte, bodyEnd time.Time
	stage                                                                      core.Phase
	// tcpRTT is the kernel's round trip of the TCP connect in µs, 0 for none
	// (timing's tcp_rtt_us).
	tcpRTT int64
	// dns says what of the lookup was waiting for the node's own name servers.
	dns nameservers.Timing
}

// connected records the kernel's round trip of the connect that made c
// (rxstamp.ConnectRTT), right after connDone was set.
func (m *marks) connected(c net.Conn) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.tcpRTT != 0 || m.connStart.IsZero() || m.connDone.Before(m.connStart) {
		return
	}
	if us, ok := rxstamp.ConnectRTT(c, m.connDone.Sub(m.connStart)); ok {
		m.tcpRTT = us
	}
}

// enter records that the request moved on to phase p.
func (m *marks) enter(p core.Phase) {
	m.mu.Lock()
	m.stage = p
	m.mu.Unlock()
}

// advance moves the request from phase from to phase to, and does nothing
// when it is in another phase by now.
func (m *marks) advance(from, to core.Phase) {
	m.mu.Lock()
	if m.stage == from {
		m.stage = to
	}
	m.mu.Unlock()
}

func (m *marks) phase() core.Phase {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.stage
}

func (m *marks) set(p *time.Time) {
	m.mu.Lock()
	if p.IsZero() {
		*p = time.Now()
	}
	m.mu.Unlock()
}

func (m *marks) noDNS() {
	m.mu.Lock()
	m.dnsDone = m.start
	m.mu.Unlock()
}

func span(a, b time.Time) float64 {
	if a.IsZero() || b.IsZero() || b.Before(a) {
		return 0
	}
	return core.Ms(b.Sub(a))
}

// timing converts the marks into phases: DNS, TCP connect, TLS handshake,
// TTFB (from the connection being ready to the first response byte),
// download (first byte to end of body) and total (start to end of body); next
// to the connect, the kernel's round trip of it where there is one.
func (m *marks) timing() proto.HTTPTiming {
	m.mu.Lock()
	defer m.mu.Unlock()
	ready := m.connDone
	if !m.tlsDone.IsZero() {
		ready = m.tlsDone
	}
	t := proto.HTTPTiming{
		DNSMs:      span(m.start, m.dnsDone),
		ConnectMs:  span(m.connStart, m.connDone),
		TLSMs:      span(m.tlsStart, m.tlsDone),
		TTFBMs:     span(ready, m.firstByte),
		DownloadMs: span(m.firstByte, m.bodyEnd),
		TotalMs:    span(m.start, m.bodyEnd),

		TCPRTTMicros: m.tcpRTT,
	}
	m.dns.Into(&t.DNSMs, &t.TotalMs, &t.DNSWaitMs, &t.DNSClock)
	return t
}

// settle asks look, when the request is over, what of its lookup was waiting.
func (m *marks) settle(look *nameservers.Look) {
	if look == nil {
		return
	}
	t := look.Settle()
	m.mu.Lock()
	m.dns = t
	m.mu.Unlock()
}

// hop is one request/response exchange.
type hop struct {
	url      *url.URL
	ip       netip.Addr
	port     int // 1–65535, from portOf
	m        marks
	resp     *http.Response
	tls      *proto.TLSInfo
	tlsMu    sync.Mutex
	verifyEr error
	noH2     bool              // http_version 2 over TLS, but the server did not negotiate h2
	wire     wire              // what went out of a Call's request
	look     *nameservers.Look // of the host's lookup; nil: there was none
	pace     *core.Pace        // ends the exchange at a step that takes too long
	ctx      context.Context   // of the exchange: it ends with the task, or by pace
	end      context.CancelCauseFunc
}

// gaveUp is the failure of the exchange when a step of it took too long, else nil.
func (h *hop) gaveUp() *core.Failure {
	if h.ctx == nil {
		return nil
	}
	return core.GaveUp(h.ctx)
}

// errNoH2 ends a task with http_version "2" whose server does not speak
// HTTP/2 over TLS. It is not a certificate failure, so it never goes into
// verifyEr.
var errNoH2 = errors.New("server does not support HTTP/2")

var errH3Plain = errors.New("HTTP/3 needs an https URL")

// errRedirectMethod ends a task whose next redirect names another method in its
// query (proto.QueryNamesMethod). The address is a server's, but the request is
// the probe's, and it only reads.
var errRedirectMethod = errors.New("the redirect names another method in its query")

func (h *hop) tlsResult() *proto.TLSInfo {
	h.tlsMu.Lock()
	defer h.tlsMu.Unlock()
	return h.tls
}

// setTLS records the session. verifyErr is the chain's verification (nil:
// it verified; the session of a response that came back verified, since
// VerifyConnection would have failed the handshake otherwise). Verified and
// the leaf's key go with it (agents 1.3.0 and later): the center shows a
// certificate's subject, issuer and names only for a leaf key other networks
// confirm, and only of a session that verified.
func (h *hop) setTLS(cs tls.ConnectionState, verifyErr error) {
	h.tlsMu.Lock()
	h.tls = tlsx.Info(cs)
	verified := verifyErr == nil
	h.tls.Verified = &verified
	h.tls.LeafSPKI = tlsx.LeafSPKI(cs)
	if verifyErr != nil {
		h.verifyEr = verifyErr
	}
	h.tlsMu.Unlock()
}

// portOf returns the port of u (80 or 443 when absent). A port outside
// 1–65535 is an error: uint16 would silently wrap it to another port.
func portOf(u *url.URL) (int, error) {
	s := u.Port()
	if s == "" {
		if u.Scheme == "https" {
			return 443, nil
		}
		return 80, nil
	}
	p, err := strconv.Atoi(s)
	if err != nil || p < 1 || p > 65535 {
		return 0, fmt.Errorf("port %q is outside 1-65535", s)
	}
	return p, nil
}

// Protocols is the transport's protocol set for http_version (auto, 1.1 or
// 2; "3" is not a TCP protocol and gets auto's) and the URL's scheme. The DoH
// probe uses it too.
func Protocols(version, scheme string) *http.Protocols {
	var p http.Protocols
	switch version {
	case "1.1":
		p.SetHTTP1(true)
	case "2":
		if scheme == "https" {
			// Offers ALPN h2 only; the transport alone would still fall back to
			// HTTP/1.1 when the server answers without ALPN, so do() also
			// requires "h2" to be negotiated in VerifyConnection.
			p.SetHTTP2(true)
		} else {
			p.SetUnencryptedHTTP2(true) // h2c with prior knowledge
		}
	default: // auto: HTTP/2 when the server offers it over TLS, else HTTP/1.1
		p.SetHTTP1(true)
		p.SetHTTP2(true)
	}
	return &p
}

const (
	// bodyWindow is a little more than the probe reads of a body, so that a
	// window never makes a download take longer than the network does: with a
	// smaller one a server a long way off waits for the leave to go on, once
	// for every window, and the speed shown would be the window's.
	bodyWindow = proto.MaxBodyBytes + 64<<10
	// headWindow is for a response without a body.
	headWindow = 128 << 10
)

// window is how many bytes of a response to method a server may send over
// HTTP/2 and HTTP/3 before the probe has read them. What comes in after the
// probe has turned away, from a redirect or at the end of what it reads, is
// memory and traffic for nothing: the defaults allow 4 MiB (HTTP/2) and up to
// 6 MiB (HTTP/3) of it for every request.
func window(method string) int {
	if method == http.MethodHead {
		return headWindow
	}
	return bodyWindow
}

// http2Config is the HTTP/2 configuration of a request with method.
func http2Config(method string) *http.HTTP2Config {
	return &http.HTTP2Config{MaxReceiveBufferPerStream: window(method), MaxReceiveBufferPerConnection: window(method)}
}

// afterConnect (tests only; nil otherwise) runs once a TCP connection is
// established, before anything is written on it.
var afterConnect func(net.Conn)

// fetchH3 is set by h3.go in builds with the http3 tag.
var fetchH3 func(ctx context.Context, env Env, h *hop, req *http.Request, tlsCfg *tls.Config) (*http.Response, error)

// do performs one exchange. pinned, when valid, replaces DNS (resolve_ip).
// dropCredentials leaves the task's Cookie and Authorization headers out.
//
// The address of a host that an earlier request of the test looked up is used again: a
// redirect to the same name learns nothing by a second lookup. It is checked again, here
// and at the dial.
func (p *prober) do(ctx context.Context, method string, u *url.URL, pinned netip.Addr, dropCredentials bool) (*hop, error) {
	if p.params.HTTPVersion == "3" && fetchH3 != nil && u.Scheme != "https" {
		// HTTP/3 exists only over TLS. Every hop passes here, so a redirect to
		// http:// ends the task too, before the host is resolved or anything is
		// sent. Without fetchH3 the fallback below reports unsupported instead.
		return nil, core.Fail(proto.StatusFailed, proto.CodeHTTPFailed, errH3Plain)
	}
	port, err := portOf(u)
	if err != nil {
		return nil, core.Fail(proto.StatusFailed, proto.CodeHTTPFailed, err)
	}
	h := &hop{url: u, port: port}
	h.m.set(&h.m.start)
	host := u.Hostname()
	if pinned.IsValid() {
		if err := p.env.Guard.Check(pinned); err != nil {
			return nil, err
		}
		h.ip = pinned
	} else if known, ok := p.known[nameKey(host)]; ok {
		if err := p.env.Guard.Check(known); err != nil {
			return nil, core.InPhase(core.PhaseDNS, err)
		}
		h.ip, h.m.dns.Clock = known, nameservers.ClockEarlier
	} else {
		watched, look := nameservers.Watch(ctx)
		ip, err := netguard.Resolve(watched, p.env.Guard, p.env.Resolver, host, p.env.Family)
		if err != nil {
			return nil, core.InPhase(core.PhaseDNS, err)
		}
		h.ip = ip
		if _, err := netip.ParseAddr(host); err != nil {
			h.look = look
			if p.known == nil {
				p.known = map[string]netip.Addr{}
			}
			p.known[nameKey(host)] = ip
		}
	}
	if h.look == nil {
		h.m.noDNS() // no lookup happened: DNSMs is 0
	} else {
		h.m.set(&h.m.dnsDone)
	}

	h.ctx, h.end = context.WithCancelCause(ctx)
	ctx, h.pace = h.ctx, core.NewPace(h.end)
	defer func() {
		if h.resp == nil { // else it ends with the body (over)
			h.over()
		}
	}()
	tlsCfg := &tls.Config{
		ServerName:       host,
		CurvePreferences: tlsx.Groups(),
		// Verification is done in VerifyConnection so that the certificate
		// chain is recorded even when it does not verify.
		InsecureSkipVerify: true,
		VerifyConnection: func(cs tls.ConnectionState) error {
			err := tlsx.Verify(cs, host, p.env.RootCAs)
			h.setTLS(cs, err)
			if err == nil && p.params.HTTPVersion == "2" && cs.NegotiatedProtocol != "h2" {
				// "2" means h2 only. The transport would carry on over HTTP/1.1
				// when the server answers the ALPN offer with nothing, so stop
				// here, before any request is written.
				h.tlsMu.Lock()
				h.noH2 = true
				h.tlsMu.Unlock()
				return errNoH2
			}
			return err
		},
	}
	if p.params.HTTPVersion == "1.1" {
		// Offer ALPN like curl --http1.1 does; for auto and 2 the transport
		// fills in "h2" and "http/1.1" itself.
		tlsCfg.NextProtos = []string{"http/1.1"}
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), nil)
	if err != nil {
		return nil, core.Fail(proto.StatusFailed, proto.CodeHTTPFailed, err)
	}
	var userUA string
	for _, hd := range p.params.Headers {
		switch {
		case strings.EqualFold(hd.Name, "User-Agent"):
			userUA = hd.Value
		case dropCredentials && (p.call != nil && !p.call.travels(hd.Name) || strings.EqualFold(hd.Name, "Cookie") || strings.EqualFold(hd.Name, "Authorization")):
			// credentials stay with the origin they were meant for (see credentialsFollow)
		default:
			req.Header.Add(hd.Name, hd.Value)
		}
	}
	if p.call != nil {
		userUA = p.call.userAgent(userUA)
	}
	req.Header.Set("User-Agent", p.env.userAgent(userUA))

	if p.call != nil {
		resp, err := p.call.exchange(ctx, p, h, req, tlsCfg)
		h.resp = resp
		return h, p.wrapErr(h, err)
	}
	if p.params.HTTPVersion == "3" {
		if fetchH3 == nil {
			// Check already refused it (no http3 capability); this is a fallback.
			return nil, core.Failf(proto.StatusFailed, proto.CodeUnsupported, "HTTP/3 is not built into this agent")
		}
		resp, err := fetchH3(ctx, p.env, h, req, tlsCfg)
		h.resp = resp
		return h, p.wrapErr(h, err)
	}

	task := ctx
	var dials atomic.Int32 // one for each attempt: there are no keep-alives
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			if dials.Add(1) > core.MaxAttempts {
				return nil, core.Refused()
			}
			return p.dial(ctx, task, h)
		},
		TLSClientConfig:        tlsCfg,
		Protocols:              Protocols(p.params.HTTPVersion, u.Scheme),
		HTTP2:                  http2Config(method),
		DisableKeepAlives:      true,
		DisableCompression:     true,
		MaxResponseHeaderBytes: MaxHeaderBytes,
		Proxy:                  nil, // never use proxy environment variables
	}
	defer tr.CloseIdleConnections()
	resp, err := tr.RoundTrip(req.WithContext(httptrace.WithClientTrace(ctx, h.trace())))
	if err == nil {
		h.m.set(&h.m.firstByte) // fallback if the trace hook did not fire
		if resp.TLS != nil {
			h.setTLS(*resp.TLS, nil)
		}
	}
	h.resp = resp
	return h, p.wrapErr(h, err)
}

// dial opens the TCP connection of h, to the one address the guard has checked,
// and marks the phases. The connection ends with task, the task's context; ctx
// is the dial's own.
func (p *prober) dial(ctx, task context.Context, h *hop) (net.Conn, error) {
	h.m.enter(core.PhaseConnect)
	h.m.set(&h.m.connStart)
	inTime, stop := context.WithTimeout(ctx, p.waits.Connect)
	defer stop()
	c, err := netguard.Dialer(p.env.Guard).DialContext(inTime, "tcp", netip.AddrPortFrom(h.ip, uint16(h.port)).String())
	h.m.set(&h.m.connDone)
	if err != nil {
		if core.Expired(inTime) && !core.Expired(ctx) {
			return nil, core.TimedOut(proto.ReasonConnectTimeout, "no connection", p.waits.Connect)
		}
		return nil, err
	}
	h.m.connected(c)
	if afterConnect != nil {
		afterConnect(c)
	}
	// The connect phase lasts until the first bytes are written: the
	// ClientHello (the transport starts the handshake next) or the
	// request (core.OnFirstWrite).
	c = core.EndWith(task, c)
	if h.url.Scheme != "https" {
		return core.OnFirstWrite(c, func() { h.m.advance(core.PhaseConnect, core.PhaseHTTP) }), nil
	}
	// The handshake has its time from the ClientHello on, and the server less of it for
	// its first byte. One goroutine writes the one and reads the other.
	var hello time.Time
	c = core.OnFirstRead(c, func() {
		if !hello.IsZero() {
			h.pace.Wait(p.waits.Handshake-time.Since(hello), core.TimedOut(proto.ReasonTLSTimeout, "TLS handshake not finished", p.waits.Handshake))
		}
	})
	return core.OnFirstWrite(c, func() {
		h.m.advance(core.PhaseConnect, core.PhaseTLS)
		hello = time.Now()
		h.pace.Wait(p.waits.Answer, core.TimedOut(proto.ReasonTLSTimeout, "no answer to the ClientHello", p.waits.Answer))
	}), nil
}

// over ends what is left of the exchange, once its body has been closed.
func (h *hop) over() {
	h.pace.Done()
	h.end(nil)
}

// trace marks the phases the transport reports.
func (h *hop) trace() *httptrace.ClientTrace {
	return &httptrace.ClientTrace{
		TLSHandshakeStart: func() {
			h.m.set(&h.m.tlsStart) // the TLS phase starts with the ClientHello written (dial)
		},
		TLSHandshakeDone: func(_ tls.ConnectionState, err error) {
			h.pace.Done()
			h.m.set(&h.m.tlsDone)
			if err == nil {
				h.m.enter(core.PhaseHTTP)
			}
		},
		GotFirstResponseByte: func() { h.m.set(&h.m.firstByte) },
	}
}

// wrapErr turns the error of one exchange into the task's error, marked with
// the phase the exchange was in when it failed (core.InPhase): a reset in the
// TLS handshake and one after the request was sent are different failures.
func (p *prober) wrapErr(h *hop, err error) error {
	if err == nil {
		return nil
	}
	h.tlsMu.Lock()
	verr, noH2 := h.verifyEr, h.noH2
	h.tlsMu.Unlock()
	switch {
	case verr != nil:
		return core.Fail(proto.StatusFailed, proto.CodeTLSFailed, verr).Because(proto.ReasonTLSCertInvalid)
	case noH2:
		return core.Fail(proto.StatusFailed, proto.CodeHTTPFailed, errNoH2).WithoutReason()
	}
	if p.params.HTTPVersion == "2" && tlsx.IsNoApplicationProtocol(err) {
		// A strict server refused the h2-only ALPN offer: the same fact as a
		// server that does not negotiate h2, so the same result.
		return core.Fail(proto.StatusFailed, proto.CodeHTTPFailed, fmt.Errorf("%w: %w", errNoH2, err)).WithoutReason()
	}
	if f := h.gaveUp(); f != nil {
		return core.InPhase(h.m.phase(), f)
	}
	if ph := h.m.phase(); ph != core.PhaseConnect {
		return core.InPhase(ph, err)
	}
	// The dial failed, or the peer reset the connection before anything was
	// written: a reset is connect_failed / conn_reset either way.
	return core.InConnect(err)
}

type prober struct {
	env    Env
	params proto.HTTPParams
	waits  core.Waits            // how long a step may take
	call   variant               // nil: the http kind
	last   *hop                  // the exchange that ran last
	known  map[string]netip.Addr // the addresses of the names this test has looked up (nameKey)
}

// nameKey is a host name as names are compared: without case and the final dot.
func nameKey(host string) string { return lowerASCII(strings.TrimSuffix(host, ".")) }

// variant is what another kind of request (Call) does in its own way. It is an
// interface so that builds without such a kind do not link the code of it.
type variant interface {
	// exchange sends req, the request of h, and returns the response.
	exchange(ctx context.Context, p *prober, h *hop, req *http.Request, tlsCfg *tls.Config) (*http.Response, error)
	// userAgent is what follows the agent's own User-Agent, given what the
	// headers of the task say.
	userAgent(given string) string
	// travels reports whether a header goes along to another origin.
	travels(name string) bool
	// follows reports whether a redirect is to be followed, target where to.
	follows(cur *url.URL, location string) bool
	target(cur *url.URL, location string) (*url.URL, error)
	// keep takes the last response's body and returns it.
	keep(body io.ReadCloser) io.ReadCloser
}

func isRedirect(code int) bool {
	switch code {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther,
		http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		return true
	}
	return false
}

// lowerASCII folds A-Z to a-z and nothing else: two host names are the same
// host only if they match byte for byte apart from ASCII case, not under the
// Unicode folding of strings.EqualFold (U+017F "ſ" folds to "s").
func lowerASCII(s string) string { return string(asciiLower([]byte(s))) }

// credentialsFollow reports whether the task's Cookie and Authorization may
// go from the hop at from to the redirect target to. It holds only for the
// same host (ASCII case aside) on the same port, and not for a step from
// https down to http: curl's rule since CVE-2022-27776, which also covers
// another port of the same host. The port is the effective one, so http://h/
// to https://h/ (80 to 443) does not carry them either, while an upgrade to
// https on an explicit, unchanged port does.
func credentialsFollow(from, to *url.URL) bool {
	if lowerASCII(from.Hostname()) != lowerASCII(to.Hostname()) {
		return false
	}
	if from.Scheme == "https" && to.Scheme != "https" {
		return false
	}
	fp, err1 := portOf(from)
	tp, err2 := portOf(to)
	return err1 == nil && err2 == nil && fp == tp
}

// asciiName turns a host name of u in other letters into its ASCII form, the
// one that is looked up, asked for and in the certificate; an ASCII one stays as
// it is. False: it has none.
func asciiName(u *url.URL) bool {
	host := u.Hostname()
	if !strings.ContainsFunc(host, func(r rune) bool { return r >= 0x80 }) {
		return true
	}
	if host = asciiHost(host); host == "" {
		return false
	}
	setHost(u, host)
	return true
}

// Run executes KindHTTP. Every hop goes through the guard, and resolves its host
// unless an earlier one has; up to MaxRedirects redirects are followed, and a redirect
// beyond the limit is reported as the final response. One whose query names
// another method is not followed and fails the task. On failure after the
// first connection attempt a partial result (hops so far, remote IP, timing,
// TLS chain) is returned with the error. Timing is the last hop's; earlier
// hops carry their own in Hops.
func Run(ctx context.Context, env Env, p proto.HTTPParams) (*proto.HTTPResult, error) {
	return (&prober{env: env, params: p}).run(ctx)
}

func (pr *prober) run(ctx context.Context) (*proto.HTTPResult, error) {
	p := pr.params
	if pr.waits == (core.Waits{}) { // tests set shorter ones
		pr.waits = core.WaitsOf(ctx)
	}
	cur, err := url.Parse(p.URL)
	if err != nil {
		return nil, core.Fail(proto.StatusFailed, proto.CodeInvalidParams, err)
	}
	var pinned netip.Addr
	if p.ResolveIP != "" {
		if pinned, err = netip.ParseAddr(p.ResolveIP); err != nil {
			return nil, core.Fail(proto.StatusFailed, proto.CodeInvalidParams, err)
		}
	}
	origHost := lowerASCII(cur.Hostname())
	res := &proto.HTTPResult{}
	method := p.Method
	// The task's Cookie and Authorization follow a redirect only while
	// credentialsFollow holds from hop to hop. Once dropped they stay dropped:
	// a later hop back to the first host does not get them again.
	dropCredentials := false
	prev := cur
	for n := 0; ; n++ {
		if n > 0 && !dropCredentials && (!credentialsFollow(prev, cur) || pr.call != nil && prev.Scheme != cur.Scheme) {
			dropCredentials = true
		}
		// resolve_ip belongs to the name the task asked for.
		pin := netip.Addr{}
		if lowerASCII(cur.Hostname()) == origHost {
			pin = pinned
		}
		h, err := pr.do(ctx, method, cur, pin, dropCredentials)
		pr.last = h
		if err != nil {
			blocked := netguard.IsBlocked(err)
			if blocked {
				// Refused by the target check on any hop, before the dial or at
				// the dialer's re-check: the task fails, it is not rejected.
				err = core.Fail(proto.StatusFailed, proto.CodeBlockedByPolicy, err)
			}
			if h == nil && n == 0 {
				return nil, err
			}
			res.URL = cur.String()
			if h != nil {
				if !blocked {
					// An address the dialer's re-check refused is on the node's
					// side of the network as far as the guard knows (its subnets
					// and gateways change while a task runs): never reported.
					res.RemoteIP = h.ip.String()
				}
				h.m.settle(h.look)
				res.Timing = h.m.timing()
				res.TLS = h.tlsResult()
			}
			return res, err
		}
		resp := h.resp
		loc := resp.Header.Get("Location")
		if isRedirect(resp.StatusCode) && loc != "" && n < p.MaxRedirects && (pr.call == nil || pr.call.follows(cur, loc)) {
			resp.Body.Close()
			h.over()
			h.m.set(&h.m.bodyEnd)
			h.m.settle(h.look)
			res.Hops = append(res.Hops, proto.HTTPHop{URL: cur.String(), Status: resp.StatusCode, RemoteIP: h.ip.String(), Timing: h.m.timing()})
			if len(loc) > maxURLBytes {
				// The Location is the server's text and may fill the 64 KB header
				// block; it is neither parsed nor echoed.
				res.URL = cur.String()
				return res, core.Failf(proto.StatusFailed, proto.CodeHTTPFailed, "redirect location of %d bytes exceeds %d", len(loc), maxURLBytes)
			}
			next, err := cur.Parse(loc)
			if pr.call != nil {
				if next, err = pr.call.target(cur, loc); err != nil {
					res.URL = cur.String() // loc is the server's text, whatever it is
					return res, core.Fail(proto.StatusFailed, proto.CodeHTTPFailed, err)
				}
			} else if err != nil || (next.Scheme != "http" && next.Scheme != "https") || next.User != nil || next.Hostname() == "" || !asciiName(next) {
				// loc is the server's text and is not repeated: it may hold a
				// user name and a password, or name a host of its own network.
				res.URL = cur.String()
				return res, core.Fail(proto.StatusFailed, proto.CodeHTTPFailed, errNoTarget)
			}
			if proto.QueryNamesMethod(next.RawQuery) {
				res.URL = cur.String()
				return res, core.Fail(proto.StatusFailed, proto.CodeHTTPFailed, errRedirectMethod)
			}
			next.Fragment = ""
			if size := len(next.String()); size > maxURLBytes {
				res.URL = cur.String()
				return res, core.Failf(proto.StatusFailed, proto.CodeHTTPFailed, "redirect location of %d bytes exceeds %d", size, maxURLBytes)
			}
			if resp.StatusCode == http.StatusSeeOther && method != http.MethodHead {
				method = http.MethodGet
			}
			prev, cur = cur, next // credentialsFollow compares hop with hop
			continue
		}
		if pr.call != nil {
			resp.Body = pr.call.keep(resp.Body)
		}
		return pr.finish(res, h, cur, method)
	}
}

// finish reads the final body (at most proto.MaxBodyBytes) and fills res.
// The body ends when it is fully read or when the cap is reached, whichever
// comes first; finding out whether it goes on after that is not part of the
// download. TotalMs is the last hop only; earlier hops have their own timing in
// Hops.
func (pr *prober) finish(res *proto.HTTPResult, h *hop, u *url.URL, method string) (*proto.HTTPResult, error) {
	resp := h.resp
	defer h.over()
	defer resp.Body.Close()
	res.URL = u.String()
	res.Status = resp.StatusCode
	res.Proto = resp.Proto
	res.RemoteIP = h.ip.String()
	res.Headers = map[string][]string(resp.Header)
	var b bodyStats
	var err error
	if method != http.MethodHead {
		body := pacedBody{r: resp.Body, pace: h.pace, wait: pr.waits.Body,
			late: core.TimedOut(proto.ReasonHTTPTimeout, "no more of the body", pr.waits.Body)}
		b, err = readBody(body, pr.params.Keywords, func() bool {
			h.m.set(&h.m.bodyEnd)
			return body.goesOn()
		})
	}
	h.m.set(&h.m.bodyEnd) // no-op when the cap already set it
	h.m.settle(h.look)
	res.Timing = h.m.timing()
	res.TLS = h.tlsResult()
	res.BodyBytes = b.n
	res.Truncated = b.truncated
	if b.n > 0 {
		dl := math.Max(res.Timing.DownloadMs, 1) / 1000
		res.SpeedBps = math.Round(float64(b.n) / dl)
	}
	if method != http.MethodHead {
		res.BodySHA256 = hex.EncodeToString(b.sha.Sum(nil))
		res.Title = b.title()
		res.MatchedKeywords = b.matched
	}
	if err != nil {
		if f := h.gaveUp(); f != nil {
			return res, core.InPhase(core.PhaseHTTP, f)
		}
		return res, core.Fail(proto.StatusFailed, proto.CodeHTTPFailed, core.InPhase(core.PhaseHTTP, fmt.Errorf("read body: %w", err)))
	}
	return res, nil
}

// pacedBody is a body whose next bytes are waited for only so long.
type pacedBody struct {
	r    io.Reader
	pace *core.Pace
	wait time.Duration
	late *core.Failure
}

func (b pacedBody) Read(p []byte) (int, error) {
	b.pace.Wait(b.wait, b.late)
	defer b.pace.Done()
	return b.r.Read(p)
}

// lastLook is how long the probe waits, when it has read as much of a body as it
// reads, for the end of the body or for more of it.
const lastLook = 250 * time.Millisecond

// goesOn reports whether there is more of a body than the probe has read. One that does
// not end within a moment, a stream say, has not been read to its end.
func (b pacedBody) goesOn() bool {
	b.pace.Wait(lastLook, b.late)
	defer b.pace.Done()
	var one [1]byte
	_, err := io.ReadFull(b.r, one[:])
	return err != io.EOF
}

// bodyStats is computed while streaming the body; memory stays bounded by
// titleScanBytes plus the read buffer whatever the body size.
type bodyStats struct {
	n         int64
	truncated bool
	sha       hash.Hash
	head      []byte
	matched   []string
}

// readBody streams the body. atCap is called once when MaxBodyBytes have
// been read, and says whether the body goes on.
func readBody(r io.Reader, keywords []string, atCap func() bool) (bodyStats, error) {
	b := bodyStats{sha: sha256.New()}
	km := newKeywordMatcher(keywords)
	buf := make([]byte, 32<<10)
	for {
		left := int64(proto.MaxBodyBytes) - b.n
		if left == 0 {
			b.truncated = atCap()
			break
		}
		k, err := r.Read(buf[:min(int64(len(buf)), left)])
		if k > 0 {
			chunk := buf[:k]
			b.n += int64(k)
			b.sha.Write(chunk)
			if room := titleScanBytes - len(b.head); room > 0 {
				b.head = append(b.head, chunk[:min(room, k)]...)
			}
			km.feed(chunk)
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			b.matched = km.result()
			return b, err
		}
	}
	b.matched = km.result()
	return b, nil
}
