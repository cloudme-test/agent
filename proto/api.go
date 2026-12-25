package proto

import (
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// KindAPI calls an HTTP API: a request with a method, headers and a body of the
// caller's, and checks of the answer that the agent makes itself (agents 2.1.0
// and later). Its target is the URL. It runs on official nodes only
// (OfficialOnlyKinds), and its requests and answers may hold passwords and
// personal data (Confidential).
//
// The methods come in two classes. The read methods (GET, HEAD, OPTIONS) go to
// any target the http kind may test. The write methods (POST, PUT, PATCH,
// DELETE; APIWriteMethod) can change something on the server, so the center
// sends them only to a domain whose owner asked for the test, and the agent
// sends each at most once: only over https with a certificate that is valid for
// the host, to the address the name resolves to, never on to a redirect, and
// never from a task that is not fresh (APIParams.Once).
const KindAPI Kind = "api"

// CapAPI says the agent can run KindAPI: only builds with the http3 tag (the
// server builds) have it. It is the version and build gate of the kind through
// RequiredCapabilities.
const CapAPI Capability = "api"

// CodeStaleTask refuses a task that may run only once (APIParams.Once) and is
// not fresh: issued more than MaxOnceAgeMs ago, or before this agent process
// was connected for the first time (or within 2 s after that, because clocks
// differ), or while the agent does not know the center's time. The result is
// rejected. It does not mean that nothing was sent for the task: the copy
// refused may follow one that ran before the agent restarted. So the center must
// not send the task again anywhere, and must not tell its owner that no request
// was made.
const CodeStaleTask ErrorCode = "stale_task"

// MaxOnceAgeMs is how old, by the center's time, a task that may run only once
// can be when the agent starts it.
const MaxOnceAgeMs = 15000

// Limits of KindAPI. The variables of APIParams are counted as written, not as
// replaced.
const (
	MaxAPIHeaderNameBytes = 256
	MaxAPIBodyBytes       = 16 << 10
	MaxAPIChecks          = 10
	MaxAPICheckNameBytes  = 256
	MaxAPICheckWantBytes  = 1024
	MaxAPIActualBytes     = 256  // APICheckResult.Actual
	MaxAPIExcerptBytes    = 4096 // APIResult.Excerpt
	MaxAPIRedirectExcept  = 50   // APIParams.RedirectExcept
	MaxAPIPathSteps       = 16   // ParseJSONPath
	MinAPITimeoutMs       = 1000
	MaxAPITimeoutMs       = 30000
	DefaultAPITimeoutMs   = 10000
)

// apiHeadersNotSet are the headers a request of KindAPI cannot set, besides
// forbiddenHeaders (Host and the ones that say where a request ends or what
// becomes of its connection). Expect makes a server or a proxy answer before
// the body, and some of them lose count of the request over it. From the others
// on, proxies and frameworks take another host or path than the request's, while
// what may be tested was decided for the host in the URL.
var apiHeadersNotSet = map[string]bool{"expect": true, "x-cloudme-test": true,
	"forwarded": true, "x-forwarded-host": true, "x-forwarded-server": true, "x-forwarded-uri": true, "x-host": true,
	"x-original-host": true, "x-original-url": true, "x-rewrite-url": true}

// apiMethodOverrides are names by which some servers take a request for one with
// another method, as headers and as query parameters. A read method cannot carry
// them: it would be a write that has passed none of the rules for one.
var apiMethodOverrides = map[string]bool{"x-http-method-override": true, "x-http-method": true, "x-method-override": true}

// HeaderForm is the name of a header as it is compared here: in lower case, with
// - for every character that is no letter or digit. Servers that hand headers on
// as variables (CGI and what came after it) make one of many of them, and not
// all the same ones.
func HeaderForm(name string) string {
	b := []byte(name)
	for i, c := range b {
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
		case c >= 'A' && c <= 'Z':
			b[i] = c + 'a' - 'A'
		default:
			b[i] = '-'
		}
	}
	return string(b)
}

// QueryNamesMethod reports whether a query has a parameter by which servers take
// the request for one with another method: _method, in any case, escaped or not,
// alone or as a list (_method[]), and also in the spellings PHP turns into it
// (".method", " _method"), or one of the names that are otherwise headers.
func QueryNamesMethod(rawQuery string) bool {
	for pair := range strings.FieldsFuncSeq(rawQuery, func(r rune) bool { return r == '&' || r == ';' }) {
		name, _, _ := strings.Cut(pair, "=")
		if un, err := url.QueryUnescape(name); err == nil {
			name = un
		}
		name, _, _ = strings.Cut(strings.TrimLeft(name, " "), "[")
		name, _, _ = strings.Cut(name, "\x00")
		name = strings.TrimSpace(name)
		if strings.ToLower(strings.NewReplacer(".", "_", " ", "_").Replace(name)) == "_method" || apiMethodOverrides[HeaderForm(name)] {
			return true
		}
	}
	return false
}

// APITestHeader is the header that names the test in a request with a write
// method. The agent sets it; a task cannot.
const APITestHeader = "X-CloudMe-Test"

// Types of APICheck.
const (
	APICheckStatus = "status" // the status code
	APICheckTime   = "time"   // the total time, redirects included
	APICheckHeader = "header" // a response header
	APICheckBody   = "body"   // the text of the body
	APICheckJSON   = "json"   // one value of a JSON body
)

// Operators of APICheck.
const (
	APIOpIn          = "in"
	APIOpLte         = "lte"
	APIOpExists      = "exists"
	APIOpEq          = "eq"
	APIOpNe          = "ne"
	APIOpContains    = "contains"
	APIOpNotContains = "not_contains"
	APIOpGt          = "gt"
	APIOpLt          = "lt"
)

// Values of APICheckResult.Reason: why a check failed when it is not simply
// that the value is another one.
const (
	APIReasonMissing    = "missing"     // no such header, no such value in the JSON body
	APIReasonNotJSON    = "not_json"    // the body is not JSON
	APIReasonTruncated  = "truncated"   // the body is longer than MaxBodyBytes: what the rest says is not known
	APIReasonEncoded    = "encoded"     // the body came compressed (Content-Encoding), so its text is not known
	APIReasonNotNumber  = "not_number"  // gt or lt on a value that is not a number
	APIReasonNoResponse = "no_response" // there was no response, or its body broke off
)

// apiOps lists the operators each type of check takes.
var apiOps = map[string][]string{
	APICheckStatus: {APIOpIn},
	APICheckTime:   {APIOpLte},
	APICheckHeader: {APIOpExists, APIOpEq, APIOpContains},
	APICheckBody:   {APIOpContains, APIOpNotContains},
	APICheckJSON:   {APIOpExists, APIOpEq, APIOpNe, APIOpContains, APIOpGt, APIOpLt},
}

// APIWriteMethod reports whether method (in upper case) is a write method.
func APIWriteMethod(method string) bool {
	switch method {
	case "POST", "PUT", "PATCH", "DELETE":
		return true
	}
	return false
}

// Confidential reports whether tasks and results of k may hold secrets: what
// they contain never goes into a log or an error text, neither here nor at the
// center.
func (k Kind) Confidential() bool { return k == KindAPI }

// APIParams configures KindAPI.
//
// Two variables may stand in header values, in the body and in the query of
// the URL, and the agent replaces them: {{$uuid}} by a random UUID, the same
// everywhere in one request and another one on every node, and {{$timestamp}}
// by the Unix time in seconds. Everything else in braces is sent as it is.
//
// The request asks for an uncompressed answer (Accept-Encoding: identity)
// unless Headers has an Accept-Encoding of its own. The headers that say where a
// request goes or where it ends (Host, Content-Length, Transfer-Encoding,
// Connection, Upgrade and the others the http kind refuses, Expect, Forwarded,
// X-Forwarded-Host and their like) cannot be set, nor can Range ask for more
// than one range. A read method cannot name another method, in a header or in
// the query (QueryNamesMethod).
//
// The User-Agent is the agent's own. On a read method one in Headers is added
// after it, as the http kind does. A write method takes none, and carries
// APITestHeader with the test's ID.
//
// Once and IssuedAtMs belong to the center, which sets them on every task with
// a write method: such a task is refused unless it is fresh (CodeStaleTask), so
// that a copy of it that arrives late, or after the agent has restarted and
// forgotten what it ran, is not a second request. IssuedAtMs is the center's
// time of the first copy; every later copy repeats it.
type APIParams struct {
	URL          string   `json:"url"`
	Method       string   `json:"method"`       // GET | HEAD | OPTIONS | POST | PUT | PATCH | DELETE
	HTTPVersion  string   `json:"http_version"` // auto | 1.1 | 2 | 3
	ResolveIP    string   `json:"resolve_ip,omitempty"`
	Headers      []Header `json:"headers,omitempty"` // credentials included: the center turns them into headers
	Body         string   `json:"body,omitempty"`
	MaxRedirects int      `json:"max_redirects"` // 0 = do not follow
	// RedirectWithin is where redirects may lead, required with MaxRedirects > 0
	// and set by the center: ".example.com" is that name and every name below it,
	// a name without a dot in front or an IP address (IPv6 without brackets) is
	// this one host. In lower case and ASCII, without a dot at the end or a port.
	RedirectWithin string `json:"redirect_within,omitempty"`
	// RedirectExcept are hosts within RedirectWithin that redirects may not lead to,
	// each with every name below it: their owners want no tests. At most
	// MaxAPIRedirectExcept, in the form of a RedirectWithin without a dot in front.
	RedirectExcept []string   `json:"redirect_except,omitempty"`
	TimeoutMs      int        `json:"timeout_ms"`
	Checks         []APICheck `json:"checks,omitempty"`  // none: the status is 200 to 399
	Capture        bool       `json:"capture,omitempty"` // report the beginning of the body (APIResult.Excerpt)
	Once           bool       `json:"once,omitempty"`
	IssuedAtMs     int64      `json:"issued_at_ms,omitempty"`
}

// APICheck is one check of the answer.
//
//	status  in                         Want: codes and ranges, "200,201,300-399"
//	time    lte                        Want: milliseconds
//	header  exists, eq, contains       Name: the header, in any case; one of its values is enough
//	body    contains, not_contains     Want: a piece of text
//	json    exists, eq, ne, contains,  Name: the path of a value (ParseJSONPath)
//	        gt, lt
//
// A value of a JSON body is compared as text: a string by its content,
// everything else as it is written in the body without spaces around its parts
// (true, null, [1,2]). Numbers are also equal when they are the same number (1
// and 1.0). gt and lt need a number on both sides and compare exactly.
type APICheck struct {
	Type string `json:"type"`
	Name string `json:"name,omitempty"`
	Op   string `json:"op"`
	Want string `json:"want,omitempty"`
}

// APIResult is the result of KindAPI. A task whose request was answered is ok
// also when a check failed. HTTP is what the http kind reports, except that its
// URLs have no query and that the title and keywords are left out.
//
// Checks has one entry for each check of the task's normalized parameters, in
// their order. Sent says that the request went out to its last byte (after a
// redirect: the last request). A write that failed with Sent true may have had
// its effect on the server; one with Sent false has not been sent whole, though
// the server may have seen a part of it. A result without data says nothing
// about it: the request may have been sent.
//
// Excerpt is the beginning of the body when the task asked for it: at most
// MaxAPIExcerptBytes of text, empty when the body is not UTF-8 text, came
// compressed, or came from another host than the URL's after a redirect.
//
// A redirect that leads out of APIParams.RedirectWithin, to one of
// APIParams.RedirectExcept or a name below one, or from https to http,
// is not followed: the redirect itself is the answer, which the checks judge,
// and RedirectOutside names the host it leads to (at most MaxHostLen bytes,
// lower case, ASCII).
type APIResult struct {
	HTTP    HTTPResult       `json:"http"`
	Checks  []APICheckResult `json:"checks"`
	Sent    bool             `json:"sent"`
	Excerpt string           `json:"excerpt,omitempty"`
	// RedirectOutside is the host of a redirect that was not followed.
	RedirectOutside string `json:"redirect_outside,omitempty"`
}

// APICheckResult is the outcome of one check. Actual is the value found, at
// most MaxAPIActualBytes of it (Cut: there was more); a check of the body has
// none.
type APICheckResult struct {
	OK     bool   `json:"ok"`
	Actual string `json:"actual,omitempty"`
	Cut    bool   `json:"cut,omitempty"`
	Reason string `json:"reason,omitempty"`
}

func (p *APIParams) Normalize() {
	p.Method = strings.ToUpper(strings.TrimSpace(p.Method))
	if p.Method == "" {
		p.Method = "GET"
	}
	if p.HTTPVersion == "" {
		p.HTTPVersion = "auto"
	}
	if p.TimeoutMs == 0 {
		p.TimeoutMs = DefaultAPITimeoutMs
	}
	for i := range p.Headers {
		p.Headers[i].Name = strings.TrimSpace(p.Headers[i].Name)
	}
	if len(p.Checks) == 0 {
		p.Checks = []APICheck{{Type: APICheckStatus, Op: APIOpIn, Want: "200-399"}}
	}
}

// Validate checks every rule of the kind. Its errors never repeat a value of
// the request (Confidential): they name the field, and an entry of a list by
// its place.
func (p *APIParams) Validate() error {
	write := APIWriteMethod(p.Method)
	switch {
	case write, p.Method == "GET", p.Method == "HEAD", p.Method == "OPTIONS":
	default:
		return perr("method", "must be GET, HEAD, OPTIONS, POST, PUT, PATCH or DELETE")
	}
	if err := p.validateURL(write); err != nil {
		return err
	}
	switch p.HTTPVersion {
	case "auto", "1.1", "2", "3":
	default:
		return perr("http_version", "must be auto, 1.1, 2 or 3")
	}
	if p.ResolveIP != "" {
		if write {
			return perr("resolve_ip", "a write method goes to the address of its host only")
		}
		if _, ok := parseIP(p.ResolveIP); !ok {
			return perr("resolve_ip", "not an IP address (IPv4-mapped IPv6 literals are not accepted)")
		}
	}
	if err := p.validateHeaders(write); err != nil {
		return err
	}
	if p.Body != "" && !write {
		return perr("body", "only a write method takes a body")
	}
	if len(p.Body) > MaxAPIBodyBytes {
		return perr("body", "longer than %d bytes", MaxAPIBodyBytes)
	}
	if write && p.MaxRedirects != 0 {
		return perr("max_redirects", "a write method never follows a redirect")
	}
	if p.MaxRedirects < 0 || p.MaxRedirects > MaxRedirects {
		return perr("max_redirects", "must be 0..%d", MaxRedirects)
	}
	if p.MaxRedirects > 0 && p.RedirectWithin == "" {
		return perr("redirect_within", "must be set when redirects are followed")
	}
	if p.RedirectWithin != "" {
		if !validWithin(p.RedirectWithin) {
			return perr("redirect_within", "must be a host, or a domain with a dot in front")
		}
		if u, err := url.Parse(p.URL); err != nil || !HostWithin(u.Hostname(), p.RedirectWithin) {
			return perr("redirect_within", "does not hold the host of the url")
		}
	}
	if err := p.validateExcept(); err != nil {
		return err
	}
	if p.TimeoutMs < MinAPITimeoutMs || p.TimeoutMs > MaxAPITimeoutMs {
		return perr("timeout_ms", "must be %d..%d", MinAPITimeoutMs, MaxAPITimeoutMs)
	}
	if len(p.Checks) == 0 || len(p.Checks) > MaxAPIChecks {
		return perr("checks", "must be 1 to %d checks", MaxAPIChecks)
	}
	for i, c := range p.Checks {
		if reason := c.problem(); reason != "" {
			return perr("checks", "check %d: %s", i+1, reason)
		}
	}
	if write && !p.Once {
		return perr("once", "must be set for a write method")
	}
	if p.IssuedAtMs < 0 || p.Once && p.IssuedAtMs == 0 {
		return perr("issued_at_ms", "must be the time the task was issued")
	}
	return nil
}

func (p *APIParams) validateExcept() error {
	if len(p.RedirectExcept) > MaxAPIRedirectExcept {
		return perr("redirect_except", "at most %d names", MaxAPIRedirectExcept)
	}
	for i, name := range p.RedirectExcept {
		if !validWithin(name) || name[0] == '.' {
			return perr("redirect_except", "name %d: must be a host", i+1)
		}
		if !HostWithin(name, p.RedirectWithin) {
			return perr("redirect_except", "name %d: does not lie in redirect_within", i+1)
		}
	}
	// A task for a host whose owner wants no tests has no business here at all.
	if u, err := url.Parse(p.URL); err != nil || excepted(u.Hostname(), p.RedirectExcept) {
		return perr("redirect_except", "holds the host of the url")
	}
	return nil
}

// excepted reports whether host is one of names or lies below one.
func excepted(host string, names []string) bool {
	return slices.ContainsFunc(names, func(n string) bool { return HostWithin(host, n) || HostWithin(host, "."+n) })
}

// RedirectAllowed reports whether a redirect may lead to host: it lies in within
// (APIParams.RedirectWithin) and is none of except (APIParams.RedirectExcept).
func RedirectAllowed(host, within string, except []string) bool {
	return HostWithin(host, within) && !excepted(host, except)
}

// validWithin reports whether s has the form of APIParams.RedirectWithin.
func validWithin(s string) bool {
	if a, ok := parseIP(s); ok {
		return s == a.String()
	}
	name, domain := strings.CutPrefix(s, ".")
	return validDomain(name) && name == strings.ToLower(name) && !strings.HasSuffix(name, ".") && (!domain || strings.Contains(name, "."))
}

// HostWithin reports whether host (without a port, IPv6 without brackets) lies in
// within, an APIParams.RedirectWithin. Case and a dot at the end of host do not
// count. A name that is not ASCII, or not a host, lies nowhere.
func HostWithin(host, within string) bool {
	host = strings.TrimSuffix(host, ".")
	if within == "" || !validHost(host) {
		return false
	}
	if a, ok := parseIP(host); ok {
		return a.String() == within
	}
	host = strings.ToLower(host)
	if name, domain := strings.CutPrefix(within, "."); domain {
		return host == name || strings.HasSuffix(host, within)
	}
	return host == within
}

func (p *APIParams) validateURL(write bool) error {
	if len(p.URL) > maxURLLen {
		return perr("url", "longer than %d bytes", maxURLLen)
	}
	// A space would end the target in the request line: "/?a HTTP/1.0 b" can be
	// read as another request than it is.
	if strings.ContainsFunc(p.URL, func(r rune) bool { return r <= ' ' || r == 0x7f }) {
		return perr("url", "contains spaces or control characters")
	}
	u, err := url.Parse(p.URL)
	if err != nil {
		return perr("url", "not a URL") // err repeats it
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return perr("url", "scheme must be http or https")
	}
	if u.User != nil {
		return perr("url", "credentials in URL are not allowed")
	}
	if !validHost(u.Hostname()) {
		return perr("url", "invalid host")
	}
	if s := u.Port(); s != "" {
		if n, err := strconv.Atoi(s); err != nil || n < 1 || n > 65535 {
			return perr("url", "the port must be 1..65535")
		}
	} else if strings.HasSuffix(u.Host, ":") {
		return perr("url", "a colon without a port")
	}
	if !write {
		if QueryNamesMethod(u.RawQuery) {
			return perr("url", "the query of a read method cannot name another method")
		}
		return nil
	}
	if u.Scheme != "https" {
		return perr("url", "a write method needs https")
	}
	if _, ok := parseIP(u.Hostname()); ok {
		return perr("url", "a write method needs a domain name, not an IP address")
	}
	return nil
}

func (p *APIParams) validateHeaders(write bool) error {
	if len(p.Headers) > MaxHeaders {
		return perr("headers", "at most %d headers", MaxHeaders)
	}
	for i, h := range p.Headers {
		name := HeaderForm(h.Name)
		switch {
		case len(name) > MaxAPIHeaderNameBytes || !validToken(h.Name):
			return perr("headers", "header %d: invalid name", i+1)
		case forbiddenHeaders[name] || apiHeadersNotSet[name]:
			return perr("headers", "header %d: this header cannot be set", i+1)
		case apiMethodOverrides[name] && !write:
			return perr("headers", "header %d: a read method cannot stand for another one", i+1)
		case name == "user-agent" && write:
			return perr("headers", "header %d: a write method says who sends it: no other User-Agent", i+1)
		case name == "range" && strings.Contains(h.Value, ","):
			return perr("headers", "header %d: one range at most", i+1)
		case len(h.Value) > MaxHeaderValueBytes:
			return perr("headers", "header %d: value longer than %d bytes", i+1, MaxHeaderValueBytes)
		case strings.ContainsFunc(h.Value, func(r rune) bool { return r < ' ' && r != '\t' || r == 0x7f }):
			return perr("headers", "header %d: value contains control characters", i+1)
		}
	}
	return nil
}

// problem says what is wrong with c, "" when nothing is.
func (c APICheck) problem() string {
	ops, ok := apiOps[c.Type]
	if !ok {
		return "type must be status, time, header, body or json"
	}
	if !slices.Contains(ops, c.Op) {
		return "op must be one of " + strings.Join(ops, ", ") + " for " + c.Type
	}
	if len(c.Want) > MaxAPICheckWantBytes {
		return "want is longer than " + strconv.Itoa(MaxAPICheckWantBytes) + " bytes"
	}
	switch c.Type {
	case APICheckHeader:
		if len(c.Name) > MaxAPIHeaderNameBytes || !validToken(c.Name) {
			return "name must be the name of a header"
		}
	case APICheckJSON:
		if _, err := ParseJSONPath(c.Name); err != nil {
			return "name must be a path such as a.b[0].c, of at most " + strconv.Itoa(MaxAPIPathSteps) + " steps"
		}
	default:
		if c.Name != "" {
			return "only a header or json check has a name"
		}
	}
	switch c.Op {
	case APIOpIn:
		if _, err := ParseStatusSet(c.Want); err != nil {
			return "want must be status codes or ranges such as 200,201,300-399"
		}
	case APIOpLte:
		if n, ok := decimal(c.Want); !ok || n < 1 || n > MaxAPITimeoutMs {
			return "want must be 1 to " + strconv.Itoa(MaxAPITimeoutMs) + " milliseconds"
		}
	case APIOpExists:
		if c.Want != "" {
			return "exists takes no want"
		}
	case APIOpContains, APIOpNotContains:
		if c.Want == "" {
			return "want must not be empty"
		}
	case APIOpGt, APIOpLt:
		if !JSONNumber(c.Want) {
			return "want must be a number"
		}
	}
	return ""
}

// decimal reads a number of 1 to 9 digits without a sign.
func decimal(s string) (int, bool) {
	if len(s) > 9 || !allDigits(s) {
		return 0, false
	}
	n, err := strconv.Atoi(s)
	return n, err == nil
}

// JSONNumber reports whether s is a number as JSON writes one.
func JSONNumber(s string) bool {
	return s != "" && (s[0] == '-' || s[0] >= '0' && s[0] <= '9') && s[len(s)-1] >= '0' && s[len(s)-1] <= '9' && json.Valid([]byte(s))
}

// StatusRange is a range of status codes, both ends included.
type StatusRange struct{ From, To int }

var errStatusSet = errors.New("proto: not a list of status codes")

// ParseStatusSet reads the Want of a status check: codes and ranges from 100 to
// 999 with commas between them.
func ParseStatusSet(s string) ([]StatusRange, error) {
	var out []StatusRange
	for part := range strings.SplitSeq(s, ",") {
		from, to, isRange := strings.Cut(strings.TrimSpace(part), "-")
		if !isRange {
			to = from
		}
		a, ok1 := decimal(from)
		b, ok2 := decimal(to)
		if !ok1 || !ok2 || a < 100 || b > 999 || b < a {
			return nil, errStatusSet
		}
		out = append(out, StatusRange{From: a, To: b})
	}
	return out, nil
}

// JSONStep is one step into a JSON value: the member Key of an object, or the
// element Index of an array.
type JSONStep struct {
	Key     string
	Index   int
	IsIndex bool
}

var errJSONPath = errors.New("proto: not a JSON path")

// ParseJSONPath reads the Name of a json check: member names with dots between
// them and [n] for the elements of an array, counted from 0, as in a.b[0].c. A
// name with a dot, a bracket or a quote in it is written as a JSON string in
// brackets: ["a.b"].c. There are no wildcards and no filters; a member that is
// really called "*", or "$" at the beginning, is written in quotes too, so that
// the habits of other path languages are refused instead of never found.
//
// A path has at most MaxAPIPathSteps steps.
func ParseJSONPath(s string) ([]JSONStep, error) {
	if s == "" || len(s) > MaxAPICheckNameBytes || !utf8.ValidString(s) {
		return nil, errJSONPath
	}
	var out []JSONStep
	for i := 0; i < len(s); {
		if s[i] == '[' {
			step, n := bracketStep(s[i:])
			if n == 0 {
				return nil, errJSONPath
			}
			out = append(out, step)
			i += n
			continue
		}
		if len(out) > 0 {
			if s[i] != '.' {
				return nil, errJSONPath
			}
			i++
		}
		n := strings.IndexAny(s[i:], ".[")
		if n < 0 {
			n = len(s) - i
		}
		key := s[i : i+n]
		if key == "" || key == "*" || key == "$" && len(out) == 0 ||
			strings.ContainsFunc(key, func(r rune) bool { return r < ' ' || r == 0x7f || r == ']' || r == '"' }) {
			return nil, errJSONPath
		}
		out = append(out, JSONStep{Key: key})
		i += n
	}
	if len(out) > MaxAPIPathSteps {
		return nil, errJSONPath
	}
	return out, nil
}

// bracketStep reads the [n] or ["name"] at the beginning of s and returns how
// long it is, 0 when there is none.
func bracketStep(s string) (JSONStep, int) {
	if len(s) > 1 && s[1] == '"' {
		for i := 2; i < len(s); i++ {
			switch s[i] {
			case '\\':
				i++
			case '"':
				var key string
				if i+1 >= len(s) || s[i+1] != ']' || json.Unmarshal([]byte(s[1:i+1]), &key) != nil {
					return JSONStep{}, 0
				}
				return JSONStep{Key: key}, i + 2
			}
		}
		return JSONStep{}, 0
	}
	end := strings.IndexByte(s, ']')
	if end < 0 {
		return JSONStep{}, 0
	}
	digits := s[1:end]
	n, ok := decimal(digits)
	if !ok || len(digits) > 1 && digits[0] == '0' {
		return JSONStep{}, 0
	}
	return JSONStep{Index: n, IsIndex: true}, end + 1
}

// OnceIssued reports whether t may run only once (APIParams.Once), and when the
// center issued it. It reads nothing else of the parameters and does not check
// them.
func (t Task) OnceIssued() (issuedAtMs int64, once bool) {
	if t.Kind != KindAPI {
		return 0, false
	}
	var p struct {
		Once       bool  `json:"once"`
		IssuedAtMs int64 `json:"issued_at_ms"`
	}
	if json.Unmarshal(t.Params, &p) != nil || !p.Once {
		return 0, false
	}
	return p.IssuedAtMs, true
}
