// Package tlsprobe implements the TLS inspection (KindTLS): one connection
// with the widest offer the agent has (TLS 1.0 to 1.3, every cipher suite
// crypto/tls implements), whose session, chain, stapled OCSP response and SCTs
// are reported raw for the center to parse; then one handshake per other TLS
// version, offered only that version, to tell which versions the server
// accepts. With STARTTLS (SMTP, IMAP, POP3; official nodes only, routed by the
// center) every connection first upgrades a plain-text session (starttls.go).
//
// The certificate is verified by the probe itself and a chain that does not
// verify is a finding, not a failure: the handshake completes and nothing is
// sent over it (HTTPS: close_notify; STARTTLS: QUIT or LOGOUT). The target's
// address is resolved once and checked by the guard, and only that address is
// dialed (the dialer checks it again), like every probe. A task makes at most
// proto.MaxTLSHandshakes handshakes.
package tlsprobe

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"net"
	"net/netip"
	"strings"
	"time"

	"go.cloud.me/test-agent/nameservers"
	"go.cloud.me/test-agent/netguard"
	"go.cloud.me/test-agent/probe/core"
	"go.cloud.me/test-agent/probe/tlsx"
	"go.cloud.me/test-agent/proto"
)

// Env is what the TLS inspection needs from the executor.
type Env struct {
	Guard    netguard.Checker
	Resolver netguard.Resolver
	Family   netguard.Family
	// RootCAs verifies server certificates; nil means the system roots.
	RootCAs *x509.CertPool
}

// versionIDs maps proto.TLSVersions to crypto/tls versions.
var versionIDs = map[string]uint16{"TLS 1.3": tls.VersionTLS13, "TLS 1.2": tls.VersionTLS12,
	"TLS 1.1": tls.VersionTLS11, "TLS 1.0": tls.VersionTLS10}

// allSuites are the TLS 1.0-1.2 cipher suites crypto/tls implements, the
// insecure ones included: a server that only has an old suite is still
// inspected. crypto/tls orders them by its own preference (secure first).
var allSuites = func() []uint16 {
	var out []uint16
	for _, s := range append(tls.CipherSuites(), tls.InsecureCipherSuites()...) {
		out = append(out, s.ID)
	}
	return out
}()

// httpALPN is offered without STARTTLS, as a browser would.
var httpALPN = []string{"h2", "http/1.1"}

// versionCheckBudget bounds one version check's handshake, so that a network
// that silently drops old versions cannot use up the task's time.
const versionCheckBudget = 5 * time.Second

// Run runs KindTLS. The result carries what was measured also when the task
// fails: the server, the timing and, once the main handshake completed, the
// session (the task is then ok, whatever the version checks gave). It is nil
// only when the task failed before the target's address was known.
func Run(ctx context.Context, env Env, p proto.TLSParams) (*proto.TLSCheckResult, error) {
	start := time.Now()
	res := &proto.TLSCheckResult{Server: proto.TLSCheckServer{Host: p.Host, Port: p.Port}, StartTLS: p.StartTLS,
		Versions: []proto.TLSVersionCheck{}}
	watched, look := nameservers.Watch(ctx)
	ip, err := netguard.Resolve(watched, env.Guard, env.Resolver, p.Host, env.Family)
	if err != nil {
		return nil, core.InPhase(core.PhaseDNS, err)
	}
	if !isIP(p.Host) {
		res.Timing.DNSMs = core.Ms(time.Since(start))
	}
	res.Server.IP = ip.String()
	sni := p.TLSName
	if sni == "" && !isIP(p.Host) {
		sni = p.Host
	}
	res.Server.SNI = sni
	name := sni
	if name == "" {
		name = p.Host // an IP literal: checked against the certificate's IP addresses
	}
	t := target{env: env, ap: netip.AddrPortFrom(ip, uint16(p.Port)), sni: sni, name: name, starttls: p.StartTLS}
	if p.StartTLS == "" {
		t.alpn = httpALPN
	}
	soft := softDeadline(ctx, start)
	main := t.handshake(ctx, 0, 0, soft)
	handshakes := main.attempts
	if main.err != nil && t.alpn != nil && tlsx.IsNoApplicationProtocol(main.err) {
		// A server that has ALPN and speaks neither protocol (mail over
		// implicit TLS, for example): once more without the offer.
		t.alpn = nil
		main = t.handshake(ctx, 0, 0, soft)
		handshakes += main.attempts
	}
	main.timing(&res.Timing)
	if main.err != nil {
		settle(&res.Timing, start, look)
		if netguard.IsBlocked(main.err) {
			res.Server.IP = "" // see httpprobe.Run: the node's side of the network
		}
		return res, main.err
	}
	fillSession(res, main)
	for _, v := range proto.TLSVersions() {
		id := versionIDs[v]
		if id == main.cs.Version {
			res.Versions = append(res.Versions, proto.TLSVersionCheck{Version: v, Support: proto.TLSSupportYes,
				Cipher: tls.CipherSuiteName(main.cs.CipherSuite)})
			continue
		}
		if handshakes >= proto.MaxTLSHandshakes || !timeLeft(soft) {
			res.Versions = append(res.Versions, proto.TLSVersionCheck{Version: v, Support: proto.TLSSupportUnknown})
			continue
		}
		dl := time.Now().Add(versionCheckBudget)
		if !soft.IsZero() && soft.Before(dl) {
			dl = soft
		}
		h := t.handshake(ctx, id, id, dl)
		handshakes += max(h.attempts, 1)
		res.Versions = append(res.Versions, versionCheck(v, h))
		if ctx.Err() != nil {
			break // cancelled or out of time: the executor reports it
		}
	}
	settle(&res.Timing, start, look)
	return res, nil
}

// settle ends the timing of a task: its whole time, and what of it was waiting for the
// node's own name servers.
func settle(t *proto.TLSCheckTiming, start time.Time, look *nameservers.Look) {
	t.TotalMs = core.Ms(time.Since(start))
	look.Settle().Into(&t.DNSMs, &t.TotalMs, &t.DNSWaitMs, &t.DNSClock)
}

// target is the server of one task and what every handshake with it offers.
type target struct {
	env       Env
	ap        netip.AddrPort
	sni, name string
	starttls  string
	alpn      []string
}

// attempt is one connection: its phases, the session or the error.
type attempt struct {
	connect, starttls, tlsDur time.Duration
	cs                        tls.ConnectionState
	verifyErr                 error
	err                       error
	attempts                  int // handshakes this attempt counts (0 when it never got to one)
}

func (a attempt) timing(tm *proto.TLSCheckTiming) {
	tm.ConnectMs, tm.StartTLSMs, tm.TLSMs = core.Ms(a.connect), core.Ms(a.starttls), core.Ms(a.tlsDur)
}

// handshake connects to the target, runs STARTTLS when asked and the TLS
// handshake offering versions min..max (0, 0: TLS 1.0 to 1.3), all within
// deadline dl (zero: ctx's only); connecting for the main handshake alone has
// all of ctx's time, as in every other probe. A server that lets only so many
// connections in drops the packets of the next one: a version check that waited
// for it past dl would take the finished inspection with it. The chain is
// verified, not enforced (attempt.verifyErr). The connection is closed before it
// returns.
func (t target) handshake(ctx context.Context, min, max uint16, dl time.Time) (a attempt) {
	dial := ctx
	if min == 0 {
		min, max = tls.VersionTLS10, tls.VersionTLS13
	} else if !dl.IsZero() {
		var cancel context.CancelFunc
		dial, cancel = context.WithDeadline(ctx, dl)
		defer cancel()
	}
	t0 := time.Now()
	c, err := netguard.Dialer(t.env.Guard).DialContext(dial, "tcp", t.ap.String())
	a.connect = time.Since(t0)
	if err != nil {
		a.err = core.InPhase(core.PhaseConnect, err)
		return a
	}
	defer c.Close()
	defer closeOnCancel(ctx, c)()
	if !dl.IsZero() {
		c.SetDeadline(dl)
	} else if d, ok := ctx.Deadline(); ok {
		c.SetDeadline(d)
	}
	var plain *session
	if t.starttls != "" {
		t1 := time.Now()
		plain, err = startTLS(c, t.starttls)
		a.starttls = time.Since(t1)
		if err != nil {
			a.err = err
			return a
		}
	}
	cfg := &tls.Config{
		ServerName:         t.sni,
		NextProtos:         t.alpn,
		MinVersion:         min,
		MaxVersion:         max,
		CipherSuites:       allSuites,
		CurvePreferences:   tlsx.Groups(),
		InsecureSkipVerify: true, // verified below: the chain is reported also when it does not verify
		VerifyConnection: func(cs tls.ConnectionState) error {
			a.verifyErr = tlsx.Verify(cs, t.name, t.env.RootCAs)
			return nil
		},
	}
	tc := tls.Client(c, cfg)
	t2 := time.Now()
	a.attempts = 1
	err = tc.HandshakeContext(ctx)
	a.tlsDur = time.Since(t2)
	if err != nil {
		a.err = core.InPhase(core.PhaseTLS, err)
		return a
	}
	a.cs = tc.ConnectionState()
	if plain != nil {
		plain.goodbye(tc)
	}
	tc.Close() // close_notify
	return a
}

// fillSession writes the main handshake's session into res.
func fillSession(res *proto.TLSCheckResult, a attempt) {
	cs := a.cs
	ti := tlsx.Info(cs)
	verified := a.verifyErr == nil
	ti.Verified, ti.LeafSPKI = &verified, tlsx.LeafSPKI(cs)
	res.TLS, res.VerifyError = ti, tlsx.VerifyError(a.verifyErr)
	if cs.CurveID != 0 {
		res.Group = cs.CurveID.String()
	}
	total := 0
	for i, c := range cs.PeerCertificates {
		if i == proto.MaxTLSChainCerts || total+len(c.Raw) > proto.MaxTLSChainBytes {
			break
		}
		total += len(c.Raw)
		res.Chain = append(res.Chain, base64.StdEncoding.EncodeToString(c.Raw))
	}
	if n := len(cs.OCSPResponse); n > 0 && n <= proto.MaxTLSOCSPBytes {
		res.OCSP = base64.StdEncoding.EncodeToString(cs.OCSPResponse)
	}
	for _, s := range cs.SignedCertificateTimestamps {
		if len(res.SCTs) == proto.MaxTLSSCTs {
			break
		}
		if len(s) > 0 && len(s) <= proto.MaxTLSSCTBytes {
			res.SCTs = append(res.SCTs, base64.StdEncoding.EncodeToString(s))
		}
	}
}

// versionCheck is the answer of a handshake offered only version v: yes when
// it completed, no when the server answered it (an alert, or a version we
// did not offer), unknown when the connection failed, broke or ran out of
// time, which middleboxes on some networks do to old versions.
func versionCheck(v string, a attempt) proto.TLSVersionCheck {
	vc := proto.TLSVersionCheck{Version: v}
	switch {
	case a.err == nil:
		vc.Support, vc.Cipher = proto.TLSSupportYes, tls.CipherSuiteName(a.cs.CipherSuite)
		return vc
	case refusedVersion(a.err):
		vc.Support = proto.TLSSupportNo
	default:
		vc.Support = proto.TLSSupportUnknown
	}
	// The reason as the task would have it, with a context that has not
	// ended (the check's own deadline is the connection's).
	_, _, vc.Reason = core.Explain(context.Background(), a.err, proto.CodeTLSFailed)
	return vc
}

// refusedVersion reports whether err is the server's answer to the version
// offered: an alert it sent (crypto/tls reports one received over TCP as a
// *net.OpError "remote error"), or a ServerHello with a version that was not
// offered, which crypto/tls refuses itself.
func refusedVersion(err error) bool {
	for e := err; e != nil; e = errors.Unwrap(e) {
		if op, ok := e.(*net.OpError); ok && op.Op == "remote error" {
			return true
		}
	}
	var ae tls.AlertError
	return errors.As(err, &ae) || strings.Contains(err.Error(), "tls: server selected unsupported protocol version")
}

// isIP reports whether host is an IP literal.
func isIP(host string) bool {
	_, err := netip.ParseAddr(strings.Trim(host, "[]"))
	return err == nil
}

// softMargin is at most how long before the task's deadline the probe stops,
// so that what it measured is reported as a failure of its own (a timeout
// of the step in progress) rather than lost to the task's timeout.
const softMargin = 250 * time.Millisecond

// softDeadline is ctx's deadline less softMarginOf(start, it); zero without
// one.
func softDeadline(ctx context.Context, start time.Time) time.Time {
	dl, ok := ctx.Deadline()
	if !ok {
		return time.Time{}
	}
	return dl.Add(-softMarginOf(start, dl))
}

// softMarginOf is min(softMargin, a tenth of the time from start to dl). A
// variable so that tests can leave a gap a busy CI host cannot miss.
var softMarginOf = func(start, dl time.Time) time.Duration { return min(softMargin, dl.Sub(start)/10) }

// timeLeft reports whether another handshake may start before soft (zero:
// no deadline). A variable for tests.
var timeLeft = func(soft time.Time) bool { return soft.IsZero() || time.Now().Before(soft) }

// closeOnCancel closes c when ctx ends, so that a blocked read or write
// returns; the returned function stops that.
func closeOnCancel(ctx context.Context, c interface{ Close() error }) func() bool {
	return context.AfterFunc(ctx, func() { c.Close() })
}
