package proto

import "fmt"

// All durations are milliseconds with microsecond precision, measured with a
// monotonic clock. An RTT of -1 means the probe was lost or timed out.

// HTTPTiming splits one request into phases.
//
// TCPRTTMicros (agents 1.3.0 and later) is the kernel's own measurement of
// the TCP connect's round trip, next to ConnectMs: TCP_INFO's tcpi_rtt read
// right after the connect, in whole microseconds, which the node's scheduling
// does not delay. Omitted when there is no sample (the SYN was retransmitted,
// HTTP/3, a reused connection, a platform without TCP_INFO) and by older
// agents. The agent sends its own times in ConnectMs and TotalMs; the center
// reports the kernel's connect where it has one
// (server/internal/results.Report).
//
// DNSWaitMs and DNSClock (agents 2.4.0 and later) are explained at DNSClockAnswer.
type HTTPTiming struct {
	DNSMs        float64 `json:"dns_ms"`
	ConnectMs    float64 `json:"connect_ms"`
	TLSMs        float64 `json:"tls_ms"`
	TTFBMs       float64 `json:"ttfb_ms"`
	DownloadMs   float64 `json:"download_ms"`
	TotalMs      float64 `json:"total_ms"`
	TCPRTTMicros int64   `json:"tcp_rtt_us,omitempty"`
	DNSWaitMs    float64 `json:"dns_wait_ms,omitempty"`
	DNSClock     string  `json:"dns_clock,omitempty" jsonschema:"enum=answer,enum=unsure,enum=earlier"`
}

// Values of dns_clock (agents 2.4.0 and later), on every timing with a dns_ms:
// what dns_ms is when it is not simply the time from the question to the answer.
//
// A node's own name servers may be silent, or lose a question. The node asks
// again then, and the time it waited before says nothing of the target. Where it
// can be told apart it is DNSWaitMs, and in neither dns_ms nor total_ms: the test
// took total_ms + dns_wait_ms.
//
//   - Omitted: the first question was answered, or there was nothing to look up;
//     no dns_wait_ms either. Older agents omit it always.
//   - DNSClockAnswer: dns_ms is the time of the question that was answered, and
//     dns_wait_ms, always above 0, what the node waited before. When only the
//     answer to an earlier question was lost, the server had the name ready by then:
//     dns_ms is the least a first lookup would have taken.
//   - DNSClockUnsure: a question was asked again, and nobody can say whether the
//     server was slow or the first question lost; or the operating system looked the
//     name up and took a second or longer. dns_ms may hold such waiting; no dns_wait_ms.
//   - DNSClockEarlier: no lookup, dns_ms is 0: an earlier request of the same test
//     (a redirect to the same host name) had the address already.
const (
	DNSClockAnswer  = "answer"
	DNSClockUnsure  = "unsure"
	DNSClockEarlier = "earlier"
)

// HTTPHop is one redirect response before the final response.
type HTTPHop struct {
	URL      string     `json:"url"`
	Status   int        `json:"status"`
	RemoteIP string     `json:"remote_ip"`
	Timing   HTTPTiming `json:"timing"`
}

// CertInfo describes one certificate of the served chain (leaf first).
type CertInfo struct {
	Subject   string   `json:"subject"`
	Issuer    string   `json:"issuer"`
	NotBefore int64    `json:"not_before"` // unix seconds
	NotAfter  int64    `json:"not_after"`  // unix seconds
	SANs      []string `json:"sans,omitempty"`
}

// TLSInfo describes the negotiated TLS session.
//
// Verified and LeafSPKI are what the center needs before it shows a
// certificate's subject, issuer and names (certificate privacy):
//
//   - Verified: whether the chain verified for the server name. Sent by
//     agents 1.3.0 and later on HTTP results; nil (omitted) from older
//     agents, whose session counts as verified when the handshake succeeded
//     without params.insecure, without a key to confirm it.
//   - LeafSPKI: the SHA-256 of the leaf certificate's SubjectPublicKeyInfo,
//     unpadded base64url (43 characters), which the center compares across
//     nodes; empty when unknown.
//
// EncDNSTLS has a Verified of its own, always sent, which takes the JSON name
// verified there; LeafSPKI is the same field on both.
type TLSInfo struct {
	Version  string     `json:"version"`
	Cipher   string     `json:"cipher"`
	ALPN     string     `json:"alpn,omitempty"`
	Certs    []CertInfo `json:"certs"`
	Verified *bool      `json:"verified,omitempty"`
	LeafSPKI string     `json:"leaf_spki,omitempty"`
}

// HTTPResult is the result of KindHTTP. The body itself is never returned.
type HTTPResult struct {
	Hops            []HTTPHop           `json:"hops,omitempty"`
	URL             string              `json:"url"`
	Status          int                 `json:"status"`
	Proto           string              `json:"proto"`
	RemoteIP        string              `json:"remote_ip"`
	Timing          HTTPTiming          `json:"timing"`
	BodyBytes       int64               `json:"body_bytes"`
	Truncated       bool                `json:"truncated"` // stopped at MaxBodyBytes
	SpeedBps        float64             `json:"speed_bps"`
	Headers         map[string][]string `json:"headers,omitempty"`
	TLS             *TLSInfo            `json:"tls,omitempty"`
	BodySHA256      string              `json:"body_sha256,omitempty"`
	Title           string              `json:"title,omitempty"`
	MatchedKeywords []string            `json:"matched_keywords,omitempty"`
}

// RTTStats summarizes repeated probes.
type RTTStats struct {
	Sent     int     `json:"sent"`
	Received int     `json:"received"`
	LossPct  float64 `json:"loss_pct"`
	MinMs    float64 `json:"min_ms"`
	AvgMs    float64 `json:"avg_ms"`
	MaxMs    float64 `json:"max_ms"`
	// JitterMs is the mean absolute difference between consecutive answered
	// RTTs; 0 with a single answer, -1 when nothing was answered.
	JitterMs float64   `json:"jitter_ms"`
	RTTs     []float64 `json:"rtts,omitempty"`
}

// Values of RxClock (agents 1.2 and later): where the receive times of a
// result's RTTs come from. kernel: the kernel's receive stamp of each answer
// (SO_TIMESTAMPNS), which a busy node does not delay; user: the time the
// agent read the answer (a kernel without stamps, TCP); mixed: some of each.
const (
	RxClockKernel = "kernel"
	RxClockUser   = "user"
	RxClockMixed  = "mixed"
)

// PingResult is the result of KindPing. RxClock (agents 1.2 and later) is
// where the receive times come from (RxClockKernel, RxClockUser or
// RxClockMixed), omitted when no reply came back and by older agents.
type PingResult struct {
	ResolvedIP string   `json:"resolved_ip"`
	Stats      RTTStats `json:"stats"`
	RxClock    string   `json:"rx_clock,omitempty"`
}

// TCPingResult is the result of KindTCPing.
//
// From agents 1.3.0, both omitted by older agents:
//
//   - RxClock: where the receive times of Stats come from, as on
//     PingResult (a TCP connect has no kernel receive stamp: RxClockUser
//     while the RTTs are the agent's own times).
//   - TCPRTTMicros: for every probe sent, in order, the kernel's own
//     measurement of the connect's round trip (TCP_INFO's tcpi_rtt right
//     after the connect, whole microseconds), -1 where the kernel has none
//     (the probe was lost, its SYN was retransmitted, a platform without
//     TCP_INFO). It is recorded next to the agent's own times in Stats,
//     and the center reports it where it has one. Omitted when no probe has a
//     sample.
type TCPingResult struct {
	ResolvedIP   string   `json:"resolved_ip"`
	Stats        RTTStats `json:"stats"`
	RxClock      string   `json:"rx_clock,omitempty"`
	TCPRTTMicros []int64  `json:"tcp_rtt_us,omitempty"`
}

// Sample is one per-second probe of a stream kind. It is sent as a (live-only)
// progress payload and kept in StreamResult.Samples.
type Sample struct {
	Seq      int     `json:"seq"`
	OffsetMs float64 `json:"offset_ms"` // since the task started
	RTTMs    float64 `json:"rtt_ms"`    // -1 = lost or timed out
}

// StreamResult is the final result of stream kinds. It carries every per-second
// sample (at most MaxStreamSec = 1800) in Samples: progress frames are live-only
// (best effort, never persisted), so the final result is the only durable copy
// and the writer fills ping_samples from it. Stats summarizes the run and leaves
// Stats.RTTs empty, since the RTTs are in Samples.
//
// The agent sends a StreamResult with the samples collected so far on every
// terminal status of an accepted stream task — ok, cancelled (the usual end:
// the user stops a continuous ping), timeout and failed — with Samples = []
// when none were taken. Only a refusal (rejected) carries no data.
//
// RxClock is set only by KindPingStream (agents 1.2 and later), as on
// PingResult.
type StreamResult struct {
	ResolvedIP string   `json:"resolved_ip"`
	Stats      RTTStats `json:"stats"`
	Samples    []Sample `json:"samples"`
	RxClock    string   `json:"rx_clock,omitempty"`
}

// DNSRecord is one answer record in presentation format.
type DNSRecord struct {
	Name string `json:"name"`
	Type string `json:"type"`
	TTL  uint32 `json:"ttl"`
	Data string `json:"data"`
}

// DNSTraceStep is one delegation step of a trace from the root.
type DNSTraceStep struct {
	Server  string      `json:"server"`
	Zone    string      `json:"zone"`
	TimeMs  float64     `json:"time_ms"`
	Rcode   string      `json:"rcode"`
	Answers []DNSRecord `json:"answers,omitempty"`
}

// BlockedLocalAnswer is DNSResult.BlockedReason when the node's system
// resolver answered into the node's own network.
const BlockedLocalAnswer = "local_answer"

// DNSResult is the result of KindDNS.
//
// Answers and the answers of each Trace step hold at most 256 records each
// (the rest of a larger section is dropped). A lookup on the node's system
// resolver whose answer points into the node's own network (an address the
// node's guard refuses, or a local name as a CNAME, SRV, MX, NS or SVCB
// target) ends ok with no Answers, AnswersBlocked set and BlockedReason
// BlockedLocalAnswer: the records are withheld, the rcode and time stay.
//
// Synthetic (agents 1.3.0 and later, capability CapDNSSynthetic): the node's
// system resolver answered an A or AAAA record with an address of a fake-IP
// resolver or a local NAT64 (198.18.0.0/15, 64:ff9b:1::/48). The records are
// reported as they came, and the center decides: such an answer is a
// measurement only where it is exactly the center's own answer for a full
// recursion task's one-time name (which may come from that range); every
// other one says nothing about the name and is a failure on the node, as
// older agents report it (failed/internal). An answer that also points into
// the node's own network is still withheld.
type DNSResult struct {
	Resolver       string         `json:"resolver"` // address actually queried; "system" for the node's own resolver, whose address is never sent
	Transport      string         `json:"transport"`
	Rcode          string         `json:"rcode"`
	TimeMs         float64        `json:"time_ms"`
	Answers        []DNSRecord    `json:"answers,omitempty"`
	Trace          []DNSTraceStep `json:"trace,omitempty"`
	AnswersBlocked bool           `json:"answers_blocked,omitempty"`
	BlockedReason  string         `json:"blocked_reason,omitempty"`
	// RxClock (agents 1.2 and later): where the receive time of TimeMs comes
	// from, as on PingResult; UDP answers carry the kernel's stamp, an answer
	// over TCP is RxClockUser. For a trace it describes the steps' TimeMs
	// only: the result's TimeMs is the trace's total elapsed time.
	RxClock   string `json:"rx_clock,omitempty"`
	Synthetic bool   `json:"synthetic,omitempty"`
	// Of a test with the node's own resolver (agents 2.4.0 and later).
	// SystemServer is the position, in the node's list, of the server that answered,
	// when it was not the first: the ones before it did not answer. DNSWaitMs is how
	// long the node had waited before it asked the question that was answered; it is
	// not in TimeMs.
	SystemServer int     `json:"system_server,omitempty"`
	DNSWaitMs    float64 `json:"dns_wait_ms,omitempty"`
}

// TraceHop is one TTL of a traceroute; it is also the progress payload of KindTrace.
type TraceHop struct {
	TTL  int       `json:"ttl"`
	IP   string    `json:"ip,omitempty"` // empty when every probe timed out, or when the responder is on the node's side of the network (hidden)
	RTTs []float64 `json:"rtts"`
}

// TraceResult is the result of KindTrace. RxClock (agents 1.3.0 and later) is
// where the receive times of the hops' RTTs come from, as on PingResult: the
// ICMP answers carry the kernel's stamp, the target's own answer to a TCP
// probe (its SYN-ACK or reset) the agent's time, so a TCP trace that reached
// its target is RxClockMixed. Omitted when no probe was answered and by older
// agents.
type TraceResult struct {
	ResolvedIP string     `json:"resolved_ip"`
	Protocol   string     `json:"protocol"`
	Reached    bool       `json:"reached"`
	Hops       []TraceHop `json:"hops"`
	RxClock    string     `json:"rx_clock,omitempty"`
}

// MTRHop is the running statistics of one hop.
type MTRHop struct {
	TTL     int     `json:"ttl"`
	IP      string  `json:"ip,omitempty"` // empty like TraceHop.IP
	Sent    int     `json:"sent"`
	Lost    int     `json:"lost"`
	LossPct float64 `json:"loss_pct"`
	LastMs  float64 `json:"last_ms"`
	AvgMs   float64 `json:"avg_ms"`
	BestMs  float64 `json:"best_ms"`
	WorstMs float64 `json:"worst_ms"`
	StDevMs float64 `json:"stdev_ms"`
	// JitterMs is the mean absolute difference between consecutive answered
	// RTTs of this hop (the definition of RTTStats.JitterMs); 0 with a single
	// answer, -1 when the hop never answered.
	JitterMs float64 `json:"jitter_ms"`
}

// MTRRound is the progress payload of KindMTR, sent after each round.
type MTRRound struct {
	Round int      `json:"round"`
	Hops  []MTRHop `json:"hops"`
}

// MTRResult is the result of KindMTR. RxClock (agents 1.3.0 and later) is
// where the receive times of the hops' statistics come from, as on
// TraceResult.
type MTRResult struct {
	ResolvedIP string   `json:"resolved_ip"`
	Protocol   string   `json:"protocol"`
	Rounds     int      `json:"rounds"`
	Hops       []MTRHop `json:"hops"`
	RxClock    string   `json:"rx_clock,omitempty"`
}

// PollutionResult is the result of KindPollution.
type PollutionResult struct {
	ProbeIP   string      `json:"probe_ip"`
	GotAnswer bool        `json:"got_answer"`
	Answers   []DNSRecord `json:"answers,omitempty"`
	TimeMs    float64     `json:"time_ms"`
}

// EncDNSServer is the resolver an encrypted DNS task talked to.
type EncDNSServer struct {
	Host string `json:"host"`         // the target's host: a domain or an IP literal
	IP   string `json:"ip,omitempty"` // the address connected to; empty before it was known, or when the guard refused it
	Port int    `json:"port"`
	SNI  string `json:"sni,omitempty"` // the TLS server name sent; empty: none (an IP literal without tls_name)
}

// EncDNSTiming splits an encrypted DNS task into phases (milliseconds).
//
//	dns_ms          resolving the resolver's own host name with the node's
//	                resolver (0 for an IP literal or resolve_ip)
//	connect_ms      the TCP connect (HTTP/3 and DoQ: the QUIC handshake, TLS
//	                included)
//	tls_ms          the TLS handshake (0 for HTTP/3 and DoQ)
//	first_query_ms  the first query on the ready connection: request sent to
//	                answer read (DoH: the HTTP exchange, DoT: the framed
//	                message)
//	cold_ms         the first query including the handshakes: connect start
//	                to first answer read (= Queries[0].Ms). It is what the
//	                center stores as the test's latency.
//	total_ms        the whole task: name resolution and every query
type EncDNSTiming struct {
	DNSMs        float64 `json:"dns_ms"`
	ConnectMs    float64 `json:"connect_ms"`
	TLSMs        float64 `json:"tls_ms"`
	FirstQueryMs float64 `json:"first_query_ms"`
	ColdMs       float64 `json:"cold_ms"`
	TotalMs      float64 `json:"total_ms"`
	DNSWaitMs    float64 `json:"dns_wait_ms,omitempty"` // see DNSClockAnswer
	DNSClock     string  `json:"dns_clock,omitempty" jsonschema:"enum=answer,enum=unsure"`
}

// EncDNSQuery is one of the task's queries, in the order sent.
//
// Ms is how long the client waited for this answer: for the first query from
// the connect to the answer (handshakes included, = Timing.ColdMs); for each
// later one from sending it to its answer, a new connection included when the
// server had closed the old one (Reused false then). -1: the query failed;
// the agent sends no further queries after a failed one.
type EncDNSQuery struct {
	Ms     float64 `json:"ms"`
	Reused bool    `json:"reused"`          // sent on a connection that was already open
	Rcode  string  `json:"rcode,omitempty"` // empty when the query failed
}

// EncDNSHTTP describes the DoH exchange of the first query.
type EncDNSHTTP struct {
	Status      int    `json:"status"`
	Proto       string `json:"proto"`                  // HTTP/1.1, HTTP/2.0 or HTTP/3.0
	ContentType string `json:"content_type,omitempty"` // at most 128 bytes
	AltSvcH3    bool   `json:"alt_svc_h3,omitempty"`   // the response offers h3 in Alt-Svc
	BodyBytes   int64  `json:"body_bytes"`             // read, at most 64 KiB
}

// Values of EncDNSTLS.VerifyError: why the certificate did not verify.
const (
	VerifyUnknownAuthority = "unknown_authority" // the chain does not lead to a trusted root
	VerifyNameMismatch     = "name_mismatch"     // the certificate is not valid for the server name (or IP)
	VerifyExpired          = "expired"           // expired, or not valid yet
	VerifyInvalid          = "invalid"           // any other reason (no certificate, bad chain, ...)
)

// EncDNSTLS is the TLS session of an encrypted DNS task. The certificate
// details are reported also when the certificate did not verify (the task
// then fails with tls_failed / tls_cert_invalid and sends no query): an
// interception is a finding, and its certificate the evidence.
type EncDNSTLS struct {
	TLSInfo
	Verified    bool   `json:"verified"`
	VerifyError string `json:"verify_error,omitempty"` // a Verify* value
	// The SHA-256 of the leaf's SubjectPublicKeyInfo, which the center
	// compares across nodes, is TLSInfo.LeafSPKI (leaf_spki, as before v1.3).
}

// EDE is one Extended DNS Error (RFC 8914) of an answer.
type EDE struct {
	Code int    `json:"code"`
	Text string `json:"text,omitempty"` // at most 256 bytes
}

// EncDNSAnswer is the DNS answer of the first query.
type EncDNSAnswer struct {
	Rcode   string      `json:"rcode"`
	Flags   []string    `json:"flags"`          // the header bits that are set, lowercase, in this order: aa tc rd ra ad cd
	Answers []DNSRecord `json:"answers"`        // answer section, at most 256 records
	EDE     []EDE       `json:"ede,omitempty"`  // at most 8
	NSID    string      `json:"nsid,omitempty"` // the server identifier: printable ASCII as it is, otherwise hex; at most 128 bytes
	Padded  bool        `json:"padded,omitempty"`
	Bytes   int         `json:"bytes"` // size of the answer message (JSON API: of the body)
}

// EncDNSResult is the result of KindDoH, KindDoT and KindDoQ. HTTP is set
// for DoH only. A failed task carries the part that was measured (server,
// timing, the TLS session, the queries so far); a task that failed before
// connecting has no data, except that agents 1.3.0 and later report a
// bootstrap that failed or was refused (Server with Host and Port, Timing,
// and the bootstrap fields).
//
// BootstrapClass and BootstrapIPs (agents 1.3.0 and later) describe the
// bootstrap: the lookup of Server.Host with the node's own resolver.
// BootstrapClass is a Bootstrap* value, omitted when nothing was looked up
// (an IP literal, resolve_ip) and by older agents. BootstrapIPs are the
// addresses of that answer, sent only with BootstrapUnexpectedPublic (at most
// MaxBootstrapIPs): the resolver's addresses, never the node's, for the
// center to check against the resolver's network. The center does not show
// them. A DNS error code in the answer (NXDOMAIN, SERVFAIL, REFUSED, ...) is
// a result, not a failure: the task is ok and DNS.Rcode says it.
type EncDNSResult struct {
	Server  EncDNSServer  `json:"server"`
	Timing  EncDNSTiming  `json:"timing"`
	Queries []EncDNSQuery `json:"queries"`
	HTTP    *EncDNSHTTP   `json:"http,omitempty"`
	TLS     *EncDNSTLS    `json:"tls,omitempty"`
	DNS     *EncDNSAnswer `json:"dns,omitempty"`

	BootstrapClass string   `json:"bootstrap_class,omitempty"`
	BootstrapIPs   []string `json:"bootstrap_ips,omitempty"`
}

// NewResult returns a pointer to the zero result struct for k.
func NewResult(k Kind) (any, error) {
	switch k {
	case KindHTTP:
		return &HTTPResult{}, nil
	case KindPing:
		return &PingResult{}, nil
	case KindTCPing:
		return &TCPingResult{}, nil
	case KindPingStream, KindTCPingStream:
		return &StreamResult{}, nil
	case KindDNS:
		return &DNSResult{}, nil
	case KindTrace:
		return &TraceResult{}, nil
	case KindMTR:
		return &MTRResult{}, nil
	case KindPollution:
		return &PollutionResult{}, nil
	case KindDoH, KindDoT, KindDoQ:
		return &EncDNSResult{}, nil
	case KindTLS:
		return &TLSCheckResult{}, nil
	case KindAPI:
		return &APIResult{}, nil
	}
	return nil, fmt.Errorf("proto: unknown kind %q", k)
}
