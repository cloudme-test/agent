package encdnsprobe

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/miekg/dns"

	"go.cloud.me/test-agent/netguard"
	"go.cloud.me/test-agent/probe/core"
	"go.cloud.me/test-agent/probe/httpprobe"
	"go.cloud.me/test-agent/proto"
)

const (
	// maxBody bounds the response body read: a DNS message is at most
	// 65535 bytes.
	maxBody        = 64 << 10
	maxContentType = 128
	// streamWindow and connWindow are the receive windows of HTTP/2 and
	// HTTP/3: twice an answer per stream, two streams' worth per connection.
	streamWindow     = 128 << 10
	connWindow       = 256 << 10
	mimeDNSMessage   = "application/dns-message"
	mimeDNSJSON      = "application/dns-json"
	mimeJSON         = "application/json"
	defaultHTTPSPort = 443
	queryParamDNS    = "dns"
	queryParamName   = "name"
	queryParamType   = "type"
	queryParamDO     = "do"
	queryParamCD     = "cd"
)

// newH3 is set by doh_h3.go in builds with the http3 tag: an HTTP/3
// round tripper that sends to ap only, and the function that closes it.
var newH3 func(env Env, s *session, ap netip.AddrPort, cfg *tls.Config) (http.RoundTripper, func())

// DoH runs KindDoH: p.Count queries to the resolver's URL over one HTTP
// transport with keep-alives, so that the later queries reuse the first
// connection when the server keeps it open (Reused; when it closed it, the
// transport opens a new one and Reused is false). Redirects are never
// followed: a 3xx, like any status other than 200, fails doh_status. A 200
// whose Content-Type is not a DNS answer fails doh_not_dns, a body that does
// not parse dns_malformed. Those failures of a later query end the queries
// (-1); the task stays ok when the first query was answered. A later query
// ends at laterDeadline, a little before the task's deadline, so that running
// out of time also leaves it -1 and the task ok. A first query that failed
// before a connection was ready (connect, TLS) is not listed: none was sent.
func DoH(ctx context.Context, env Env, p proto.DoHParams) (*proto.EncDNSResult, error) {
	u, err := url.Parse(p.URL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" {
		// The URL is not echoed: it may carry a token.
		return nil, core.Failf(proto.StatusFailed, proto.CodeInvalidParams, "unusable DoH URL")
	}
	port := defaultHTTPSPort
	if ps := u.Port(); ps != "" {
		if port, err = strconv.Atoi(ps); err != nil || port < 1 || port > 65535 {
			return nil, core.Failf(proto.StatusFailed, proto.CodeInvalidParams, "DoH URL port outside 1-65535")
		}
	}
	if p.HTTPVersion == "3" && newH3 == nil {
		// Check already refused it (no http3 capability); this is a fallback.
		return nil, core.Failf(proto.StatusFailed, proto.CodeUnsupported, "HTTP/3 is not built into this agent")
	}
	query, wire, err := newQuery(p.EncQuery, 0)
	if err != nil {
		return nil, err
	}
	newRequest, err := dohRequest(env, p, u, wire, query.Question[0].Name)
	if err != nil {
		return nil, err
	}
	host := u.Hostname()
	s := &session{start: time.Now(), h2only: p.HTTPVersion == "2"}
	res := newResult(host, port)
	ip, boot, err := resolve(ctx, env, host, p.ResolveIP)
	if err != nil {
		if boot.failed(res, err) {
			return bootstrapFailed(res, s.start, boot), err
		}
		return nil, err
	}
	s.boot = boot
	dnsDone := s.start
	if boot != nil {
		dnsDone = time.Now()
	}
	res.Server.IP = ip.String()
	if !isIP(host) {
		res.Server.SNI = host
	}
	var alpn []string
	if p.HTTPVersion == "1.1" {
		alpn = []string{"http/1.1"} // as the HTTP probe (curl --http1.1); the transport fills it in otherwise
	}
	cfg := s.tlsConfig(res.Server.SNI, host, env.RootCAs, alpn)
	rt, closeRT := s.transport(ctx, env, p.HTTPVersion, netip.AddrPortFrom(ip, uint16(port)), cfg)
	defer closeRT()
	var first time.Time
	soft := laterDeadline(ctx, s.start)
	for i := 0; i < p.Count; i++ {
		if i > 0 && !timeLeft(soft) {
			break // too close to the task's deadline for another query
		}
		t0 := time.Now()
		reused, hr, ans, err := s.query(ctx, rt, newRequest, i, soft, p.Method == "json", query)
		t1 := time.Now()
		if i == 0 {
			t0, res.HTTP = s.get(&s.connStart), hr
			boot.connected(ctx, res, s.verified(), err)
		}
		if netguard.IsBlocked(err) {
			res.Server.IP = "" // see httpprobe.Run: the node's side of the network
		}
		if err != nil {
			if s.isReady() {
				res.Queries = append(res.Queries, proto.EncDNSQuery{Ms: core.Lost, Reused: reused})
			}
			if i == 0 {
				s.fill(res, dnsDone, time.Time{}, t1)
				return res, err
			}
			break
		}
		res.Queries = append(res.Queries, proto.EncDNSQuery{Ms: span(t0, t1), Reused: reused, Rcode: ans.Rcode})
		if i == 0 {
			first, res.DNS = t1, ans
		}
	}
	s.fill(res, dnsDone, first, time.Now())
	return res, nil
}

// dohRequest returns a function that makes the request of one query: POST
// with the message as the body, GET with ?dns= (base64url without padding of
// the ID-0 message), or the JSON API's GET ?name=&type=&do=1&cd=1. The URL's
// other query parameters stay as they are; one the probe sets is replaced.
func dohRequest(env Env, p proto.DoHParams, u *url.URL, wire []byte, qname string) (func(context.Context) *http.Request, error) {
	target := *u
	method, accept := http.MethodGet, mimeDNSMessage
	var body []byte
	switch p.Method {
	case "post":
		method, body = http.MethodPost, wire
	case "get":
		target.RawQuery = withParams(u.RawQuery, []string{queryParamDNS},
			queryParamDNS, base64.RawURLEncoding.EncodeToString(wire))
	case "json":
		accept = mimeDNSJSON
		kv := []string{queryParamName, strings.TrimSuffix(qname, "."), queryParamType, p.Type}
		if p.DO {
			kv = append(kv, queryParamDO, "1")
		}
		if p.CD {
			kv = append(kv, queryParamCD, "1")
		}
		target.RawQuery = withParams(u.RawQuery, []string{queryParamName, queryParamType, queryParamDO, queryParamCD}, kv...)
	default:
		return nil, core.Failf(proto.StatusFailed, proto.CodeInvalidParams, "method %q", p.Method)
	}
	ref := target.String()
	ua := httpprobe.UserAgent(env.UserAgent)
	return func(ctx context.Context) *http.Request {
		var rd io.Reader
		if body != nil {
			rd = bytes.NewReader(body)
		}
		// The URL was parsed already and the method is valid: no error.
		req, _ := http.NewRequestWithContext(ctx, method, ref, rd)
		req.Header.Set("User-Agent", ua)
		req.Header.Set("Accept", accept)
		if body != nil {
			req.Header.Set("Content-Type", mimeDNSMessage)
		}
		return req
	}, nil
}

// withParams returns the query string raw without the parameters named in
// drop, followed by the pairs kv (name, value, ...). The other parameters
// keep their order and their encoding.
func withParams(raw string, drop []string, kv ...string) string {
	var parts []string
	for _, part := range strings.Split(raw, "&") {
		k, _, _ := strings.Cut(part, "=")
		if uk, err := url.QueryUnescape(k); part == "" || err == nil && slices.Contains(drop, uk) {
			continue
		}
		parts = append(parts, part)
	}
	for i := 0; i+1 < len(kv); i += 2 {
		parts = append(parts, url.QueryEscape(kv[i])+"="+url.QueryEscape(kv[i+1]))
	}
	return strings.Join(parts, "&")
}

// transport returns the round tripper of the task: HTTP/3 (newH3), or the
// standard transport for auto, 1.1 and 2, dialing ap only (the guard checks
// it again in the dialer) with keep-alives on, no proxy, no compression and
// the HTTP probe's header limit. It marks the first connection's phases.
// HTTP/2 receive buffers are small (streamWindow, connWindow): an answer is
// at most maxBody, and the defaults let a server push megabytes into a
// router's memory before the body is read. Its connections end with task, the
// task's context.
func (s *session) transport(task context.Context, env Env, version string, ap netip.AddrPort, cfg *tls.Config) (http.RoundTripper, func()) {
	if version == "3" {
		return newH3(env, s, ap, cfg)
	}
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			if s.attempts.Load() >= core.MaxAttempts {
				return nil, core.Refused()
			}
			s.enter(core.PhaseConnect)
			s.mark(&s.connStart)
			c, err := netguard.Dialer(env.Guard).DialContext(ctx, "tcp", ap.String())
			s.mark(&s.connDone)
			if err != nil {
				return nil, err
			}
			if afterConnect != nil {
				afterConnect(c)
			}
			// The transport starts the handshake next; the TLS phase starts with
			// the ClientHello written (core.OnFirstWrite).
			return core.OnFirstWrite(s.opened(task, c), func() { s.advance(core.PhaseConnect, core.PhaseTLS) }), nil
		},
		TLSClientConfig:        cfg,
		Protocols:              httpprobe.Protocols(version, "https"),
		HTTP2:                  &http.HTTP2Config{MaxReceiveBufferPerStream: streamWindow, MaxReceiveBufferPerConnection: connWindow},
		MaxConnsPerHost:        1, // the queries go one after the other, on one connection at a time
		DisableCompression:     true,
		MaxResponseHeaderBytes: httpprobe.MaxHeaderBytes,
		Proxy:                  nil, // never use proxy environment variables
	}
	return tr, tr.CloseIdleConnections
}

// query runs the i-th query: the first under the task's context, a later one
// under a child context that ends at soft (laterDeadline) when it is set.
func (s *session) query(ctx context.Context, rt http.RoundTripper, newRequest func(context.Context) *http.Request,
	i int, soft time.Time, isJSON bool, query *dns.Msg) (bool, *proto.EncDNSHTTP, *proto.EncDNSAnswer, error) {
	if i > 0 && !soft.IsZero() {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, soft)
		defer cancel()
	}
	return s.exchange(ctx, rt, newRequest(ctx), isJSON, query)
}

// exchange sends one query and reads its answer (at most maxBody bytes). It
// reports whether the connection was reused, the HTTP part (nil when no
// response came) and the answer. Errors are the task's (session.failure).
// The transport handing over a connection (GotConn: its handshakes done)
// marks the session ready.
func (s *session) exchange(ctx context.Context, rt http.RoundTripper, req *http.Request, isJSON bool, query *dns.Msg) (bool, *proto.EncDNSHTTP, *proto.EncDNSAnswer, error) {
	var reused atomic.Bool
	dials := s.dials.Load()
	s.attempts.Store(0)
	attempt, giveUp := context.WithCancelCause(ctx)
	defer giveUp(nil)
	trace := &httptrace.ClientTrace{
		// Called for every attempt, before anything of it is written.
		GotConn: func(ci httptrace.GotConnInfo) {
			if s.attempts.Add(1) > core.MaxAttempts {
				giveUp(core.Refused()) // on the same connection, which nothing dials
			}
			reused.Store(ci.Reused && s.dials.Load() == dials) // a connection opened for this query is not reused
			s.setReady()
		},
		TLSHandshakeStart: func() {
			s.mark(&s.tlsStart) // the TLS phase starts with the ClientHello written (transport)
		},
		TLSHandshakeDone: func(_ tls.ConnectionState, err error) {
			s.mark(&s.tlsDone)
			if err == nil {
				s.enter(core.PhaseHTTP)
			}
		},
	}
	resp, err := rt.RoundTrip(req.WithContext(httptrace.WithClientTrace(attempt, trace)))
	if err != nil {
		if cause := context.Cause(attempt); cause != nil && ctx.Err() == nil {
			err = cause
		}
		return reused.Load(), nil, nil, s.failure(err)
	}
	defer resp.Body.Close()
	defer s.endWith(ctx)()
	s.enter(core.PhaseHTTP)
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	big := len(body) > maxBody
	body = body[:min(len(body), maxBody)]
	ct := resp.Header.Get("Content-Type")
	hr := &proto.EncDNSHTTP{
		Status:      resp.StatusCode,
		Proto:       resp.Proto,
		ContentType: strings.ToValidUTF8(ct[:min(len(ct), maxContentType)], ""),
		AltSvcH3:    offersH3(resp.Header.Values("Alt-Svc")),
		BodyBytes:   int64(len(body)),
	}
	switch mt := mediaType(ct); {
	case err != nil:
		return reused.Load(), hr, nil, core.Fail(proto.StatusFailed, proto.CodeHTTPFailed,
			core.InPhase(core.PhaseHTTP, fmt.Errorf("read body: %w", err)))
	case resp.StatusCode != http.StatusOK:
		return reused.Load(), hr, nil, core.Failf(proto.StatusFailed, proto.CodeHTTPFailed,
			"HTTP status %d", resp.StatusCode).Because(proto.ReasonDoHStatus)
	case !isJSON && mt != mimeDNSMessage, isJSON && mt != mimeDNSJSON && mt != mimeJSON:
		return reused.Load(), hr, nil, core.Failf(proto.StatusFailed, proto.CodeHTTPFailed,
			"Content-Type is not a DNS answer").Because(proto.ReasonDoHNotDNS)
	case big:
		return reused.Load(), hr, nil, malformed("answer larger than %d bytes", maxBody)
	}
	var ans *proto.EncDNSAnswer
	if isJSON {
		ans, err = answerJSON(body)
	} else {
		ans, err = answer(body, query, false)
	}
	return reused.Load(), hr, ans, err
}

// mediaType is the media type of a Content-Type value, lowercase, without
// its parameters.
func mediaType(ct string) string {
	mt, _, _ := strings.Cut(ct, ";")
	return strings.ToLower(strings.TrimSpace(mt))
}

// offersH3 reports whether one of the Alt-Svc header values offers HTTP/3
// (protocol ID "h3", RFC 7838 / RFC 9114).
func offersH3(values []string) bool {
	for _, v := range values {
		for _, alt := range strings.Split(v, ",") {
			if id, _, ok := strings.Cut(strings.TrimSpace(alt), "="); ok && id == "h3" {
				return true
			}
		}
	}
	return false
}
