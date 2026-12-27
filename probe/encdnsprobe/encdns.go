// Package encdnsprobe implements the encrypted DNS probes: DNS over TLS
// (KindDoT, RFC 7858), DNS over HTTPS (KindDoH, RFC 8484, and the JSON API
// some resolvers offer) and, in builds with the http3 tag, DNS over QUIC
// (KindDoQ, RFC 9250; doq.go). The target is the resolver; the agent sends
// EncQuery.Count queries for one question on one connection and reports the
// phases, every query's time, the TLS session and the first answer.
//
// The resolver's address is resolved once and checked by the guard, and only
// that address is dialed (the dialer checks it again), like every probe. The
// certificate is verified by the probe itself after the handshake, so its
// details are reported also when it does not verify; then no query is sent
// (an interception is a finding, its certificate the evidence).
//
// From agents 1.3.0 the result also says how the node's own resolver answered
// for the resolver's host name (EncDNSResult.BootstrapClass, bootstrap.go), so
// that the center can tell a poisoned name from a blocked address; a task
// whose lookup failed or was refused then carries a result too.
package encdnsprobe

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"go.cloud.me/test-agent/nameservers"
	"go.cloud.me/test-agent/netguard"
	"go.cloud.me/test-agent/probe/core"
	"go.cloud.me/test-agent/probe/tlsx"
	"go.cloud.me/test-agent/proto"
)

// Env is what the encrypted DNS probes need from the executor.
type Env struct {
	Guard    netguard.Checker
	Resolver netguard.Resolver
	Family   netguard.Family
	// UserAgent is proto.NodeConfig.UserAgent; DoH sends it as the HTTP
	// probe does (httpprobe.UserAgent).
	UserAgent string
	// RootCAs verifies server certificates; nil means the system roots.
	RootCAs *x509.CertPool
}

// resolve returns the address to connect to and the bootstrap, the lookup of
// a name (nil for pin, resolve_ip, and an IP-literal host, taken as they
// are; Timing.DNSMs counts only a lookup). A name goes through
// netguard.Resolve. Every address passes the guard.
func resolve(ctx context.Context, env Env, host, pin string) (netip.Addr, *bootstrap, error) {
	if pin != "" {
		a, err := netip.ParseAddr(pin)
		if err != nil {
			return netip.Addr{}, nil, core.Failf(proto.StatusFailed, proto.CodeInvalidParams, "resolve_ip is not an IP address")
		}
		return a, nil, env.Guard.Check(a)
	}
	if isIP(host) {
		a, err := netguard.Resolve(ctx, env.Guard, env.Resolver, host, env.Family)
		return a, nil, core.InPhase(core.PhaseDNS, err)
	}
	b := &bootstrap{r: env.Resolver, guard: env.Guard}
	ctx, b.look = nameservers.Watch(ctx)
	a, err := netguard.Resolve(ctx, env.Guard, b, host, env.Family)
	return a, b, core.InPhase(core.PhaseDNS, err)
}

// isIP reports whether host is an IP literal.
func isIP(host string) bool {
	_, err := netip.ParseAddr(host)
	return err == nil
}

// session records the phases of the task's first connection, the phase it is
// in (what a failure is marked with, core.InPhase) and its TLS session. The
// HTTP transport runs its callbacks on other goroutines, hence the mutex.
type session struct {
	mu                                            sync.Mutex
	start, connStart, connDone, tlsStart, tlsDone time.Time
	stage                                         core.Phase
	tls                                           *proto.EncDNSTLS
	boot                                          *bootstrap // the lookup of the resolver's name; nil: there was none
	verifyErr                                     error
	// h2only is DoH with http_version 2: a session that did not negotiate h2
	// is refused (the transport would carry on over HTTP/1.1), noH2 records
	// that this happened.
	h2only, noH2 bool
	// ready records that the HTTP transport handed a connection over, its
	// handshakes done (DoH): before that no query was sent, and a first
	// query that failed earlier is not listed (as DoT, which sends nothing
	// before its handshake).
	ready bool
	// dials counts the connections the HTTP/3 transport began to open (DoH).
	// Its own word on reuse is taken after it started the dial, so a handshake
	// that is quick, or a goroutine that is late, makes a new connection look
	// like a reused one (exchange).
	dials atomic.Int32
	// conn is the connection the HTTP transport opened last (DoH over TCP).
	conn net.Conn
	// attempts counts how often the transport has made the request of the
	// exchange in progress (core.MaxAttempts).
	attempts atomic.Int32
}

// opened ties a connection of the HTTP transport to the task (core.EndWith) and
// records it for endWith.
func (s *session) opened(task context.Context, c net.Conn) net.Conn {
	c = core.EndWith(task, c)
	s.mu.Lock()
	s.conn = c
	s.mu.Unlock()
	return c
}

// endWith closes the connection of the exchange in progress when ctx, the
// exchange's context, ends: that of a later query ends before the task's.
// Over HTTP/3 there is nothing to do, the library ends the stream.
func (s *session) endWith(ctx context.Context) (stop func() bool) {
	s.mu.Lock()
	c := s.conn
	s.mu.Unlock()
	if c == nil {
		return func() bool { return true }
	}
	return closeOnCancel(ctx, c)
}

// setReady records that a connection became ready (session.ready).
func (s *session) setReady() {
	s.mu.Lock()
	s.ready = true
	s.mu.Unlock()
}

// isReady reports whether a connection became ready (session.ready).
func (s *session) isReady() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ready
}

// verified reports whether the first TLS session's certificate verified for
// the resolver's name.
func (s *session) verified() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tls != nil && s.tls.Verified
}

// afterConnect (tests only; nil otherwise) runs once a TCP connection is
// established, before anything is written on it.
var afterConnect func(net.Conn)

func (s *session) enter(p core.Phase) {
	s.mu.Lock()
	s.stage = p
	s.mu.Unlock()
}

// advance moves the session from phase from to phase to, and does nothing
// when it is in another phase by now.
func (s *session) advance(from, to core.Phase) {
	s.mu.Lock()
	if s.stage == from {
		s.stage = to
	}
	s.mu.Unlock()
}

func (s *session) phase() core.Phase {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stage
}

// mark sets *t to now unless it is set: only the first connection counts.
func (s *session) mark(t *time.Time) {
	s.mu.Lock()
	if t.IsZero() {
		*t = time.Now()
	}
	s.mu.Unlock()
}

// get reads a mark set by mark.
func (s *session) get(t *time.Time) time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return *t
}

// tlsConfig returns the client configuration: SNI sni ("" sends none), ALPN
// alpn, and verification against roots and name (a host name, or an IP
// literal checked against the certificate's IP addresses) done in
// VerifyConnection, which records the first session whether it verifies or
// not.
func (s *session) tlsConfig(sni, name string, roots *x509.CertPool, alpn []string) *tls.Config {
	return &tls.Config{
		ServerName:         sni,
		NextProtos:         alpn,
		CurvePreferences:   tlsx.Groups(),
		InsecureSkipVerify: true, // verified below, so that the chain is recorded even when it does not verify
		VerifyConnection: func(cs tls.ConnectionState) error {
			err := tlsx.Verify(cs, name, roots)
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.tls == nil {
				s.tls = &proto.EncDNSTLS{TLSInfo: *tlsx.Info(cs), Verified: err == nil, VerifyError: tlsx.VerifyError(err)}
				s.tls.LeafSPKI = tlsx.LeafSPKI(cs)
				s.verifyErr = err
			}
			if err == nil && s.h2only && cs.NegotiatedProtocol != "h2" {
				s.noH2 = true
				return errNoH2
			}
			return err
		},
	}
}

// failure returns the task's error for err, an error of the first query's
// exchange: a certificate that did not verify is tls_failed /
// tls_cert_invalid whatever the transport made of it, a server without h2
// for http_version 2 http_failed without a reason (as the HTTP probe);
// otherwise err marked with the phase the session was in, and a reset in the
// connect phase (the dial's, or one before the ClientHello was written)
// connect_failed / conn_reset (core.InConnect).
func (s *session) failure(err error) error {
	s.mu.Lock()
	verr, noH2 := s.verifyErr, s.noH2 || (s.h2only && tlsx.IsNoApplicationProtocol(err))
	s.mu.Unlock()
	switch {
	case verr != nil:
		return core.Fail(proto.StatusFailed, proto.CodeTLSFailed, verr).Because(proto.ReasonTLSCertInvalid)
	case noH2:
		return core.Fail(proto.StatusFailed, proto.CodeHTTPFailed, errNoH2).WithoutReason()
	}
	if ph := s.phase(); ph != core.PhaseConnect {
		return core.InPhase(ph, err)
	}
	return core.InConnect(err)
}

// errNoH2 ends a DoH task with http_version "2" whose server does not speak
// HTTP/2 over TLS (or refused the h2-only ALPN offer).
var errNoH2 = errors.New("server does not support HTTP/2")

// span is b - a in milliseconds, 0 when either is unset or b is before a.
func span(a, b time.Time) float64 {
	if a.IsZero() || b.IsZero() || b.Before(a) {
		return 0
	}
	return core.Ms(b.Sub(a))
}

// fill writes the session into res: the phases of the first connection and
// the TLS session. firstAnswer is when the first answer was read (zero when
// it was not); end is the end of the task's last step.
func (s *session) fill(res *proto.EncDNSResult, dnsDone, firstAnswer, end time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ready := s.connDone
	if !s.tlsDone.IsZero() {
		ready = s.tlsDone
	}
	res.Timing = proto.EncDNSTiming{
		DNSMs:        span(s.start, dnsDone),
		ConnectMs:    span(s.connStart, s.connDone),
		TLSMs:        span(s.tlsStart, s.tlsDone),
		FirstQueryMs: span(ready, firstAnswer),
		ColdMs:       span(s.connStart, firstAnswer),
		TotalMs:      span(s.start, end),
	}
	s.boot.settle(&res.Timing)
	res.TLS = s.tls
}

// newResult is the result before anything was measured.
func newResult(host string, port int) *proto.EncDNSResult {
	return &proto.EncDNSResult{Server: proto.EncDNSServer{Host: host, Port: port}, Queries: []proto.EncDNSQuery{}}
}

// laterMargin is at most how long before the task's deadline the queries
// after the first must end (laterDeadline).
const laterMargin = 250 * time.Millisecond

// timeLeft reports whether another query may start before soft (the
// laterDeadline; zero: no deadline). A variable so that tests can stand in for
// a first answer that came after it without racing a real clock.
var timeLeft = func(soft time.Time) bool { return soft.IsZero() || time.Now().Before(soft) }

// laterDeadline is the deadline of the queries after the first: ctx's (the
// task's) less laterMarginOf(start, it); zero without one. A later query that
// ran into the task's own deadline would turn a task whose first query was
// answered into a timeout, its answer lost (the executor reports timeout once
// the context ended, whatever the probe returned). Ended a little earlier, it
// is -1 and the task stays ok; no later query starts after this deadline.
func laterDeadline(ctx context.Context, start time.Time) time.Time {
	dl, ok := ctx.Deadline()
	if !ok {
		return time.Time{}
	}
	return dl.Add(-laterMarginOf(start, dl))
}

// laterMarginOf is how long before the deadline dl of a task that started at
// start its later queries end: min(laterMargin, a tenth of the time from
// start to dl). A variable so that tests of a later query that runs out of
// time can leave a gap a busy CI host cannot miss.
var laterMarginOf = func(start, dl time.Time) time.Duration { return min(laterMargin, dl.Sub(start)/10) }

// closeOnCancel closes c when ctx ends, so that a blocked read or write
// returns; the returned function stops that.
func closeOnCancel(ctx context.Context, c interface{ Close() error }) func() bool {
	return context.AfterFunc(ctx, func() { c.Close() })
}
