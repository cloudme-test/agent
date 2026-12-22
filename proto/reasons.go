package proto

import "encoding/json"

// FailReason says more precisely than the ErrorCode what made a task fail: in
// which step (resolving the name, connecting, the TLS handshake, the HTTP
// exchange) and how (refused, reset, closed, no answer in time).
// Result.Reason carries it next to Result.Code, which keeps its meaning and its
// values: the code drives the center's accounting, the reason only explains.
// The reason is optional (agents before 1.0.1 never send it) and empty when
// nothing more specific than the code is known; readers then fall back to the
// code. A newer agent may send a reason this package does not list: receivers
// keep any WellFormed reason and drop the field otherwise, never the result.
type FailReason string

const (
	// The name of the target could not be resolved, or the DNS query of a DNS
	// test got no usable answer.
	ReasonDNSFailed    FailReason = "dns_failed"     // the resolver answered with an error or could not be reached
	ReasonDNSTimeout   FailReason = "dns_timeout"    // the resolver did not answer in time
	ReasonDNSNotFound  FailReason = "dns_not_found"  // the name does not exist or has no address records (the resolver does not tell which)
	ReasonDNSNoAddress FailReason = "dns_no_address" // the name has addresses, but none of the IP version asked for

	// Connecting (TCP; HTTP/3: the QUIC handshake until the server's first datagram; for a DNS test, also the
	// resolver's port over UDP).
	ReasonConnectRefused  FailReason = "connect_refused"  // the target refused the connection (port closed)
	ReasonConnectTimeout  FailReason = "connect_timeout"  // no answer to the connection attempt in time
	ReasonHostUnreachable FailReason = "host_unreachable" // host or network unreachable

	// The TLS handshake, after the TCP connection was established (HTTP/3: after the server's first datagram).
	ReasonTLSReset           FailReason = "tls_reset"            // the connection was reset during the handshake, after the ClientHello was sent (typical of SNI filtering)
	ReasonTLSClosed          FailReason = "tls_closed"           // the connection was closed during the handshake
	ReasonTLSTimeout         FailReason = "tls_timeout"          // the handshake did not finish in time
	ReasonTLSHandshakeFailed FailReason = "tls_handshake_failed" // an alert or a protocol error ended the handshake
	ReasonTLSCertInvalid     FailReason = "tls_cert_invalid"     // the certificate did not verify (unknown authority, wrong name, expired)

	// The exchange after the connection (and TLS) was ready: the request was
	// sent, the response was awaited or read. conn_reset also ends the
	// connect step (code connect_failed): the peer reset the connection
	// before the probe wrote anything on it, a ClientHello included.
	ReasonConnReset   FailReason = "conn_reset"   // the connection was reset
	ReasonConnClosed  FailReason = "conn_closed"  // the connection was closed before the response was complete
	ReasonHTTPTimeout FailReason = "http_timeout" // no (complete) response in time

	// Encrypted DNS (doh, dot), agents 1.2.0 and later.
	ReasonDNSMalformed FailReason = "dns_malformed" // the answer was not a DNS message for the query sent
	ReasonDoHStatus    FailReason = "doh_status"    // DoH: the HTTP status was not 200 (a redirect included)
	ReasonDoHNotDNS    FailReason = "doh_not_dns"   // DoH: status 200 but the body is not a DNS answer (wrong Content-Type: often a block page)
)

// FailReasons lists every reason this agent sends. Each needs a UI text under
// resultReasons.<reason> in ui/locales.
func FailReasons() []FailReason {
	return []FailReason{ReasonDNSFailed, ReasonDNSTimeout, ReasonDNSNotFound, ReasonDNSNoAddress,
		ReasonConnectRefused, ReasonConnectTimeout, ReasonHostUnreachable,
		ReasonTLSReset, ReasonTLSClosed, ReasonTLSTimeout, ReasonTLSHandshakeFailed, ReasonTLSCertInvalid,
		ReasonConnReset, ReasonConnClosed, ReasonHTTPTimeout,
		ReasonDNSMalformed, ReasonDoHStatus, ReasonDoHNotDNS, ReasonStartTLSRefused, ReasonStartTLSFailed}
}

// MaxReasonBytes bounds a well-formed FailReason.
const MaxReasonBytes = 40

// WellFormed reports whether r can be a reason: 1 to MaxReasonBytes bytes of
// a-z, 0-9 and '_'. Every listed reason is; a reason of a newer agent that is
// WellFormed is kept and shown as it is.
func (r FailReason) WellFormed() bool {
	if len(r) == 0 || len(r) > MaxReasonBytes {
		return false
	}
	for i := 0; i < len(r); i++ {
		c := r[i]
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_') {
			return false
		}
	}
	return true
}

// Known reports whether r is one of FailReasons.
func (r FailReason) Known() bool {
	for _, x := range FailReasons() {
		if r == x {
			return true
		}
	}
	return false
}

// UnmarshalJSON decodes a reason that is a JSON string as it is, and anything
// else (null, a number, an object, ...) as no reason without an error: a
// malformed reason must never make the whole result undecodable (a receiver
// would neither store nor acknowledge it, and the agent would resend it
// forever). Receivers still apply Sanitized.
func (r *FailReason) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		*r = ""
		return nil
	}
	*r = FailReason(s)
	return nil
}

// Sanitized returns r when it is WellFormed, "" otherwise: what a receiver
// keeps of a reason it got.
func (r FailReason) Sanitized() FailReason {
	if r.WellFormed() {
		return r
	}
	return ""
}

// Values of EncDNSResult.BootstrapClass (agents 1.3.0 and later): what the
// node's own resolver answered when the agent looked up the encrypted DNS
// resolver's host name (the bootstrap). The center decides on them: an answer
// refused as private, or a rewritten public answer (an address outside the
// resolver's network, then no connection), is blocked with reason
// dns_poisoned; nxdomain or servfail where nodes in other networks resolve
// the name is blocked with reason dns_failed; refused_fakeip gets no verdict
// (the normal behaviour of proxies such as Clash), and so does refused_local
// (agents 1.3.1 and later: the answer is the resolver's, in the node's own
// network, which the node never tests). A receiver ignores a class it does
// not know.
const (
	// The answer's public addresses passed the guard, and the agent connected
	// to one of them (the TLS handshake included, its certificate verified
	// for the resolver's name; whatever failed after that).
	BootstrapExpected = "expected"
	// An address of the answer is private, loopback, unspecified or
	// link-local: the guard refused the target (blocked_by_policy).
	BootstrapRefusedPrivate = "refused_private"
	// An address of the answer is in 198.18.0.0/15 or a local NAT64 prefix (a
	// proxy's fake address): the guard refused the target.
	BootstrapRefusedFakeIP = "refused_fakeip"
	// The answer's public addresses passed the guard, but connecting to the
	// one the agent chose (the first of the family; only it is tried) or the
	// TLS handshake with it failed, its certificate check included: they may
	// not be the resolver's, so they are in BootstrapIPs. Not for a task
	// cancelled meanwhile, an address the dialer's re-check refused, or a
	// server that refused the HTTP version with a TLS alert (no class).
	BootstrapUnexpectedPublic = "unexpected_public"
	// The resolver said the name does not exist (NXDOMAIN).
	BootstrapNXDomain = "nxdomain"
	// The resolver answered with an error (SERVFAIL, REFUSED, ...).
	BootstrapServFail = "servfail"
	// The resolver did not answer in time.
	BootstrapTimeout = "timeout"
	// Agents 1.3.1 and later: every address of the answer in the task's
	// family lies in the node's own networks (an on-link network, which holds
	// the node's own IPv6 /64, or a gateway), which the node does not test,
	// and no address of the answer is private or fake. Such addresses are
	// otherwise left out and the target is tested on the others. A resolver
	// that runs a server in the node's hosting network (NextDNS steers
	// clients to the nearest) is not poisoned. The answer's addresses are in
	// BootstrapIPs.
	BootstrapRefusedLocal = "refused_local"
)

// BootstrapClasses lists every BootstrapClass value.
func BootstrapClasses() []string {
	return []string{BootstrapExpected, BootstrapRefusedPrivate, BootstrapRefusedFakeIP, BootstrapUnexpectedPublic,
		BootstrapNXDomain, BootstrapServFail, BootstrapTimeout, BootstrapRefusedLocal}
}

// MaxBootstrapIPs bounds EncDNSResult.BootstrapIPs.
const MaxBootstrapIPs = 8
