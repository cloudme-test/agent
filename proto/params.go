package proto

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"

	"go.cloud.me/test-agent/netguard"
)

// Limits of the task parameters. Do not change without a contract change.
const (
	MaxCount            = 20
	MaxRedirects        = 5
	MaxHeaders          = 20
	MaxHeaderValueBytes = 1024
	MaxKeywords         = 10
	MaxKeywordBytes     = 100
	MaxBodyBytes        = 2 << 20
	HTTPTimeoutMs       = 30000
	DNSTimeoutMs        = 10000
	TraceTimeoutMs      = 60000
	MaxHops             = 30
	MaxQueriesPerHop    = 3
	MaxMTRRounds        = 60
	MinStreamSec        = 60
	MaxStreamSec        = 1800
	MinPingIntervalMs   = 200
	MaxPingIntervalMs   = 1000
	MaxPingSize         = 1400
	MaxTCPingTimeoutMs  = 10000
	MaxHostLen          = 253
	maxURLLen           = 2048
)

// Params is implemented by every kind-specific parameter struct.
type Params interface {
	Normalize()      // fill defaults
	Validate() error // check limits; call after Normalize
}

// ParamError reports an invalid parameter.
type ParamError struct {
	Field  string
	Reason string
}

func (e *ParamError) Error() string { return "proto: invalid " + e.Field + ": " + e.Reason }

// perr is called in well over a hundred places, and a copy of it in each made the
// router builds some 14 KB larger.
//
//go:noinline
func perr(field, format string, args ...any) error {
	return &ParamError{Field: field, Reason: fmt.Sprintf(format, args...)}
}

// Header is one custom request header.
type Header struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// HTTPParams configures an HTTP/HTTPS measurement.
type HTTPParams struct {
	URL          string   `json:"url"`
	Method       string   `json:"method"`       // GET | HEAD
	HTTPVersion  string   `json:"http_version"` // auto | 1.1 | 2 | 3
	ResolveIP    string   `json:"resolve_ip,omitempty"`
	Headers      []Header `json:"headers,omitempty"`
	MaxRedirects int      `json:"max_redirects"` // 0 = do not follow
	TimeoutMs    int      `json:"timeout_ms"`
	Keywords     []string `json:"keywords,omitempty"`
}

func (p *HTTPParams) Normalize() {
	p.Method = strings.ToUpper(strings.TrimSpace(p.Method))
	if p.Method == "" {
		p.Method = "GET"
	}
	if p.HTTPVersion == "" {
		p.HTTPVersion = "auto"
	}
	if p.TimeoutMs == 0 {
		p.TimeoutMs = HTTPTimeoutMs
	}
	for i := range p.Headers {
		p.Headers[i].Name = strings.TrimSpace(p.Headers[i].Name)
	}
}

var forbiddenHeaders = map[string]bool{
	"host": true, "content-length": true, "transfer-encoding": true, "connection": true,
	"upgrade": true, "te": true, "trailer": true, "keep-alive": true,
	"proxy-authorization": true, "proxy-connection": true,
}

func validToken(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case strings.ContainsRune("!#$%&'*+-.^_`|~", c):
		default:
			return false
		}
	}
	return true
}

func (p *HTTPParams) Validate() error {
	if len(p.URL) > maxURLLen {
		return perr("url", "longer than %d bytes", maxURLLen)
	}
	u, err := url.Parse(p.URL)
	if err != nil {
		return perr("url", "%v", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return perr("url", "scheme must be http or https")
	}
	if u.User != nil {
		return perr("url", "credentials in URL are not allowed")
	}
	if !validHost(u.Hostname()) {
		return perr("url", "invalid host %q", u.Hostname())
	}
	if p.Method != "GET" && p.Method != "HEAD" {
		return perr("method", "must be GET or HEAD")
	}
	switch p.HTTPVersion {
	case "auto", "1.1", "2", "3":
	default:
		return perr("http_version", "must be auto, 1.1, 2 or 3")
	}
	if p.ResolveIP != "" {
		if _, ok := parseIP(p.ResolveIP); !ok {
			return perr("resolve_ip", "not an IP address (IPv4-mapped IPv6 literals are not accepted)")
		}
	}
	if len(p.Headers) > MaxHeaders {
		return perr("headers", "at most %d headers", MaxHeaders)
	}
	for _, h := range p.Headers {
		if !validToken(h.Name) {
			return perr("headers", "invalid header name %q", h.Name)
		}
		if forbiddenHeaders[strings.ToLower(h.Name)] {
			return perr("headers", "header %q cannot be set", h.Name)
		}
		if len(h.Value) > MaxHeaderValueBytes {
			return perr("headers", "value of %q longer than %d bytes", h.Name, MaxHeaderValueBytes)
		}
		if strings.ContainsAny(h.Value, "\r\n\x00") {
			return perr("headers", "value of %q contains control characters", h.Name)
		}
	}
	if p.MaxRedirects < 0 || p.MaxRedirects > MaxRedirects {
		return perr("max_redirects", "must be 0..%d", MaxRedirects)
	}
	if p.TimeoutMs < 1 || p.TimeoutMs > HTTPTimeoutMs {
		return perr("timeout_ms", "must be 1..%d", HTTPTimeoutMs)
	}
	if len(p.Keywords) > MaxKeywords {
		return perr("keywords", "at most %d keywords", MaxKeywords)
	}
	for _, k := range p.Keywords {
		if k == "" || len(k) > MaxKeywordBytes {
			return perr("keywords", "each keyword must be 1..%d bytes", MaxKeywordBytes)
		}
	}
	return nil
}

// PingParams configures an ICMP ping.
type PingParams struct {
	Host       string `json:"host"`
	Count      int    `json:"count"`
	IntervalMs int    `json:"interval_ms"`
	SizeBytes  int    `json:"size_bytes"`
}

func (p *PingParams) Normalize() {
	if p.Count == 0 {
		p.Count = 4
	}
	if p.IntervalMs == 0 {
		p.IntervalMs = 1000
	}
	if p.SizeBytes == 0 {
		p.SizeBytes = 56
	}
}

func (p *PingParams) Validate() error {
	if !validHost(p.Host) {
		return perr("host", "invalid host %q", p.Host)
	}
	if p.Count < 1 || p.Count > MaxCount {
		return perr("count", "must be 1..%d", MaxCount)
	}
	if p.IntervalMs < MinPingIntervalMs || p.IntervalMs > MaxPingIntervalMs {
		return perr("interval_ms", "must be %d..%d", MinPingIntervalMs, MaxPingIntervalMs)
	}
	if p.SizeBytes < 1 || p.SizeBytes > MaxPingSize {
		return perr("size_bytes", "must be 1..%d", MaxPingSize)
	}
	return nil
}

// TCPingParams configures TCP connect timing.
type TCPingParams struct {
	Host      string `json:"host"`
	Port      int    `json:"port"`
	Count     int    `json:"count"`
	TimeoutMs int    `json:"timeout_ms"` // per attempt
}

func (p *TCPingParams) Normalize() {
	if p.Count == 0 {
		p.Count = 4
	}
	if p.TimeoutMs == 0 {
		p.TimeoutMs = 3000
	}
}

func (p *TCPingParams) Validate() error {
	if !validHost(p.Host) {
		return perr("host", "invalid host %q", p.Host)
	}
	if p.Port < 1 || p.Port > 65535 {
		return perr("port", "must be 1..65535")
	}
	if p.Count < 1 || p.Count > MaxCount {
		return perr("count", "must be 1..%d", MaxCount)
	}
	if p.TimeoutMs < 100 || p.TimeoutMs > MaxTCPingTimeoutMs {
		return perr("timeout_ms", "must be 100..%d", MaxTCPingTimeoutMs)
	}
	return nil
}

// PingStreamParams configures a continuous ping (one probe per second).
type PingStreamParams struct {
	Host        string `json:"host"`
	DurationSec int    `json:"duration_sec"`
	SizeBytes   int    `json:"size_bytes"`
}

func (p *PingStreamParams) Normalize() {
	if p.DurationSec == 0 {
		p.DurationSec = MinStreamSec
	}
	if p.SizeBytes == 0 {
		p.SizeBytes = 56
	}
}

func (p *PingStreamParams) Validate() error {
	if !validHost(p.Host) {
		return perr("host", "invalid host %q", p.Host)
	}
	if p.DurationSec < MinStreamSec || p.DurationSec > MaxStreamSec {
		return perr("duration_sec", "must be %d..%d", MinStreamSec, MaxStreamSec)
	}
	if p.SizeBytes < 1 || p.SizeBytes > MaxPingSize {
		return perr("size_bytes", "must be 1..%d", MaxPingSize)
	}
	return nil
}

// TCPingStreamParams configures a continuous TCPing (one attempt per second).
type TCPingStreamParams struct {
	Host        string `json:"host"`
	Port        int    `json:"port"`
	DurationSec int    `json:"duration_sec"`
	TimeoutMs   int    `json:"timeout_ms"`
}

func (p *TCPingStreamParams) Normalize() {
	if p.DurationSec == 0 {
		p.DurationSec = MinStreamSec
	}
	if p.TimeoutMs == 0 {
		p.TimeoutMs = 1000
	}
}

func (p *TCPingStreamParams) Validate() error {
	if !validHost(p.Host) {
		return perr("host", "invalid host %q", p.Host)
	}
	if p.Port < 1 || p.Port > 65535 {
		return perr("port", "must be 1..65535")
	}
	if p.DurationSec < MinStreamSec || p.DurationSec > MaxStreamSec {
		return perr("duration_sec", "must be %d..%d", MinStreamSec, MaxStreamSec)
	}
	if p.TimeoutMs < 100 || p.TimeoutMs > 1000 {
		return perr("timeout_ms", "must be 100..1000 for streams")
	}
	return nil
}

var dnsTypes = map[string]bool{"A": true, "AAAA": true, "CNAME": true, "MX": true, "NS": true,
	"TXT": true, "SRV": true, "PTR": true, "CAA": true, "SOA": true}

// DNSParams configures a DNS lookup. Resolver "" means the node's system
// (ISP) resolver; otherwise "ip" or "ip:port" (port 1–65535; port 0 is
// rejected).
//
// A lookup must not leak the node's private network or probe it. Name is a
// public, fully qualified domain: single-label names and names under a
// local-use suffix (netguard.HasLocalSuffix: .localhost, .local, .lan,
// .home.arpa, .internal, .corp, .home and so on) are rejected. For type PTR
// Name is instead a public IP literal (not private, loopback, link-local,
// multicast, unspecified, CGNAT, 0.0.0.0/8 or 240.0.0.0/4); reverse names
// (*.in-addr.arpa, *.ip6.arpa) are rejected. An IPv4-mapped IPv6 literal
// (::ffff:a.b.c.d) is rejected wherever an IP literal is taken (the PTR name,
// Resolver, bare or with a port), public or not.
type DNSParams struct {
	Name      string `json:"name"`
	Type      string `json:"type"`
	Resolver  string `json:"resolver,omitempty"`
	Transport string `json:"transport"` // udp | tcp
	Trace     bool   `json:"trace,omitempty"`
}

func (p *DNSParams) Normalize() {
	p.Type = strings.ToUpper(strings.TrimSpace(p.Type))
	if p.Type == "" {
		p.Type = "A"
	}
	if p.Transport == "" {
		p.Transport = "udp"
	}
}

func (p *DNSParams) Validate() error {
	if !dnsTypes[p.Type] {
		return perr("type", "unsupported record type %q", p.Type)
	}
	if p.Type == "PTR" {
		// PTR takes a public IP literal only. Reverse names (*.in-addr.arpa,
		// *.ip6.arpa) are rejected because they could name a private address
		// without being an IP literal that the checks below can classify.
		ip, ok := parseIP(p.Name)
		if !ok {
			return perr("name", "PTR needs a plain IP address, not a name or an IPv4-mapped IPv6 literal")
		}
		if !isPublicIP(ip) {
			return perr("name", "PTR address %q is not a public IP", p.Name)
		}
	} else if err := validPublicName(p.Name); err != nil {
		return err
	}
	if p.Resolver != "" {
		if _, ok := parseIP(p.Resolver); !ok {
			ap, err := netip.ParseAddrPort(p.Resolver)
			// The bare form went through parseIP; the ip:port form has to
			// apply the same two rules (no zone, no IPv4-mapped literal), and
			// port 0 is no port a resolver listens on (the agent's dialer
			// refuses it, so the task could only fail).
			if err != nil || ap.Addr().Zone() != "" || ap.Addr().Is4In6() || ap.Port() == 0 {
				return perr("resolver", "must be ip or ip:port (IPv4-mapped IPv6 addresses and port 0 are not accepted)")
			}
		}
	}
	if p.Transport != "udp" && p.Transport != "tcp" {
		return perr("transport", "must be udp or tcp")
	}
	if p.Trace && p.Resolver != "" {
		return perr("trace", "trace starts at the root servers and cannot use a resolver")
	}
	return nil
}

func normalizeTraceProto(proto *string, port *int) {
	if *proto == "" {
		*proto = "icmp"
	}
	switch *proto {
	case "icmp":
		*port = 0
	case "udp":
		if *port == 0 {
			*port = 33434
		}
	case "tcp":
		if *port == 0 {
			*port = 80
		}
	}
}

func validateTraceProto(proto string, port, maxHops int) error {
	switch proto {
	case "icmp", "udp", "tcp":
	default:
		return perr("protocol", "must be icmp, udp or tcp")
	}
	if proto != "icmp" && (port < 1 || port > 65535) {
		return perr("port", "must be 1..65535")
	}
	if maxHops < 1 || maxHops > MaxHops {
		return perr("max_hops", "must be 1..%d", MaxHops)
	}
	return nil
}

// TraceParams configures a traceroute.
type TraceParams struct {
	Host     string `json:"host"`
	Protocol string `json:"protocol"` // icmp | udp | tcp
	Port     int    `json:"port"`
	MaxHops  int    `json:"max_hops"`
	Queries  int    `json:"queries"` // probes per hop
}

func (p *TraceParams) Normalize() {
	normalizeTraceProto(&p.Protocol, &p.Port)
	if p.MaxHops == 0 {
		p.MaxHops = MaxHops
	}
	if p.Queries == 0 {
		p.Queries = MaxQueriesPerHop
	}
}

func (p *TraceParams) Validate() error {
	if !validHost(p.Host) {
		return perr("host", "invalid host %q", p.Host)
	}
	if err := validateTraceProto(p.Protocol, p.Port, p.MaxHops); err != nil {
		return err
	}
	if p.Queries < 1 || p.Queries > MaxQueriesPerHop {
		return perr("queries", "must be 1..%d", MaxQueriesPerHop)
	}
	return nil
}

// MTRParams configures an MTR run (one probe per hop per round).
type MTRParams struct {
	Host     string `json:"host"`
	Protocol string `json:"protocol"`
	Port     int    `json:"port"`
	MaxHops  int    `json:"max_hops"`
	Rounds   int    `json:"rounds"`
}

func (p *MTRParams) Normalize() {
	normalizeTraceProto(&p.Protocol, &p.Port)
	if p.MaxHops == 0 {
		p.MaxHops = MaxHops
	}
	if p.Rounds == 0 {
		p.Rounds = 10
	}
}

func (p *MTRParams) Validate() error {
	if !validHost(p.Host) {
		return perr("host", "invalid host %q", p.Host)
	}
	if err := validateTraceProto(p.Protocol, p.Port, p.MaxHops); err != nil {
		return err
	}
	if p.Rounds < 1 || p.Rounds > MaxMTRRounds {
		return perr("rounds", "must be 1..%d", MaxMTRRounds)
	}
	return nil
}

// PollutionParams sends a DNS query to ProbeIP, an address that runs no DNS
// service. Any answer means an on-path device injected it. ProbeIP must be a
// public IP and Name a public, fully qualified domain, with the same rules as
// DNSParams, so the probe cannot be aimed at the node's own network.
type PollutionParams struct {
	ProbeIP string `json:"probe_ip"`
	Name    string `json:"name"`
	Type    string `json:"type"` // A | AAAA
}

func (p *PollutionParams) Normalize() {
	p.Type = strings.ToUpper(strings.TrimSpace(p.Type))
	if p.Type == "" {
		p.Type = "A"
	}
}

func (p *PollutionParams) Validate() error {
	ip, ok := parseIP(p.ProbeIP)
	if !ok {
		return perr("probe_ip", "not an IP address (IPv4-mapped IPv6 literals are not accepted)")
	}
	if !isPublicIP(ip) {
		return perr("probe_ip", "%q is not a public IP", p.ProbeIP)
	}
	if err := validPublicName(p.Name); err != nil {
		return err
	}
	if p.Type != "A" && p.Type != "AAAA" {
		return perr("type", "must be A or AAAA")
	}
	return nil
}

// Limits of the encrypted DNS kinds (KindDoH, KindDoT).
const (
	MaxEncCount       = 5     // queries on one connection
	DefaultEncCount   = 2     // the first (with the handshakes) and one on the open connection
	EncTimeoutMs      = 10000 // default task timeout
	MinEncTimeoutMs   = 1000
	MaxEncTimeoutMs   = 15000 // routers do TLS slowly: 5 s more than a DNS task
	DefaultDoTPort    = 853
	DefaultDoHPath    = "/dns-query"
	dohTemplateSuffix = "{?dns}" // RFC 8484 URI template variable, dropped
)

// encDNSTypes are the record types of the encrypted DNS kinds: the DNS kind's
// and four more (HTTPS, SVCB, DS, DNSKEY).
var encDNSTypes = map[string]bool{"A": true, "AAAA": true, "CNAME": true, "MX": true, "NS": true,
	"TXT": true, "SRV": true, "PTR": true, "CAA": true, "SOA": true,
	"HTTPS": true, "SVCB": true, "DS": true, "DNSKEY": true}

// EncQuery is the DNS question of the encrypted DNS kinds, embedded in
// DoHParams and DoTParams (its fields sit at the top level of their JSON).
//
// Name follows the rules of DNSParams.Name: a public, fully qualified domain
// (no single label, no local-use suffix), or for type PTR a public IP literal
// (no reverse names). The agent sends Count queries for the same question on
// one connection, one after the other: the first includes the connection and
// TLS handshakes (EncDNSResult.Queries[0]), the others reuse the connection.
//
// DO and CD set the DNSSEC OK bit and the Checking Disabled bit; NSID asks for
// the server's identifier (RFC 5001); Padding pads the query to a multiple of
// 128 bytes (RFC 7830, RFC 8467). All four are off by default (the web tool
// turns NSID and padding on). TimeoutMs bounds the whole task, every query
// included.
type EncQuery struct {
	Name      string `json:"name"`
	Type      string `json:"type"`
	Count     int    `json:"count"`
	DO        bool   `json:"do,omitempty"`
	CD        bool   `json:"cd,omitempty"`
	NSID      bool   `json:"nsid,omitempty"`
	Padding   bool   `json:"padding,omitempty"`
	TimeoutMs int    `json:"timeout_ms"`
}

func (q *EncQuery) normalize() {
	q.Type = strings.ToUpper(strings.TrimSpace(q.Type))
	if q.Type == "" {
		q.Type = "A"
	}
	if q.Count == 0 {
		q.Count = DefaultEncCount
	}
	if q.TimeoutMs == 0 {
		q.TimeoutMs = EncTimeoutMs
	}
}

func (q *EncQuery) validate() error {
	if !encDNSTypes[q.Type] {
		return perr("type", "unsupported record type %q", q.Type)
	}
	if q.Type == "PTR" {
		ip, ok := parseIP(q.Name)
		if !ok {
			return perr("name", "PTR needs a plain IP address, not a name or an IPv4-mapped IPv6 literal")
		}
		if !isPublicIP(ip) {
			return perr("name", "PTR address %q is not a public IP", q.Name)
		}
	} else if err := validPublicName(q.Name); err != nil {
		return err
	}
	if q.Count < 1 || q.Count > MaxEncCount {
		return perr("count", "must be 1..%d", MaxEncCount)
	}
	if q.TimeoutMs < MinEncTimeoutMs || q.TimeoutMs > MaxEncTimeoutMs {
		return perr("timeout_ms", "must be %d..%d", MinEncTimeoutMs, MaxEncTimeoutMs)
	}
	return nil
}

// DoHParams configures a DNS over HTTPS query (KindDoH). URL is the target:
// the resolver's https URL. An RFC 8484 template suffix "{?dns}" is dropped,
// and an empty path (or "/") becomes DefaultDoHPath. The URL must not carry
// credentials (user:password@), a fragment or a scheme other than https; its
// query string is kept (the agent sets the dns= parameter itself for GET, and
// name=, type=, do=, cd= for the JSON API, replacing values of the same name).
//
// Method: "post" (application/dns-message in the body, the default), "get"
// (?dns= base64url, message ID 0) or "json" (the application/dns-json API
// some resolvers offer: GET ?name=&type=&do=&cd=; no EDNS options, so NSID
// and padding do not apply). HTTPVersion: auto, 1.1, 2 or 3 (3 needs the
// http3 capability). ResolveIP connects to this address instead of resolving
// the URL's host. Redirects are never followed: a 3xx is the answer.
type DoHParams struct {
	URL         string `json:"url"`
	Method      string `json:"method"`       // post | get | json
	HTTPVersion string `json:"http_version"` // auto | 1.1 | 2 | 3
	ResolveIP   string `json:"resolve_ip,omitempty"`
	EncQuery
}

func (p *DoHParams) Normalize() {
	p.URL = strings.TrimSpace(p.URL)
	p.URL = strings.TrimSuffix(p.URL, dohTemplateSuffix)
	if u, err := url.Parse(p.URL); err == nil && u.Scheme != "" && u.Host != "" && (u.Path == "" || u.Path == "/") && u.RawPath == "" {
		u.Path = DefaultDoHPath
		p.URL = u.String()
	}
	p.Method = strings.ToLower(strings.TrimSpace(p.Method))
	if p.Method == "" {
		p.Method = "post"
	}
	if p.HTTPVersion == "" {
		p.HTTPVersion = "auto"
	}
	p.EncQuery.normalize()
}

func (p *DoHParams) Validate() error {
	if len(p.URL) > maxURLLen {
		return perr("url", "longer than %d bytes", maxURLLen)
	}
	u, err := url.Parse(p.URL)
	if err != nil {
		return perr("url", "%v", err)
	}
	if u.Scheme != "https" {
		return perr("url", "scheme must be https")
	}
	if u.User != nil {
		return perr("url", "credentials in URL are not allowed")
	}
	if u.Fragment != "" || strings.Contains(p.URL, "#") {
		return perr("url", "a fragment is not allowed")
	}
	if !validHost(u.Hostname()) {
		return perr("url", "invalid host %q", u.Hostname())
	}
	if ps := u.Port(); ps != "" {
		if n, err := strconv.Atoi(ps); err != nil || n < 1 || n > 65535 {
			return perr("url", "port %q is outside 1-65535", ps)
		}
	}
	switch p.Method {
	case "post", "get", "json":
	default:
		return perr("method", "must be post, get or json")
	}
	switch p.HTTPVersion {
	case "auto", "1.1", "2", "3":
	default:
		return perr("http_version", "must be auto, 1.1, 2 or 3")
	}
	if p.ResolveIP != "" {
		if _, ok := parseIP(p.ResolveIP); !ok {
			return perr("resolve_ip", "not an IP address (IPv4-mapped IPv6 literals are not accepted)")
		}
	}
	return p.EncQuery.validate()
}

// DoTParams configures a DNS over TLS query (KindDoT), and a DNS over QUIC
// query (KindDoQ: the same fields, over QUIC on UDP with ALPN "doq"). Host (an
// IP literal or a domain) and Port (default DefaultDoTPort, 853 for both) come
// from the target "host[:port]". TLSName is the name sent as SNI and checked
// against the certificate; empty means Host when Host is a domain, and for an
// IP literal no SNI and a check against the certificate's IP addresses.
type DoTParams struct {
	Host    string `json:"host"`
	Port    int    `json:"port"`
	TLSName string `json:"tls_name,omitempty"`
	EncQuery
}

func (p *DoTParams) Normalize() {
	if p.Port == 0 {
		p.Port = DefaultDoTPort
	}
	p.TLSName = strings.TrimSpace(p.TLSName)
	p.EncQuery.normalize()
}

func (p *DoTParams) Validate() error {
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
	return p.EncQuery.validate()
}

// NewParams returns a pointer to the zero parameter struct for k.
func NewParams(k Kind) (Params, error) {
	switch k {
	case KindHTTP:
		return &HTTPParams{}, nil
	case KindPing:
		return &PingParams{}, nil
	case KindTCPing:
		return &TCPingParams{}, nil
	case KindPingStream:
		return &PingStreamParams{}, nil
	case KindTCPingStream:
		return &TCPingStreamParams{}, nil
	case KindDNS:
		return &DNSParams{}, nil
	case KindTrace:
		return &TraceParams{}, nil
	case KindMTR:
		return &MTRParams{}, nil
	case KindPollution:
		return &PollutionParams{}, nil
	case KindDoH:
		return &DoHParams{}, nil
	case KindDoT, KindDoQ:
		return &DoTParams{}, nil
	case KindTLS:
		return &TLSParams{}, nil
	case KindAPI:
		return &APIParams{}, nil
	}
	return nil, fmt.Errorf("proto: unknown kind %q", k)
}

// ParamsFor decodes raw (unknown fields rejected), fills the target when it is
// not empty, applies defaults and validates. Domains must already be ASCII.
// The errors of a Confidential kind repeat nothing of raw.
func ParamsFor(k Kind, target string, raw json.RawMessage) (Params, error) {
	p, err := NewParams(k)
	if err != nil {
		return nil, err
	}
	if len(raw) > 0 && string(raw) != "null" {
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if err := dec.Decode(p); err != nil {
			if k.Confidential() {
				return nil, perr("params", "not a JSON object with the fields of kind %s", k)
			}
			return nil, fmt.Errorf("proto: decode %s params: %w", k, err)
		}
		// Exactly one JSON value: anything after it (other than whitespace) is rejected.
		if err := dec.Decode(&struct{}{}); err != io.EOF {
			return nil, perr("params", "trailing data after JSON object")
		}
	}
	if target != "" {
		setTarget(p, target)
	}
	p.Normalize()
	if err := p.Validate(); err != nil {
		return nil, err
	}
	return p, nil
}

func setTarget(p Params, target string) {
	host, port := splitTarget(target)
	switch v := p.(type) {
	case *HTTPParams:
		t := strings.TrimSpace(target)
		if !strings.Contains(t, "://") {
			t = "https://" + t
		}
		v.URL = t
	case *DoHParams:
		t := strings.TrimSpace(target)
		if !strings.Contains(t, "://") {
			t = "https://" + t
		}
		v.URL = t
	case *APIParams:
		t := strings.TrimSpace(target)
		if !strings.Contains(t, "://") {
			t = "https://" + t
		}
		v.URL = t
	case *DoTParams:
		v.Host = host
		if v.Port == 0 {
			v.Port = port
		}
	case *TLSParams:
		v.Host = host
		if v.Port == 0 {
			v.Port = port
		}
	case *DNSParams:
		v.Name = host
	case *PollutionParams:
		v.Name = host
	case *PingParams:
		v.Host = host
	case *PingStreamParams:
		v.Host = host
	case *TraceParams:
		v.Host = host
	case *MTRParams:
		v.Host = host
	case *TCPingParams:
		v.Host = host
		if v.Port == 0 {
			v.Port = port
		}
	case *TCPingStreamParams:
		v.Host = host
		if v.Port == 0 {
			v.Port = port
		}
	}
}

// splitTarget extracts the host (and port, if present) from a URL, host:port,
// [v6]:port, bare v6 address or bare host.
func splitTarget(s string) (host string, port int) {
	s = strings.TrimSpace(s)
	if strings.Contains(s, "://") {
		if u, err := url.Parse(s); err == nil {
			port, _ = strconv.Atoi(u.Port())
			return u.Hostname(), port
		}
		return s, 0
	}
	if i := strings.IndexByte(s, '/'); i >= 0 {
		s = s[:i]
	}
	if h, p, err := net.SplitHostPort(s); err == nil {
		port, _ = strconv.Atoi(p)
		return h, port
	}
	return strings.Trim(s, "[]"), 0
}

// ValidHost reports whether h is a host a task can name: a domain in ASCII or an
// IP address, IPv6 without brackets.
func ValidHost(h string) bool { return validHost(h) }

func validHost(h string) bool {
	if h == "" || len(h) > MaxHostLen {
		return false
	}
	if _, ok := parseIP(h); ok {
		return true
	}
	return validDomain(h)
}

// nonPublic4 are IPv4 ranges that the netip predicates in isPublicIP do not
// cover: carrier-grade NAT (RFC 6598), "this network" 0.0.0.0/8 and the reserved
// 240.0.0.0/4, which contains the limited broadcast address 255.255.255.255 -
// a UDP query sent there would reach every host on the node's LAN.
var nonPublic4 = []netip.Prefix{
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("240.0.0.0/4"),
}

// isPublicIP reports whether a is a unicast address that is routed on the public
// internet: not loopback, private (RFC 1918 and IPv6 ULA), link-local, multicast,
// unspecified, in 100.64.0.0/10, 0.0.0.0/8 or 240.0.0.0/4 (which includes
// 255.255.255.255). IPv4-mapped IPv6 addresses (::ffff:a.b.c.d) are judged as
// the IPv4 address they carry; parseIP already refuses them as literals, so the
// Unmap here is defence in depth. Documentation ranges are not excluded. The
// node-side guard (agent/netguard) is stricter; this check keeps obviously
// local targets out of DNS and pollution tasks at the center already.
func isPublicIP(a netip.Addr) bool {
	a = a.Unmap()
	switch {
	case !a.IsValid(), a.IsUnspecified(), a.IsLoopback(), a.IsPrivate(),
		a.IsLinkLocalUnicast(), a.IsMulticast():
		return false
	}
	for _, p := range nonPublic4 {
		if p.Contains(a) {
			return false
		}
	}
	return true
}

// validPublicName checks that name is a domain a public resolver can answer:
// a valid domain with at least two labels that is not under a local-use suffix.
// Case and one trailing dot are ignored.
func validPublicName(name string) error {
	if !validDomain(name) {
		return perr("name", "invalid domain %q", name)
	}
	d := strings.ToLower(strings.TrimSuffix(name, "."))
	if !strings.Contains(d, ".") {
		return perr("name", "single-label name %q is not allowed", name)
	}
	if netguard.HasLocalSuffix(d) { // the list the node's probes refuse as targets too
		return perr("name", "local name %q is not allowed", name)
	}
	return nil
}

// parseIP parses a plain IP literal; it is the one place where params accept
// one. Two forms are refused, and the caller reports them like any other
// malformed address:
//   - an address with a zone ("fe80::1%eth0"): a zone names a local interface
//     and has no meaning for a probe target chosen by the center;
//   - an IPv4-mapped IPv6 address ("::ffff:a.b.c.d", also in hex notation, public
//     or not): the center never produces one, and a stack may treat it as the
//     IPv4 address it carries, which would let a target slip past a check that
//     only knows the IPv6 form.
//
// The ip:port resolver form of DNSParams is parsed with netip.ParseAddrPort and
// applies the same two rules itself.
func parseIP(s string) (netip.Addr, bool) {
	a, err := netip.ParseAddr(s)
	if err != nil || a.Zone() != "" || a.Is4In6() {
		return netip.Addr{}, false
	}
	return a, true
}

func validDomain(d string) bool {
	d = strings.TrimSuffix(d, ".")
	if d == "" || len(d) > MaxHostLen {
		return false
	}
	labels := strings.Split(d, ".")
	// A real TLD is never numeric. A last label that is all digits or starts
	// with 0x is read by getaddrinfo as a numeric IPv4 form (127.1,
	// 2130706433, 0x7f.0.0.1, 0177.0.0.1), so such names are not domains.
	if last := labels[len(labels)-1]; allDigits(last) || strings.HasPrefix(strings.ToLower(last), "0x") {
		return false
	}
	for _, label := range labels {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
				return false
			}
		}
	}
	return true
}

// allDigits reports whether s is non-empty and made only of ASCII digits.
func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
