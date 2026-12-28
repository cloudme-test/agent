// Package core holds what every probe package shares: millisecond conversion,
// RTT statistics, the mapping from errors to result status and code, and
// panic capture for helper goroutines.
package core

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"os"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"go.cloud.me/test-agent/netguard"
	"go.cloud.me/test-agent/proto"
)

// Lost is the RTT of a probe that got no answer (proto: "an RTT of -1 means
// the probe was lost or timed out").
const Lost = -1.0

// Ms converts d to milliseconds with microsecond precision.
func Ms(d time.Duration) float64 {
	return float64(d.Microseconds()) / 1000
}

func round3(x float64) float64 { return math.Round(x*1000) / 1000 }

// Stats summarizes per-probe RTTs in milliseconds, Lost for lost probes.
// Jitter is the mean absolute difference between consecutive received RTTs.
// When nothing was received MinMs, AvgMs, MaxMs and JitterMs are Lost.
// keepRTTs copies rtts into RTTs (PING/TCPing); streams leave RTTs empty
// because every sample was already sent as progress.
func Stats(rtts []float64, keepRTTs bool) proto.RTTStats {
	s := proto.RTTStats{Sent: len(rtts), MinMs: Lost, AvgMs: Lost, MaxMs: Lost, JitterMs: Lost}
	var sum, jsum float64
	var jn int
	prev := Lost
	for _, r := range rtts {
		if r < 0 {
			continue
		}
		s.Received++
		sum += r
		if s.Received == 1 || r < s.MinMs {
			s.MinMs = r
		}
		if r > s.MaxMs {
			s.MaxMs = r
		}
		if prev >= 0 {
			jsum += math.Abs(r - prev)
			jn++
		}
		prev = r
	}
	if s.Sent > 0 {
		s.LossPct = round3(100 * float64(s.Sent-s.Received) / float64(s.Sent))
	}
	if s.Received > 0 {
		s.AvgMs = round3(sum / float64(s.Received))
		s.JitterMs = 0
		if jn > 0 {
			s.JitterMs = round3(jsum / float64(jn))
		}
	}
	if keepRTTs {
		s.RTTs = append([]float64{}, rtts...)
	}
	return s
}

// Failure carries the status and code a task result must report, and the
// reason when the probe knows it better than Explain could tell from Err.
type Failure struct {
	Status proto.Status
	Code   proto.ErrorCode
	Reason proto.FailReason // "": Explain derives it from Err (and the phase marked on it)
	Err    error
	plain  bool // WithoutReason: Explain reports no reason
}

func (f *Failure) Error() string {
	if f.Err == nil {
		return string(f.Code)
	}
	return f.Err.Error()
}

func (f *Failure) Unwrap() error { return f.Err }

// Fail wraps err with a status and code.
func Fail(status proto.Status, code proto.ErrorCode, err error) *Failure {
	return &Failure{Status: status, Code: code, Err: err}
}

// Failf is Fail with a formatted message.
func Failf(status proto.Status, code proto.ErrorCode, format string, args ...any) *Failure {
	return &Failure{Status: status, Code: code, Err: fmt.Errorf(format, args...)}
}

// Because sets the reason f reports and returns f. Only for a Failure made
// just now: package-level Failures are shared.
func (f *Failure) Because(r proto.FailReason) *Failure {
	f.Reason = r
	return f
}

// WithoutReason makes Explain report no reason for f, whatever Err says (an
// error whose network details do not explain the failure). Only for a Failure
// made just now.
func (f *Failure) WithoutReason() *Failure {
	f.Reason, f.plain = "", true
	return f
}

// Phase is the step of a measurement an error happened in. Probes mark it on
// the error (InPhase) where they know it, so that Explain tells a reset during
// the TLS handshake from one after the request was sent instead of guessing
// from the error text.
type Phase uint8

const (
	PhaseUnknown Phase = iota
	PhaseDNS           // resolving the target's name, or the query of a DNS test
	PhaseConnect       // establishing the connection (TCP: until the probe wrote its first bytes, OnFirstWrite; HTTP/3: the QUIC handshake until the server's first datagram)
	PhaseTLS           // the TLS handshake once the ClientHello was written (HTTP/3: the QUIC handshake after the server answered)
	PhaseHTTP          // the HTTP exchange once the connection is ready: request sent, response awaited or read
)

// PhaseError marks the phase Err happened in. Error and Unwrap are Err's, so
// Classify, SafeMessage, errors.Is and errors.As see through it unchanged.
type PhaseError struct {
	Phase Phase
	Err   error
}

func (e *PhaseError) Error() string {
	if e.Err == nil {
		return ""
	}
	return e.Err.Error()
}

func (e *PhaseError) Unwrap() error { return e.Err }

// InPhase marks err as having happened in phase p. nil stays nil, and an
// error that already carries a phase keeps it: the innermost mark is the one
// made closest to the error.
func InPhase(p Phase, err error) error {
	if err == nil || p == PhaseUnknown {
		return err
	}
	var pe *PhaseError
	if errors.As(err, &pe) {
		return err
	}
	return &PhaseError{Phase: p, Err: err}
}

// OnFirstWrite returns c with written called once, after the first Write that
// handed bytes to the connection. A TCP probe stays in the connect phase until
// then and moves on there (to the TLS phase when the bytes are the
// ClientHello): a reset that came before the probe wrote anything did not
// answer anything the probe sent, the server name in a ClientHello least of
// all, so it is a reset of the connection (InConnect), never tls_reset, which
// the center's encrypted DNS verdict reads as SNI filtering.
func OnFirstWrite(c net.Conn, written func()) net.Conn {
	return &firstWriteConn{Conn: c, written: written}
}

// OnFirstRead returns c with answered called once, after the first Read that got bytes
// from the peer.
func OnFirstRead(c net.Conn, answered func()) net.Conn {
	return &firstReadConn{Conn: c, answered: answered}
}

type firstReadConn struct {
	net.Conn
	once     sync.Once
	answered func()
}

func (c *firstReadConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	if n > 0 {
		c.once.Do(c.answered)
	}
	return n, err
}

// MaxAttempts is how often a probe makes one HTTP request at most. A server may
// refuse a request without having looked at it (HTTP/2: GOAWAY, REFUSED_STREAM;
// a connection it has just closed), and the standard transport then makes it
// again, on a new connection where it needs one. One repeat is what a healthy
// server takes.
const MaxAttempts = 2

// Refused is the failure of a request that was refused MaxAttempts times.
func Refused() error {
	return Failf(proto.StatusFailed, proto.CodeHTTPFailed, "the server refused the request").WithoutReason()
}

// EndWith returns c, closed when ctx ends. With the context of its task a
// probe's connection never outlives the task, and whatever waits on it returns,
// also a reader that does not look at a context itself (the body net/http hands
// out for some responses is one). It takes the TCP connection, not a TLS session
// on it, whose closing alert the peer may answer like an ordinary end of the
// data.
func EndWith(ctx context.Context, c net.Conn) net.Conn {
	return &endingConn{Conn: c, stop: context.AfterFunc(ctx, func() { _ = c.Close() })}
}

type endingConn struct {
	net.Conn
	stop func() bool
}

func (c *endingConn) Close() error {
	c.stop()
	return c.Conn.Close()
}

type firstWriteConn struct {
	net.Conn
	once    sync.Once
	written func()
}

func (c *firstWriteConn) Write(b []byte) (int, error) {
	n, err := c.Conn.Write(b)
	if n > 0 {
		c.once.Do(c.written)
	}
	return n, err
}

// InConnect marks err as having happened in the connect phase (InPhase) and
// makes a reset there (ECONNRESET, EPIPE, ECONNABORTED) the failure a reset
// the dial itself sees is: failed / connect_failed, reason conn_reset. A
// probe uses it for the errors of a connection that is still in the connect
// phase: one whose dial failed, or one the peer reset before the probe wrote
// anything on it (OnFirstWrite). Which of the two the probe saw depends only
// on how quickly it noticed that the connection was up, so both fail the
// same way. An error marked with another phase already keeps it.
func InConnect(err error) error {
	err = InPhase(PhaseConnect, err)
	if err == nil || PhaseOf(err) != PhaseConnect || !isReset(err) {
		return err
	}
	var f *Failure
	if errors.As(err, &f) {
		return err
	}
	return Fail(proto.StatusFailed, proto.CodeConnectFailed, err).Because(proto.ReasonConnReset)
}

// PhaseOf returns the phase marked on err, PhaseUnknown when there is none.
func PhaseOf(err error) Phase {
	var pe *PhaseError
	if errors.As(err, &pe) {
		return pe.Phase
	}
	return PhaseUnknown
}

// Expired reports whether ctx is done or its deadline has passed. A socket
// deadline set from ctx's deadline can fire a moment before the context's own
// timer marks ctx done; checking the clock as well keeps that race from being
// taken for a server failure (or from trying one more server).
func Expired(ctx context.Context) bool {
	if ctx.Err() != nil {
		return true
	}
	dl, ok := ctx.Deadline()
	return ok && !time.Now().Before(dl)
}

// Classify maps the error a probe returned to a result status and code. ctx
// is the probe's context: when it is done, cancellation or the deadline wins
// over whatever error it caused. fallback is the code for errors that match
// nothing more specific. It never returns StatusRejected: only the
// executor's Check refuses tasks, and an accepted task whose target turns
// out to be blocked fails.
//
//	ctx cancelled                  → cancelled
//	ctx deadline exceeded          → timeout / timeout
//	*Failure                       → its own status and code
//	*netguard.BlockedError         → failed / blocked_by_policy
//	*netguard.ResolveError, DNS    → failed / dns_failed
//	ECONNREFUSED                   → failed / connect_refused
//	TLS and certificate errors     → failed / tls_failed
//	network timeouts               → failed / timeout
//	other dial errors              → failed / connect_failed
//	anything else                  → failed / fallback
func Classify(ctx context.Context, err error, fallback proto.ErrorCode) (proto.Status, proto.ErrorCode) {
	switch ctx.Err() {
	case context.Canceled:
		return proto.StatusCancelled, ""
	case context.DeadlineExceeded:
		return proto.StatusTimeout, proto.CodeTimeout
	}
	if Expired(ctx) {
		return proto.StatusTimeout, proto.CodeTimeout
	}
	var f *Failure
	if errors.As(err, &f) {
		return f.Status, f.Code
	}
	if netguard.IsBlocked(err) {
		return proto.StatusFailed, proto.CodeBlockedByPolicy
	}
	var re *netguard.ResolveError
	var de *net.DNSError
	if errors.As(err, &re) || errors.As(err, &de) {
		return proto.StatusFailed, proto.CodeDNSFailed
	}
	if errors.Is(err, syscall.ECONNREFUSED) {
		return proto.StatusFailed, proto.CodeConnectRefused
	}
	if isTLSError(err) {
		return proto.StatusFailed, proto.CodeTLSFailed
	}
	var ne net.Error
	if errors.Is(err, os.ErrDeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) ||
		(errors.As(err, &ne) && ne.Timeout()) {
		return proto.StatusFailed, proto.CodeTimeout
	}
	var op *net.OpError
	if errors.As(err, &op) && op.Op == "dial" {
		return proto.StatusFailed, proto.CodeConnectFailed
	}
	return proto.StatusFailed, fallback
}

// Explain is Classify plus the reason of the failure (proto.FailReason): what
// failed and how, as far as the error and the phase marked on it (InPhase)
// tell. The status and code are exactly Classify's. The reason is empty when
// nothing more specific than the code is known, on every status other than
// failed and timeout, and for codes about the task or the node rather than the
// network (blocked_by_policy, invalid_params, unsupported, internal, ...).
//
//	*Failure with a Reason          → that reason
//	task deadline (status timeout)  → the timeout of the phase in progress:
//	                                  dns_timeout, connect_timeout, tls_timeout, http_timeout
//	ECONNREFUSED                    → connect_refused
//	EHOSTUNREACH, ENETUNREACH,      → host_unreachable
//	     EHOSTDOWN
//	network timeout                 → the timeout of its phase (a dial: connect_timeout)
//	DNS: ErrNoAddress, not found,   → dns_no_address, dns_not_found, dns_failed
//	     any other *net.DNSError
//	DNS, lookup of another name     → dns_failed (unless reset or closed, below): what a
//	     (ForOtherName)               name server's own lookup says is not about the tested name
//	reset (ECONNRESET, EPIPE, ...)  → tls_reset in the TLS phase (the ClientHello was
//	                                  written), else conn_reset (InConnect: connect_failed)
//	EOF                             → tls_closed in the TLS phase, conn_closed in the HTTP and DNS phases
//	certificate errors              → tls_cert_invalid
//	other TLS errors without a      → tls_handshake_failed (after the handshake, in the HTTP
//	  phase, any error in the TLS     phase, a TLS error such as a bad record MAC is not a
//	  phase                           handshake failure: no reason)
func Explain(ctx context.Context, err error, fallback proto.ErrorCode) (proto.Status, proto.ErrorCode, proto.FailReason) {
	st, code := Classify(ctx, err, fallback)
	return st, code, reasonOf(st, code, err)
}

func reasonOf(st proto.Status, code proto.ErrorCode, err error) proto.FailReason {
	if err == nil || (st != proto.StatusFailed && st != proto.StatusTimeout) {
		return ""
	}
	switch code {
	case proto.CodeTimeout, proto.CodeDNSFailed, proto.CodeConnectRefused, proto.CodeConnectFailed,
		proto.CodeTLSFailed, proto.CodeHTTPFailed:
	default:
		return ""
	}
	if netguard.IsBlocked(err) {
		return ""
	}
	phase := PhaseOf(err)
	if phase == PhaseUnknown && isDNSError(err) {
		phase = PhaseDNS
	}
	var f *Failure
	hasFailure := errors.As(err, &f)
	if st == proto.StatusTimeout && !(hasFailure && f.Status == proto.StatusTimeout) {
		// The task's deadline ended whatever step was in progress.
		return timeoutIn(phase, err)
	}
	if hasFailure && (f.Reason != "" || f.plain) {
		return f.Reason
	}
	switch {
	case errors.Is(err, syscall.ECONNREFUSED):
		return proto.ReasonConnectRefused
	case IsUnreachable(err):
		return proto.ReasonHostUnreachable
	case isTimeout(err):
		return timeoutIn(phase, err)
	}
	if phase == PhaseDNS {
		var de *net.DNSError
		var re *netguard.ResolveError
		switch {
		case isOtherName(err):
			// A lookup the probe needed on the way failed (a name server of a
			// DNS trace): not found or no address there says nothing about
			// the tested name. A reset or a close is still the server's.
			if !isReset(err) && !isEOF(err) {
				return proto.ReasonDNSFailed
			}
		case errors.Is(err, netguard.ErrNoAddress):
			return proto.ReasonDNSNoAddress
		case errors.As(err, &de) && de.IsNotFound:
			return proto.ReasonDNSNotFound
		case de != nil:
			return proto.ReasonDNSFailed // the resolver answered with an error, or could not be asked
		case errors.As(err, &re):
			return "" // refused by netguard before any lookup (an IP literal of the other family)
		}
		// The query of a DNS test: its transport errors follow.
	}
	switch {
	case isReset(err):
		if phase == PhaseTLS {
			return proto.ReasonTLSReset
		}
		return proto.ReasonConnReset
	case isEOF(err):
		switch phase {
		case PhaseTLS:
			return proto.ReasonTLSClosed
		case PhaseHTTP, PhaseDNS:
			return proto.ReasonConnClosed
		}
		return ""
	case isCertError(err):
		return proto.ReasonTLSCertInvalid
	case phase == PhaseTLS || (phase == PhaseUnknown && isTLSError(err)):
		// In the HTTP phase the handshake is done: a TLS error there (a
		// record that does not authenticate mid-body) is not a handshake
		// failure, and nothing more specific is known.
		return proto.ReasonTLSHandshakeFailed
	}
	return ""
}

// otherNameError marks the failure of a lookup of a name other than the
// tested one (ForOtherName).
type otherNameError struct{ err error }

func (e *otherNameError) Error() string { return e.err.Error() }
func (e *otherNameError) Unwrap() error { return e.err }

// ForOtherName marks err as the failure of a lookup of a name other than the
// task's (a DNS trace resolving the name of a delegation's name server), so
// that Explain does not report dns_not_found or dns_no_address for the tested
// name. nil stays nil. Like InPhase, the mark is invisible to Classify,
// SafeMessage, errors.Is and errors.As.
func ForOtherName(err error) error {
	if err == nil {
		return nil
	}
	return &otherNameError{err: err}
}

func isOtherName(err error) bool {
	var o *otherNameError
	return errors.As(err, &o)
}

func isEOF(err error) bool {
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
}

// timeoutIn is the reason of a timeout in phase p. Without a phase, a dial
// that timed out is a connect timeout and a lookup a DNS timeout.
func timeoutIn(p Phase, err error) proto.FailReason {
	switch p {
	case PhaseDNS:
		return proto.ReasonDNSTimeout
	case PhaseConnect:
		return proto.ReasonConnectTimeout
	case PhaseTLS:
		return proto.ReasonTLSTimeout
	case PhaseHTTP:
		return proto.ReasonHTTPTimeout
	}
	var op *net.OpError
	if errors.As(err, &op) && op.Op == "dial" {
		return proto.ReasonConnectTimeout
	}
	return ""
}

func isTimeout(err error) bool {
	var ne net.Error
	return errors.Is(err, os.ErrDeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) ||
		(errors.As(err, &ne) && ne.Timeout())
}

func isDNSError(err error) bool {
	var re *netguard.ResolveError
	var de *net.DNSError
	return errors.As(err, &re) || errors.As(err, &de)
}

// isReset reports a connection the peer reset (or aborted): ECONNRESET, or
// EPIPE / ECONNABORTED from writing to a connection that was reset meanwhile.
func isReset(err error) bool {
	return errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.ECONNABORTED) || errors.Is(err, syscall.EPIPE)
}

// IsUnreachable reports that no way leads to the host, by an answer from the
// network or by the system itself. macOS says EHOSTDOWN for a neighbour that does
// not answer and for some of the answers of routers (host unknown, host isolated).
func IsUnreachable(err error) bool {
	return errors.Is(err, syscall.EHOSTUNREACH) || errors.Is(err, syscall.ENETUNREACH) || errors.Is(err, syscall.EHOSTDOWN)
}

// isCertError reports a certificate that did not verify.
func isCertError(err error) bool {
	var (
		cve *tls.CertificateVerificationError
		ua  x509.UnknownAuthorityError
		he  x509.HostnameError
		ci  x509.CertificateInvalidError
	)
	return errors.As(err, &cve) || errors.As(err, &ua) || errors.As(err, &he) || errors.As(err, &ci)
}

func isTLSError(err error) bool {
	var (
		rh  tls.RecordHeaderError
		ae  tls.AlertError
		cve *tls.CertificateVerificationError
		ua  x509.UnknownAuthorityError
		he  x509.HostnameError
		ci  x509.CertificateInvalidError
	)
	return errors.As(err, &rh) || errors.As(err, &ae) || errors.As(err, &cve) ||
		errors.As(err, &ua) || errors.As(err, &he) || errors.As(err, &ci) ||
		strings.Contains(err.Error(), "tls: ")
}

// MaxMessageBytes bounds Result.Message.
const MaxMessageBytes = 256

// SafeMessage renders err for Result.Message without the node's LAN
// addresses, cut to MaxMessageBytes of valid UTF-8. Three things carry them:
//
//   - *net.OpError prints its local socket address (Source);
//   - *net.DNSError prints the resolver it asked (Server, usually the LAN
//     router) and, in Err, the text of the error underneath, which Go's
//     resolver has already flattened into a string such as `read udp
//     192.168.1.23:40000->192.168.1.1:53: i/o timeout`: local address and
//     resolver both;
//   - *Redact names the addresses the probe wants hidden (the system resolver).
//
// Every such error anywhere in err's chain (also under errors.Join) is
// printed without those addresses, and its text is replaced in the message
// wherever it appears, so wrappers such as netguard.ResolveError or
// fmt.Errorf("%w") keep their own wording. As a last net, any remaining
// `local-address->` fragment is cut. Probes must wrap with %w: an error
// flattened into a string with %v is no longer in the chain and cannot be
// cleaned (the last net aside). err itself is not modified.
func SafeMessage(err error) string {
	if err == nil {
		return ""
	}
	var f *Failure
	if errors.As(err, &f) && f.Err != nil {
		err = f.Err
	}
	s := err.Error()
	// Outer errors first: an outer error's text contains the inner one's, and
	// the outer copy keeps the inner text unchanged, so the inner replacement
	// still finds it afterwards.
	for _, r := range addressLeaks(err) {
		s = strings.ReplaceAll(s, r.leaky, r.clean)
	}
	// Only the first maxScanBytes are scanned for stray fragments: the message
	// is cut to MaxMessageBytes anyway, and the text can be a server's (up to
	// about 1 MB). A cut inside a rune is repaired by ToValidUTF8 below.
	s = cutLocalFragments(scanPrefix(s))
	if len(s) > MaxMessageBytes {
		s = s[:MaxMessageBytes]
	}
	return strings.ToValidUTF8(s, "")
}

// Redact wraps an error whose text names addresses that must not reach
// Result.Message although they are not local sockets: the node's own system
// resolver, which the hoster configured and usually sits on the LAN. Error
// and Unwrap are those of Err, so Classify and errors.As see through it;
// SafeMessage replaces every text in Addrs with With. Addrs should list the
// forms the error prints ("192.168.1.1:53" and "192.168.1.1").
type Redact struct {
	Err   error
	Addrs []string
	With  string // default "redacted"
}

func (r *Redact) Error() string {
	if r.Err == nil {
		return ""
	}
	return r.Err.Error()
}

func (r *Redact) Unwrap() error { return r.Err }

// leak is the text of an error that names an address, and the text of the
// same error without it.
type leak struct{ leaky, clean string }

// maxScanBytes is how much of an error text the address scanners look at.
const maxScanBytes = 4096

// maxBracketBytes bounds the search for the ']' of a bracketed IPv6 address:
// the longest one, with a zone name and the port, is well under 80 bytes.
const maxBracketBytes = 64

// scanPrefix is s cut to maxScanBytes. The cut may fall inside a rune; every
// caller ends in ToValidUTF8 or only looks at ASCII.
func scanPrefix(s string) string {
	if len(s) > maxScanBytes {
		return s[:maxScanBytes]
	}
	return s
}

// addrAt returns the end of the socket address that starts at s[i], as sockets
// print it: IPv4 or bracketed IPv6 (zone included), then ":port"; -1 if none
// does. It is written by hand because regexp would add itself to the router
// builds, which carry nothing else that needs it.
func addrAt(s string, i int) int {
	j := i
	switch {
	case j < len(s) && s[j] == '[':
		// Looking for the ']' in a short window keeps a text full of '[' linear.
		k := strings.IndexByte(s[j:min(len(s), j+maxBracketBytes)], ']')
		if k < 0 {
			return -1
		}
		for _, c := range []byte(s[j+1 : j+k]) {
			if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == ':' || c == '.' || c == '%' || c == '_' || c == '-') {
				return -1
			}
		}
		j += k + 1
	default:
		for group := 0; group < 4; group++ {
			if group > 0 {
				if j >= len(s) || s[j] != '.' {
					return -1
				}
				j++
			}
			d := 0
			for d < 3 && j < len(s) && s[j] >= '0' && s[j] <= '9' {
				j++
				d++
			}
			if d == 0 {
				return -1
			}
		}
	}
	if j >= len(s) || s[j] != ':' {
		return -1
	}
	j++
	digits := 0
	for j < len(s) && s[j] >= '0' && s[j] <= '9' {
		j++
		digits++
	}
	if digits == 0 {
		return -1
	}
	return j
}

// addrSpans lists the [start, end) spans of the socket addresses in s.
func addrSpans(s string) [][2]int {
	var out [][2]int
	for i := 0; i < len(s); {
		if end := addrAt(s, i); end > 0 {
			out = append(out, [2]int{i, end})
			i = end
			continue
		}
		i++
	}
	return out
}

// cutLocalFragments removes every `address->` from s: the local half of
// `read udp local->remote`, however the error that printed it was wrapped.
func cutLocalFragments(s string) string {
	var b strings.Builder
	last := 0
	for _, sp := range addrSpans(s) {
		if strings.HasPrefix(s[sp[1]:], "->") {
			b.WriteString(s[last:sp[0]])
			last = sp[1] + 2
		}
	}
	b.WriteString(s[last:])
	return b.String()
}

// replaceSocketAddrs replaces every socket address in s, together with the
// local address in front of it when there is one, by with.
func replaceSocketAddrs(s, with string) string {
	spans := addrSpans(s)
	var b strings.Builder
	last := 0
	for k := 0; k < len(spans); k++ {
		start, end := spans[k][0], spans[k][1]
		if strings.HasPrefix(s[end:], "->") {
			end += 2
			if k+1 < len(spans) && spans[k+1][0] == end {
				end = spans[k+1][1]
				k++
			}
		}
		b.WriteString(s[last:start])
		b.WriteString(with)
		last = end
	}
	b.WriteString(s[last:])
	return b.String()
}

// resolverText cleans the text of a *net.DNSError's Err and Server: Go's
// resolver talks to resolvers only, so every socket address in it is the
// resolver's or the node's own socket, and none of them may be shown.
func resolverText(s, server string) string {
	s = replaceSocketAddrs(scanPrefix(s), "resolver")
	if host, _, err := net.SplitHostPort(server); err == nil && len(host) > 1 {
		s = strings.ReplaceAll(s, host, "resolver")
	}
	return s
}

// addressLeaks walks err's chain, outermost first, and lists the errors that
// carry an address: the structural leaks (outer first), then the Redact
// replacements, which must run after them: replacing an address inside an
// OpError's text first would hide that text from the OpError's own entry.
func addressLeaks(err error) []leak {
	var out, late []leak
	var walk func(error)
	walk = func(err error) {
		switch e := err.(type) {
		case nil:
			return
		case *net.OpError:
			if e != nil && e.Source != nil {
				c := *e
				c.Source = nil
				out = append(out, leak{e.Error(), c.Error()})
			}
		case *net.DNSError:
			if e != nil {
				c := *e
				c.Server = ""
				c.Err = resolverText(e.Err, e.Server)
				if c.Server != e.Server || c.Err != e.Err {
					out = append(out, leak{e.Error(), c.Error()})
				}
			}
		case *Redact:
			if e != nil {
				with := e.With
				if with == "" {
					with = "redacted"
				}
				addrs := slices.SortedFunc(slices.Values(e.Addrs), func(a, b string) int { return len(b) - len(a) })
				for _, a := range addrs {
					if a != "" {
						late = append(late, leak{a, with})
					}
				}
			}
		}
		switch u := err.(type) {
		case interface{ Unwrap() error }:
			walk(u.Unwrap())
		case interface{ Unwrap() []error }:
			for _, e := range u.Unwrap() {
				walk(e)
			}
		}
	}
	walk(err)
	return append(out, late...)
}

// Panics collects panics from the helper goroutines of one probe. A panic on
// a goroutine other than the task's own would crash the whole agent (the
// executor's recover only covers the task goroutine), so every helper
// goroutine runs its work in Do (or defers Catch), and the probe calls
// Rethrow on its own goroutine after waiting for the helpers. The executor
// then turns the panic into a failed/internal result.
type Panics struct {
	mu    sync.Mutex
	first any
}

// Catch records a panic in progress. It must be deferred directly
// (defer p.Catch()), because recover only works there.
func (p *Panics) Catch() {
	if r := recover(); r != nil {
		p.mu.Lock()
		if p.first == nil {
			p.first = r
		}
		p.mu.Unlock()
	}
}

// Do runs fn on the calling goroutine and records a panic instead of
// letting it escape.
func (p *Panics) Do(fn func()) {
	defer p.Catch()
	fn()
}

// Rethrow panics with the first recorded panic value, if any.
func (p *Panics) Rethrow() {
	p.mu.Lock()
	r := p.first
	p.mu.Unlock()
	if r != nil {
		panic(r)
	}
}
