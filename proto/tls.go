package proto

import "strings"

// The TLS inspection: one task connects to a server, optionally upgrades a mail
// protocol with STARTTLS, and reports the TLS session a client with the widest
// offer gets (version, cipher, ALPN, key exchange group, the chain as sent, the
// stapled OCSP response and the SCTs of the TLS extension), whether the chain
// verifies, and which of TLS 1.0 to 1.3 the server accepts when it is offered
// only that version. The center parses the OCSP response, the SCTs and the
// chain (the agent sends them raw), adds HSTS from an HTTP task of its own, and
// compares the servers' keys and certificates across nodes.

// KindTLS inspects a server's TLS. Its target is "host[:port]" (default port
// DefaultTLSPort; with STARTTLS the protocol's port, StartTLSPort). Agents
// that have the probe (1.3.0 and later) report CapTLS.
const KindTLS Kind = "tls"

// CapTLS says the agent has the TLS inspection probe. It is the version gate
// of KindTLS through RequiredCapabilities. Builds that leave the probe out (a
// router build over its size budget) do not report it.
const CapTLS Capability = "tls"

// STARTTLS protocols of TLSParams.StartTLS. The empty value is TLS from the
// first byte (HTTPS, or implicit TLS on 465, 993, 995).
const (
	StartTLSSMTP = "smtp" // RFC 3207: greeting, EHLO, STARTTLS
	StartTLSIMAP = "imap" // RFC 3501 / 9051: greeting, STARTTLS
	StartTLSPOP3 = "pop3" // RFC 2595: greeting, STLS
)

// StartTLSProtocols lists the values of TLSParams.StartTLS other than "".
func StartTLSProtocols() []string { return []string{StartTLSSMTP, StartTLSIMAP, StartTLSPOP3} }

// StartTLSHelloName is the name the agent sends in the SMTP EHLO: a fixed
// name, the same on every node, that says nothing about the node and points
// at the page describing the probes (as the User-Agent of the HTTP kinds). The
// agent never sends MAIL FROM or RCPT TO; after the TLS handshake it says QUIT
// (SMTP, POP3) or LOGOUT (IMAP) and closes.
const StartTLSHelloName = "www.cloud.me"

// Ports and limits of KindTLS.
const (
	DefaultTLSPort    = 443
	DefaultTLSTimeout = 20000 // ms
	MinTLSTimeoutMs   = 1000
	MaxTLSTimeoutMs   = 30000
	MaxTLSHandshakes  = 6        // every handshake of one task, the main one included (proposal 5.1)
	MaxTLSChainCerts  = 10       // TLSCheckResult.Chain: the first certificates the server sent
	MaxTLSChainBytes  = 32 << 10 // TLSCheckResult.Chain: DER bytes of all its certificates together
	MaxTLSOCSPBytes   = 16 << 10 // TLSCheckResult.OCSP: a larger stapled response is left out
	MaxTLSSCTs        = 16       // TLSCheckResult.SCTs
	MaxTLSSCTBytes    = 1 << 10  // one SCT; a larger one is left out
)

// StartTLSPort is the default port of a STARTTLS protocol: SMTP submission
// 587, IMAP 143, POP3 110; DefaultTLSPort without one.
func StartTLSPort(proto string) int {
	switch proto {
	case StartTLSSMTP:
		return 587
	case StartTLSIMAP:
		return 143
	case StartTLSPOP3:
		return 110
	}
	return DefaultTLSPort
}

// TLSParams configures a TLS inspection (KindTLS). Host (an IP literal or a
// domain) and Port come from the target "host[:port]"; Port defaults to
// StartTLSPort(StartTLS). TLSName is the name sent as SNI and checked against
// the certificate, with the rules of DoTParams.TLSName: empty means Host when
// Host is a domain, and for an IP literal no SNI and a check against the
// certificate's IP addresses.
//
// StartTLS ("", smtp, imap or pop3) upgrades a plain-text mail session before
// every handshake. Tasks with StartTLS run on official nodes only: the center
// routes them (a community node's address talking to mail servers could be
// listed as a spam source), the agent itself does not decide. TimeoutMs bounds
// the whole task, every handshake included.
type TLSParams struct {
	Host      string `json:"host"`
	Port      int    `json:"port"`
	TLSName   string `json:"tls_name,omitempty"`
	StartTLS  string `json:"starttls,omitempty"` // "" | smtp | imap | pop3
	TimeoutMs int    `json:"timeout_ms"`
}

func (p *TLSParams) Normalize() {
	p.TLSName = strings.TrimSpace(p.TLSName)
	p.StartTLS = strings.ToLower(strings.TrimSpace(p.StartTLS))
	if p.Port == 0 {
		p.Port = StartTLSPort(p.StartTLS)
	}
	if p.TimeoutMs == 0 {
		p.TimeoutMs = DefaultTLSTimeout
	}
}

func (p *TLSParams) Validate() error {
	if !validHost(p.Host) {
		return perr("host", "invalid host %q", p.Host)
	}
	if p.Port < 1 || p.Port > 65535 {
		return perr("port", "must be 1..65535")
	}
	if p.TLSName != "" {
		if err := validPublicName(p.TLSName); err != nil {
			return perr("tls_name", "must be a public domain name")
		}
	}
	switch p.StartTLS {
	case "", StartTLSSMTP, StartTLSIMAP, StartTLSPOP3:
	default:
		return perr("starttls", "must be smtp, imap, pop3 or empty")
	}
	if p.TimeoutMs < MinTLSTimeoutMs || p.TimeoutMs > MaxTLSTimeoutMs {
		return perr("timeout_ms", "must be %d..%d", MinTLSTimeoutMs, MaxTLSTimeoutMs)
	}
	return nil
}

// Failure reasons of KindTLS with STARTTLS (agents 1.3.0 and later). The
// steps before the plain-text session (resolving, connecting) and the TLS
// handshake after it have the reasons of every other kind.
const (
	// The server answered, but does not offer STARTTLS (not in its EHLO or
	// CAPABILITY list) or refused the command.
	ReasonStartTLSRefused FailReason = "starttls_refused"
	// The plain-text session broke before TLS: a greeting or reply that is
	// not the protocol's, or a connection closed, reset or silent until the
	// task's deadline.
	ReasonStartTLSFailed FailReason = "starttls_failed"
)

// Values of TLSVersionCheck.Support.
const (
	// The server completed a handshake offered only this version.
	TLSSupportYes = "yes"
	// The server answered the offer with an alert, or chose another version:
	// it does not accept this one.
	TLSSupportNo = "no"
	// Nothing could be concluded: the connection failed, was reset or closed,
	// or the handshake ran out of time. Middleboxes on some networks break
	// old versions this way; it is not the server's answer.
	TLSSupportUnknown = "unknown"
)

// TLSVersions lists the versions KindTLS checks, newest first, as
// TLSVersionCheck.Version (the names of crypto/tls.VersionName).
func TLSVersions() []string { return []string{"TLS 1.3", "TLS 1.2", "TLS 1.1", "TLS 1.0"} }

// TLSCheckServer is the server a TLS inspection talked to.
type TLSCheckServer struct {
	Host string `json:"host"`         // the target's host: a domain or an IP literal
	IP   string `json:"ip,omitempty"` // the address connected to; empty before it was known, or when the guard refused it
	Port int    `json:"port"`
	SNI  string `json:"sni,omitempty"` // the TLS server name sent; empty: none (an IP literal without tls_name)
}

// TLSCheckTiming holds the phases of the main handshake's connection, in
// milliseconds: dns_ms resolving the host (0 for an IP literal),
// connect_ms the TCP connect, starttls_ms the plain-text session up to the
// server's go-ahead (0 without STARTTLS), tls_ms the TLS handshake, total_ms
// the whole task, every handshake included.
type TLSCheckTiming struct {
	DNSMs      float64 `json:"dns_ms"`
	ConnectMs  float64 `json:"connect_ms"`
	StartTLSMs float64 `json:"starttls_ms"`
	TLSMs      float64 `json:"tls_ms"`
	TotalMs    float64 `json:"total_ms"`
	DNSWaitMs  float64 `json:"dns_wait_ms,omitempty"` // see DNSClockAnswer
	DNSClock   string  `json:"dns_clock,omitempty" jsonschema:"enum=answer,enum=unsure"`
}

// TLSVersionCheck is the answer to a handshake offered only Version.
type TLSVersionCheck struct {
	Version string     `json:"version"`          // a TLSVersions value
	Support string     `json:"support"`          // a TLSSupport* value
	Cipher  string     `json:"cipher,omitempty"` // the suite the server chose (Support yes)
	Reason  FailReason `json:"reason,omitempty"` // what ended the handshake (Support no or unknown), when known
}

// TLSCheckResult is the result of KindTLS.
//
// TLS is the session of the main handshake, the widest offer (TLS 1.0 to 1.3,
// every cipher suite the agent has, ALPN h2 and http/1.1 without STARTTLS),
// with TLSInfo.Verified always set and TLSInfo.LeafSPKI; VerifyError says why
// the chain did not verify (a Verify* value). A chain that does not verify is
// a finding, not a failure: the task is ok whenever one handshake completed.
// Group is the key exchange group of that session (crypto/tls.CurveID names,
// such as X25519MLKEM768), empty when unknown.
//
// Chain holds the certificates as the server sent them (DER, standard
// base64), at most MaxTLSChainCerts and MaxTLSChainBytes; OCSP the stapled
// OCSP response (DER, standard base64; empty: none, or larger than
// MaxTLSOCSPBytes); SCTs the signed certificate timestamps of the TLS
// extension (each standard base64; SCTs embedded in the certificate are in
// Chain). The center parses all three; it shows a certificate's subject,
// issuer and names only under its certificate privacy rules.
//
// Versions has one entry per TLSVersions value, newest first; the version of
// the main session is answered by the main handshake itself, the others by a
// handshake each (at most MaxTLSHandshakes in all). A failed task (no
// handshake completed) carries what was measured: Server, Timing, and the
// versions checked so far; one that failed before connecting has no data.
type TLSCheckResult struct {
	Server      TLSCheckServer    `json:"server"`
	StartTLS    string            `json:"starttls,omitempty"`
	Timing      TLSCheckTiming    `json:"timing"`
	TLS         *TLSInfo          `json:"tls,omitempty"`
	VerifyError string            `json:"verify_error,omitempty"`
	Group       string            `json:"group,omitempty"`
	Versions    []TLSVersionCheck `json:"versions"`
	Chain       []string          `json:"chain,omitempty"`
	OCSP        string            `json:"ocsp,omitempty"`
	SCTs        []string          `json:"scts,omitempty"`
}
