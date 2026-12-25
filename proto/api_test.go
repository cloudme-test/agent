package proto

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// secret stands in every place of a request that may carry one: no error may
// repeat it.
const secret = "cmtsecret-7f3a"

func TestAPIKindContract(t *testing.T) {
	if KindAPI != "api" || CapAPI != "api" || !KindAPI.Valid() {
		t.Fatalf("names %q %q valid %v", KindAPI, CapAPI, KindAPI.Valid())
	}
	if !slices.Contains(OfficialOnlyKinds(), KindAPI) || slices.Contains(DefaultKinds(), KindAPI) || slices.Contains(OptInKinds(), KindAPI) {
		t.Errorf("class: official only %v, default %v, opt-in %v", OfficialOnlyKinds(), DefaultKinds(), OptInKinds())
	}
	if !KindAPI.Confidential() || KindHTTP.Confidential() {
		t.Errorf("confidential: api %v http %v", KindAPI.Confidential(), KindHTTP.Confidential())
	}
	if CodeStaleTask != "stale_task" || !slices.Contains(TaskErrorCodes(), CodeStaleTask) {
		t.Errorf("code %q in %v", CodeStaleTask, TaskErrorCodes())
	}
	r, err := NewResult(KindAPI)
	if _, ok := r.(*APIResult); err != nil || !ok {
		t.Errorf("NewResult(api) = %T, %v", r, err)
	}
	for _, m := range []string{"POST", "PUT", "PATCH", "DELETE"} {
		if !APIWriteMethod(m) {
			t.Errorf("%s is not a write method", m)
		}
	}
	for _, m := range []string{"GET", "HEAD", "OPTIONS", "post", "", "TRACE", "CONNECT"} {
		if APIWriteMethod(m) {
			t.Errorf("%q is a write method", m)
		}
	}
}

func TestAPIParamsDefaults(t *testing.T) {
	p := mustParams(t, KindAPI, "api.example.com/v1", "").(*APIParams)
	want := &APIParams{URL: "https://api.example.com/v1", Method: "GET", HTTPVersion: "auto", TimeoutMs: 10000,
		Checks: []APICheck{{Type: "status", Op: "in", Want: "200-399"}}}
	if !reflect.DeepEqual(p, want) {
		t.Errorf("defaults %+v, want %+v", p, want)
	}
	if TaskTimeout(p) != 10*time.Second {
		t.Errorf("timeout %v", TaskTimeout(p))
	}
	p = mustParams(t, KindAPI, "", `{"url":"http://api.example.com/","method":" options ","headers":[{"name":" Accept ","value":"a"}],
		"checks":[{"type":"time","op":"lte","want":"500"}],"timeout_ms":1000}`).(*APIParams)
	if p.Method != "OPTIONS" || p.Headers[0].Name != "Accept" || len(p.Checks) != 1 || p.Checks[0].Type != "time" || TaskTimeout(p) != time.Second {
		t.Errorf("%+v", p)
	}
}

// writeParams is a write that passes; each case of the tests changes one thing.
func writeParams(method string) APIParams {
	return APIParams{URL: "https://api.example.com/v1/items?q=1", Method: method, HTTPVersion: "auto", TimeoutMs: 10000,
		Headers: []Header{{Name: "Authorization", Value: "Bearer x"}}, Body: `{"a":1}`, Once: true, IssuedAtMs: 1,
		Checks: []APICheck{{Type: "status", Op: "in", Want: "201"}}}
}

func readParams() APIParams {
	return APIParams{URL: "https://api.example.com/", Method: "GET", HTTPVersion: "auto", TimeoutMs: 10000,
		Checks: []APICheck{{Type: "status", Op: "in", Want: "200"}}}
}

func wantField(t *testing.T, name string, p APIParams, field string) {
	t.Helper()
	err := p.Validate()
	if field == "" {
		if err != nil {
			t.Errorf("%s: %v, want no error", name, err)
		}
		return
	}
	var pe *ParamError
	if !errors.As(err, &pe) || pe.Field != field {
		t.Errorf("%s: %v, want an error on %s", name, err, field)
	}
}

func TestAPIWriteRules(t *testing.T) {
	for _, m := range []string{"POST", "PUT", "PATCH", "DELETE"} {
		for _, c := range []struct {
			name  string
			field string
			edit  func(p *APIParams)
		}{
			{"as it should be", "", func(*APIParams) {}},
			{"no body", "", func(p *APIParams) { p.Body = "" }},
			{"http", "url", func(p *APIParams) { p.URL = "http://api.example.com/" }},
			{"an address instead of a name", "url", func(p *APIParams) { p.URL = "https://192.0.2.1/" }},
			{"an IPv6 address instead of a name", "url", func(p *APIParams) { p.URL = "https://[2001:db8::1]/" }},
			{"resolve_ip", "resolve_ip", func(p *APIParams) { p.ResolveIP = "192.0.2.1" }},
			{"redirects", "max_redirects", func(p *APIParams) { p.MaxRedirects = 1 }},
			{"no once", "once", func(p *APIParams) { p.Once = false }},
			{"no time of issue", "issued_at_ms", func(p *APIParams) { p.IssuedAtMs = 0 }},
			{"a negative time of issue", "issued_at_ms", func(p *APIParams) { p.IssuedAtMs = -1 }},
		} {
			p := writeParams(m)
			c.edit(&p)
			wantField(t, m+" "+c.name, p, c.field)
		}
	}
	for _, m := range []string{"GET", "HEAD", "OPTIONS"} {
		p := readParams()
		p.Method, p.ResolveIP, p.MaxRedirects, p.RedirectWithin = m, "192.0.2.1", 5, ".example.com"
		wantField(t, m, p, "")
		p.URL, p.RedirectWithin = "http://192.0.2.1/", "192.0.2.1"
		wantField(t, m+" http", p, "")
		p.Body = "x"
		wantField(t, m+" with a body", p, "body")
	}
	p := readParams()
	p.Once = true
	wantField(t, "a read once without its time", p, "issued_at_ms")
	p.IssuedAtMs = 5
	wantField(t, "a read once", p, "")
}

func TestAPILimits(t *testing.T) {
	long := func(n int) string { return strings.Repeat("x", n) }
	headers := func(n int) []Header {
		return slices.Repeat([]Header{{Name: "X-A", Value: "1"}}, n)
	}
	for _, c := range []struct {
		name  string
		field string
		edit  func(p *APIParams)
	}{
		{"url of 2048", "", func(p *APIParams) { p.URL += long(2048 - len(p.URL)) }},
		{"url of 2049", "url", func(p *APIParams) { p.URL += long(2049 - len(p.URL)) }},
		{"url not a URL", "url", func(p *APIParams) { p.URL = "https://api.example.com/%zz" }},
		{"url without a host", "url", func(p *APIParams) { p.URL = "https:///x" }},
		{"url of another scheme", "url", func(p *APIParams) { p.URL = "ftp://api.example.com/" }},
		{"url with credentials", "url", func(p *APIParams) { p.URL = "https://a:b@api.example.com/" }},
		{"url with a number for an address", "url", func(p *APIParams) { p.URL = "https://2130706433/" }},
		{"url with port 0", "url", func(p *APIParams) { p.URL = "https://api.example.com:0/" }},
		{"url with port 65536", "url", func(p *APIParams) { p.URL = "https://api.example.com:65536/" }},
		{"url with a port", "", func(p *APIParams) { p.URL = "https://api.example.com:8443/" }},
		{"url with a port and no number", "url", func(p *APIParams) { p.URL = "https://api.example.com:/" }},
		{"url with a space", "url", func(p *APIParams) { p.URL = "https://api.example.com/?a HTTP/1.0" }},
		{"url with a line end", "url", func(p *APIParams) { p.URL = "https://api.example.com/?a\r\nHost: x" }},
		{"url with a tab", "url", func(p *APIParams) { p.URL = "https://api.example.com/\t" }},
		{"url with DEL", "url", func(p *APIParams) { p.URL = "https://api.example.com/?\x7f" }},
		{"another method", "method", func(p *APIParams) { p.Method = "TRACE" }},
		{"a method in lower case", "method", func(p *APIParams) { p.Method = "post" }},
		{"another version", "http_version", func(p *APIParams) { p.HTTPVersion = "1.0" }},
		{"20 headers", "", func(p *APIParams) { p.Headers = headers(20) }},
		{"21 headers", "headers", func(p *APIParams) { p.Headers = headers(21) }},
		{"header of 1024", "", func(p *APIParams) { p.Headers = []Header{{"X-A", long(1024)}} }},
		{"header of 1025", "headers", func(p *APIParams) { p.Headers = []Header{{"X-A", long(1025)}} }},
		{"header name of 257", "headers", func(p *APIParams) { p.Headers = []Header{{long(257), "x"}} }},
		{"header without a name", "headers", func(p *APIParams) { p.Headers = []Header{{"", "x"}} }},
		{"header name with a space", "headers", func(p *APIParams) { p.Headers = []Header{{"X A", "x"}} }},
		{"header Host", "headers", func(p *APIParams) { p.Headers = []Header{{"hOST", "x"}} }},
		{"header Content-Length", "headers", func(p *APIParams) { p.Headers = []Header{{"Content-Length", "1"}} }},
		{"header Transfer-Encoding", "headers", func(p *APIParams) { p.Headers = []Header{{"Transfer-Encoding", "chunked"}} }},
		{"header Connection", "headers", func(p *APIParams) { p.Headers = []Header{{"Connection", "X-A"}} }},
		{"header Upgrade", "headers", func(p *APIParams) { p.Headers = []Header{{"Upgrade", "h2c"}} }},
		{"header Expect", "headers", func(p *APIParams) { p.Headers = []Header{{"Expect", "100-continue"}} }},
		{"header Accept-Encoding", "", func(p *APIParams) { p.Headers = []Header{{"Accept-Encoding", "gzip"}} }},
		{"a method override on a write", "", func(p *APIParams) { p.Headers = []Header{{"X-HTTP-Method-Override", "PATCH"}} }},
		{"header X-CloudMe-Test", "headers", func(p *APIParams) { p.Headers = []Header{{"x-cloudme-test", "1"}} }},
		{"header with a line end", "headers", func(p *APIParams) { p.Headers = []Header{{"X-A", "a\r\nX-B: b"}} }},
		{"header with a control character", "headers", func(p *APIParams) { p.Headers = []Header{{"X-A", "a\x01"}} }},
		{"header with DEL", "headers", func(p *APIParams) { p.Headers = []Header{{"X-A", "a\x7f"}} }},
		{"header with a tab", "", func(p *APIParams) { p.Headers = []Header{{"X-A", "a\tb"}} }},
		{"body of 16384", "", func(p *APIParams) { p.Body = long(16384) }},
		{"body of 16385", "body", func(p *APIParams) { p.Body = long(16385) }},
		{"timeout 999", "timeout_ms", func(p *APIParams) { p.TimeoutMs = 999 }},
		{"timeout 30001", "timeout_ms", func(p *APIParams) { p.TimeoutMs = 30001 }},
		{"10 checks", "", func(p *APIParams) { p.Checks = slices.Repeat(p.Checks[:1], 10) }},
		{"11 checks", "checks", func(p *APIParams) { p.Checks = slices.Repeat(p.Checks[:1], 11) }},
		{"no check", "checks", func(p *APIParams) { p.Checks = nil }},
	} {
		p := writeParams("POST")
		c.edit(&p)
		wantField(t, c.name, p, c.field)
	}
	p := readParams()
	p.MaxRedirects = 6
	wantField(t, "6 redirects", p, "max_redirects")
	p.MaxRedirects = -1
	wantField(t, "-1 redirects", p, "max_redirects")
	for _, name := range []string{"X-HTTP-Method-Override", "x-http-method", "X-Method-Override", "X_HTTP_METHOD_OVERRIDE", "X-Http_Method"} {
		p = readParams()
		p.Headers = []Header{{name, "DELETE"}}
		wantField(t, name+" on a read", p, "headers")
	}
	apiHeaderNames(t)
	// Refused with every method, however the name is written.
	for _, name := range []string{"Host", "Content_Length", "TRANSFER_ENCODING", "Connection", "Upgrade", "TE", "Trailer", "Keep-Alive",
		"Proxy-Authorization", "Proxy_Connection", "Expect", "X_CloudMe_Test", "Forwarded", "X-Forwarded-Host", "x_forwarded_host",
		"X-Forwarded-Server", "X-Forwarded-Uri", "X-Host", "X-Original-Host", "X-Original-URL", "X_ORIGINAL_URL", "X-Rewrite-URL"} {
		for _, p := range []APIParams{readParams(), writeParams("PUT")} {
			p.Headers = []Header{{name, "x"}}
			wantField(t, p.Method+" "+name, p, "headers")
		}
	}
	for _, h := range []Header{{"X-Forwarded-For", "192.0.2.1"}, {"Cookie", "a=b"}, {"Origin", "https://example.com"}, {"Referer", "https://example.com/"},
		{"Range", "bytes=0-99"}, {"Accept-Encoding", "gzip, br"}, {"My_Header", "x"}} {
		for _, p := range []APIParams{readParams(), writeParams("PUT")} {
			p.Headers = []Header{h}
			wantField(t, p.Method+" "+h.Name, p, "")
		}
	}
	p = readParams()
	p.Headers = []Header{{"Range", "bytes=0-1,2-3"}}
	wantField(t, "two ranges", p, "headers")
	p.Headers = []Header{{"User-Agent", "Mine/1"}}
	wantField(t, "User-Agent on a read", p, "")
	p = writeParams("POST")
	p.Headers = []Header{{"user_agent", "Mine/1"}}
	wantField(t, "User-Agent on a write", p, "headers")
	for query, names := range map[string]bool{"_method=DELETE": true, "a=1&_METHOD=put": true, "%5fmethod=x": true, "a=1;_method=x": true, "_method": true,
		"_method[]=DELETE": true, "_method%5B0%5D=x": true, ".method=x": true, "+_method=x": true, "%20_method=x": true, "_method%00x=y": true,
		"x-http-method-override=PUT": true, "X_HTTP_Method=PUT": true, "x.http.method=PUT": true, "X%7EMethod.Override=PUT": true, "a=_method": false, "method=x": false, "my_method=x": false, "": false,
		"_methods=x": false, "%zz=1": false, "q=x-http-method": false} {
		if QueryNamesMethod(query) != names {
			t.Errorf("%q: %v", query, !names)
		}
		p = readParams()
		if p.URL += "?" + query; names {
			wantField(t, "GET ?"+query, p, "url")
		}
		p = writeParams("DELETE")
		if p.URL = "https://api.example.com/?" + query; !strings.Contains(query, "%zz") {
			wantField(t, "DELETE ?"+query, p, "")
		}
	}
	p = readParams()
	p.ResolveIP = "::ffff:192.0.2.1"
	wantField(t, "a mapped address", p, "resolve_ip")
}

// apiHeaderNames goes through the table of header names: which ones a read and a
// write take. The center tests its own rules with the same file.
func apiHeaderNames(t *testing.T) {
	t.Helper()
	b, err := os.ReadFile("testdata/api_header_names.json")
	if err != nil {
		t.Fatal(err)
	}
	var names []struct {
		Name        string
		Read, Write bool
	}
	if err := json.Unmarshal(b, &names); err != nil || len(names) < 50 {
		t.Fatalf("%d names, %v", len(names), err)
	}
	for _, n := range names {
		for _, c := range []struct {
			p  APIParams
			ok bool
		}{{readParams(), n.Read}, {writeParams("PATCH"), n.Write}} {
			c.p.Headers = []Header{{n.Name, "x"}}
			field := "headers"
			if c.ok {
				field = ""
			}
			wantField(t, c.p.Method+" with "+n.Name, c.p, field)
		}
	}
}

func TestHeaderForm(t *testing.T) {
	for in, want := range map[string]string{"X-HTTP-Method": "x-http-method", "x_Http.METHOD": "x-http-method", "a!#$%&'*+-.^_`|~b": "a---------------b",
		"X9": "x9", "": "", "\u212a": "---"} {
		if got := HeaderForm(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestRedirectWithin(t *testing.T) {
	for _, c := range []struct {
		url, within string
		ok          bool
	}{
		{"https://api.example.com/", ".example.com", true},
		{"https://example.com/", ".example.com", true},
		{"https://API.Example.COM./", ".example.com", true},
		{"https://a.b.example.com/", ".example.com", true},
		{"https://user.github.io/", "user.github.io", true},
		{"https://203.0.113.9/", "203.0.113.9", true},
		{"https://[2001:db8::7]/", "2001:db8::7", true},
		{"https://[2001:DB8:0::7]/", "2001:db8::7", true},
		{"https://xn--bcher-kva.example/", "xn--bcher-kva.example", true},
		{"https://api.example.com/", "", false},
		{"https://api.example.com/", "example.com", false}, // this one host only
		{"https://api.example.com/", ".other.example", false},
		{"https://notexample.com/", ".example.com", false},
		{"https://api.example.com/", ".com", false}, // no domain of anybody's
		{"https://api.example.com/", ".", false},
		{"https://api.example.com/", ".Example.com", false},
		{"https://api.example.com/", ".example.com.", false},
		{"https://api.example.com/", "..example.com", false},
		{"https://api.example.com/", "*.example.com", false},
		{"https://api.example.com/", ".example.com:443", false},
		{"https://203.0.113.9/", ".113.9", false},
		{"https://[2001:db8::7]/", "[2001:db8::7]", false},
		{"https://[2001:db8::7]/", "2001:db8:0::7", false},
		{"https://bücher.example/", "bücher.example", false},
	} {
		p := readParams()
		p.URL, p.MaxRedirects, p.RedirectWithin = c.url, 3, c.within
		if err := p.Validate(); (err == nil) != c.ok {
			t.Errorf("%s within %q: %v", c.url, c.within, err)
		}
	}
	for _, host := range []string{"evil.test", "example.com.evil.test", "evilexample.com", "example.co", "com", "", ".", "example.com%00.evil.test", "éxample.com",
		"203.0.113.9", "\u212apple.example.com"} {
		if HostWithin(host, ".example.com") {
			t.Errorf("%q lies within example.com", host)
		}
	}
	if HostWithin("example.com", "") {
		t.Error("everything lies in nothing")
	}
}

func TestRedirectExcept(t *testing.T) {
	names := func(n int) (out []string) {
		for i := range n {
			out = append(out, fmt.Sprintf("n%d.example.com", i))
		}
		return out
	}
	for _, c := range []struct {
		name   string
		within string
		except []string
		ok     bool
	}{
		{"none", ".example.com", nil, true},
		{"one", ".example.com", []string{"shop.example.com"}, true},
		{"50", ".example.com", names(50), true},
		{"51", ".example.com", names(51), false},
		{"outside", ".example.com", []string{"shop.example.org"}, false},
		{"one of two outside", ".example.com", []string{"shop.example.com", "example.org"}, false},
		{"with a dot in front", ".example.com", []string{".shop.example.com"}, false},
		{"in capitals", ".example.com", []string{"Shop.example.com"}, false},
		{"with a dot at the end", ".example.com", []string{"shop.example.com."}, false},
		{"with a port", ".example.com", []string{"shop.example.com:443"}, false},
		{"empty", ".example.com", []string{""}, false},
		{"without a domain", "", []string{"shop.example.com"}, false},
		{"below the host of the url", ".example.com", []string{"v2.api.example.com"}, true},
		{"the host of the url", ".example.com", []string{"api.example.com"}, false},
		{"above the host of the url", ".example.com", []string{"example.com"}, false},
	} {
		p := readParams()
		p.RedirectWithin, p.RedirectExcept = c.within, c.except
		if c.within != "" {
			p.MaxRedirects = 3
		}
		field := "redirect_except"
		if c.ok {
			field = ""
		}
		wantField(t, c.name, p, field)
	}
	except := []string{"shop.example.com", "a.b.example.com"}
	for host, want := range map[string]bool{
		"example.com": true, "api.example.com": true, "b.example.com": true, "myshop.example.com": true, "shop.example.com.": false,
		"shop.example.com": false, "SHOP.example.com": false, "x.shop.example.com": false, "y.x.shop.example.com": false, "a.b.example.com": false,
		"shop.example.org": false, "": false,
	} {
		if got := RedirectAllowed(host, ".example.com", except); got != want {
			t.Errorf("%q: %v", host, got)
		}
	}
	if RedirectAllowed("203.0.113.9", "203.0.113.9", []string{"203.0.113.9"}) || !RedirectAllowed("203.0.113.9", "203.0.113.9", nil) {
		t.Error("an address")
	}
}

func TestAPIChecksValidate(t *testing.T) {
	long := strings.Repeat("x", 1025)
	for _, c := range []struct {
		c  APICheck
		ok bool
	}{
		{APICheck{"status", "", "in", "200"}, true},
		{APICheck{"status", "", "in", "200,201, 300-399"}, true},
		{APICheck{"status", "", "in", "100-999"}, true},
		{APICheck{"status", "", "in", ""}, false},
		{APICheck{"status", "", "in", "200,"}, false},
		{APICheck{"status", "", "in", "2xx"}, false},
		{APICheck{"status", "", "in", "99"}, false},
		{APICheck{"status", "", "in", "1000"}, false},
		{APICheck{"status", "", "in", "300-200"}, false},
		{APICheck{"status", "", "in", "200-"}, false},
		{APICheck{"status", "", "in", "+200"}, false},
		{APICheck{"status", "", "eq", "200"}, false},
		{APICheck{"status", "x", "in", "200"}, false},
		{APICheck{"time", "", "lte", "800"}, true},
		{APICheck{"time", "", "lte", "30000"}, true},
		{APICheck{"time", "", "lte", "0"}, false},
		{APICheck{"time", "", "lte", "30001"}, false},
		{APICheck{"time", "", "lte", "1.5"}, false},
		{APICheck{"time", "", "lte", "+5"}, false},
		{APICheck{"time", "", "gt", "5"}, false},
		{APICheck{"time", "x", "lte", "5"}, false},
		{APICheck{"header", "Content-Type", "exists", ""}, true},
		{APICheck{"header", "Content-Type", "eq", "application/json"}, true},
		{APICheck{"header", "Content-Type", "eq", ""}, true},
		{APICheck{"header", "Content-Type", "contains", "json"}, true},
		{APICheck{"header", "Content-Type", "contains", ""}, false},
		{APICheck{"header", "Content-Type", "exists", "x"}, false},
		{APICheck{"header", "Content-Type", "ne", "x"}, false},
		{APICheck{"header", "", "exists", ""}, false},
		{APICheck{"header", "Content Type", "exists", ""}, false},
		{APICheck{"body", "", "contains", "ok"}, true},
		{APICheck{"body", "", "not_contains", "error"}, true},
		{APICheck{"body", "", "contains", ""}, false},
		{APICheck{"body", "", "not_contains", ""}, false},
		{APICheck{"body", "", "eq", "ok"}, false},
		{APICheck{"body", "x", "contains", "ok"}, false},
		{APICheck{"json", "a.b[0].c", "exists", ""}, true},
		{APICheck{"json", "a", "eq", ""}, true},
		{APICheck{"json", "a", "ne", "x"}, true},
		{APICheck{"json", "a", "contains", "x"}, true},
		{APICheck{"json", "a", "contains", ""}, false},
		{APICheck{"json", "a", "gt", "-1.5e3"}, true},
		{APICheck{"json", "a", "lt", "0"}, true},
		{APICheck{"json", "a", "lt", "01"}, false},
		{APICheck{"json", "a", "gt", " 1"}, false},
		{APICheck{"json", "a", "gt", "null"}, false},
		{APICheck{"json", "a", "gt", ""}, false},
		{APICheck{"json", "a", "in", "1"}, false},
		{APICheck{"json", "a", "not_contains", "x"}, false},
		{APICheck{"json", "", "exists", ""}, false},
		{APICheck{"json", "a[*]", "exists", ""}, false},
		{APICheck{"json", "a", "eq", long[:1024]}, true},
		{APICheck{"json", "a", "eq", long}, false},
		{APICheck{"json", long[:256], "exists", ""}, true},
		{APICheck{"json", long[:257], "exists", ""}, false},
		{APICheck{"xml", "a", "exists", ""}, false},
		{APICheck{"", "", "", ""}, false},
	} {
		p := readParams()
		p.Checks = []APICheck{c.c}
		field := "checks"
		if c.ok {
			field = ""
		}
		wantField(t, c.c.Type+" "+c.c.Op+" "+c.c.Want, p, field)
	}
}

func TestParseJSONPath(t *testing.T) {
	k := func(s string) JSONStep { return JSONStep{Key: s} }
	i := func(n int) JSONStep { return JSONStep{Index: n, IsIndex: true} }
	for in, want := range map[string][]JSONStep{
		"a":                   {k("a")},
		"a.b[0].c":            {k("a"), k("b"), i(0), k("c")},
		"[0]":                 {i(0)},
		"[0].id":              {i(0), k("id")},
		"[0][12]":             {i(0), i(12)},
		`["a.b"].c`:           {k("a.b"), k("c")},
		`a["b.c"][3]["d"]`:    {k("a"), k("b.c"), i(3), k("d")},
		`["a\"b\\\u0041"]`:    {k(`a"b\A`)},
		`["]"].x`:             {k("]"), k("x")},
		`["*"]`:               {k("*")},
		`[""]`:                {k("")},
		"$id":                 {k("$id")},
		"first name.名":        {k("first name"), k("名")},
		"a-b.@type":           {k("a-b"), k("@type")},
		"0.1":                 {k("0"), k("1")},
		"a[999999999]":        {k("a"), i(999999999)},
		"data.items[0].price": {k("data"), k("items"), i(0), k("price")},
	} {
		got, err := ParseJSONPath(in)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %v, %v, want %v", in, got, err, want)
		}
	}
	for _, in := range []string{"", ".", ".a", "a.", "a..b", "a[", "a[]", "a[x]", "a[-1]", "a[01]", "a[1", "a[1]b", "a[1000000000]",
		"a.[0]", "*", "a.*", "a[*]", "$", "$.a", "$[0]", `["a]`, `["a"`, `["a"x]`, `["a""]`, `[a]`, `a"b`, "a]", `["\x"]`, "a\nb", "a\x00",
		"a[?(@.b)]", "\xff", strings.Repeat("a.", 16) + "a", strings.Repeat("[0]", 17), strings.Repeat("a[0].", 8) + "a"} {
		if got, err := ParseJSONPath(in); err == nil {
			t.Errorf("%q passed: %v", in, got)
		}
	}
}

func TestJSONPathSteps(t *testing.T) {
	for _, in := range []string{strings.Repeat("a.", 15) + "a", strings.Repeat("[0]", 16), strings.Repeat("a[0].", 7) + "a[0]"} {
		if got, err := ParseJSONPath(in); err != nil || len(got) != 16 || MaxAPIPathSteps != 16 {
			t.Errorf("%s: %d steps, %v", in, len(got), err)
		}
	}
}

func TestParseStatusSet(t *testing.T) {
	got, err := ParseStatusSet("200, 201,300-399")
	if err != nil || !reflect.DeepEqual(got, []StatusRange{{200, 200}, {201, 201}, {300, 399}}) {
		t.Errorf("%v, %v", got, err)
	}
}

func TestAPICapabilities(t *testing.T) {
	for _, c := range []struct {
		raw  string
		ipv  int
		want []Capability
	}{
		{`{"url":"https://example.com/"}`, 0, capsOf(CapAPI)},
		{`{"url":"https://example.com/"}`, 6, capsOf(CapAPI, CapIPv6)},
		{`{"url":"https://example.com/","http_version":"3"}`, 0, capsOf(CapAPI, CapHTTP3)},
		{`{"url":"https://192.0.2.1/"}`, 0, capsOf(CapAPI, CapIPv4)},
		{`{"url":"https://example.com/","resolve_ip":"2001:db8::1"}`, 0, capsOf(CapAPI, CapIPv6)},
	} {
		p := mustParams(t, KindAPI, "", c.raw)
		if got := RequiredCapabilities(KindAPI, c.ipv, p); !slices.Equal(got, c.want) {
			t.Errorf("%s ipv%d: %v, want %v", c.raw, c.ipv, got, c.want)
		}
	}
	if got := RequiredCapabilities(KindAPI, 0, nil); !slices.Equal(got, []Capability{CapAPI}) {
		t.Errorf("nil params: %v", got)
	}
}

func TestOnceIssued(t *testing.T) {
	task := func(k Kind, raw string) Task { return Task{Kind: k, Params: json.RawMessage(raw)} }
	for _, c := range []struct {
		t    Task
		ms   int64
		once bool
	}{
		{task(KindAPI, `{"url":"https://example.com/","method":"POST","once":true,"issued_at_ms":17}`), 17, true},
		{task(KindAPI, `{"once":true}`), 0, true},
		{task(KindAPI, `{"url":"https://example.com/"}`), 0, false},
		{task(KindAPI, `{"issued_at_ms":17}`), 0, false},
		{task(KindAPI, `nonsense`), 0, false},
		{task(KindAPI, ``), 0, false},
		{task(KindHTTP, `{"once":true,"issued_at_ms":17}`), 0, false},
	} {
		if ms, once := c.t.OnceIssued(); ms != c.ms || once != c.once {
			t.Errorf("%s %s: %d %v, want %d %v", c.t.Kind, c.t.Params, ms, once, c.ms, c.once)
		}
	}
}

// No error of the kind repeats a value of the request: errors travel in results
// and logs, and any part of a request may hold a password.
func TestAPIErrorsRepeatNothing(t *testing.T) {
	for _, raw := range []string{
		`{"url":"https://api.example.com/%zz` + secret + `"}`,
		`{"url":"https://` + secret + `:x@api.example.com/"}`,
		`{"url":"https://` + secret + `!/"}`,
		`{"url":"` + secret + `://x/"}`,
		`{"url":"https://api.example.com:` + secret + `/"}`,
		`{"url":"https://api.example.com/","method":"` + secret + `"}`,
		`{"url":"https://api.example.com/","http_version":"` + secret + `"}`,
		`{"url":"https://api.example.com/","resolve_ip":"` + secret + `"}`,
		`{"url":"https://api.example.com/","headers":[{"name":"` + secret + ` x","value":""}]}`,
		`{"url":"https://api.example.com/","headers":[{"name":"Host","value":"` + secret + `"}]}`,
		`{"url":"https://api.example.com/","headers":[{"name":"X-A","value":"` + secret + `\n"}]}`,
		`{"url":"https://api.example.com/","body":"` + secret + `"}`,
		`{"url":"https://api.example.com/","checks":[{"type":"` + secret + `"}]}`,
		`{"url":"https://api.example.com/","checks":[{"type":"json","op":"` + secret + `","name":"a"}]}`,
		`{"url":"https://api.example.com/","checks":[{"type":"json","op":"eq","name":"[` + secret + `"}]}`,
		`{"url":"https://api.example.com/","checks":[{"type":"status","op":"in","want":"` + secret + `"}]}`,
		`{"url":"https://api.example.com/","checks":[{"type":"json","op":"gt","name":"a","want":"` + secret + `"}]}`,
		`{"url":"https://api.example.com/","max_redirects":1,"redirect_within":"` + secret + `!"}`,
		`{"url":"https://api.example.com/","max_redirects":1,"redirect_within":".example.com","redirect_except":["` + secret + `.test"]}`,
		`{"url":"https://api.example.com/","` + secret + `":1}`,
		`{"url":"https://api.example.com/","timeout_ms":"` + secret + `"}`,
		`{"url":["` + secret + `"]}`,
		`{"url":"https://api.example.com/"}` + secret,
		`"` + secret + `"`,
		secret,
	} {
		_, err := ParamsFor(KindAPI, "", json.RawMessage(raw))
		if err == nil {
			t.Errorf("%s passed", raw)
		} else if strings.Contains(err.Error(), secret) {
			t.Errorf("the error repeats the request: %v", err)
		}
	}
}

// A task frame that arrives damaged: what is logged about it repeats none of the
// request either.
func TestDamagedTaskFrameRepeatsNothing(t *testing.T) {
	b, err := Encode(TypeTask, 0, Task{TaskID: "k1", TestID: "t1", Kind: KindAPI, DeadlineUnixMs: 1,
		Params: json.RawMessage(`{"url":"https://api.example.com/?` + secret + `","body":"` + secret + `","headers":[{"name":"` + secret + `","value":"` + secret + `"}]}`)})
	if err != nil {
		t.Fatal(err)
	}
	try := func(b []byte) {
		f, err := Decode(b)
		if err == nil {
			_, err = Payload[Task](f)
		}
		if err != nil && strings.Contains(err.Error(), secret) {
			t.Fatalf("%v", err)
		}
	}
	for i := range b {
		try(b[:i])
		for _, c := range []byte("\"{}[],:\\x\x00\xff") {
			d := slices.Clone(b)
			d[i] = c
			try(d)
			try(slices.Insert(slices.Clone(b), i, c))
		}
	}
	for _, field := range []string{"task_id", "deadline_unix_ms", "ip_version", "kind", "params"} {
		try([]byte(`{"t":"task","d":{"` + field + `":["` + secret + `"],"` + secret + `":1}}`))
		try([]byte(`{"t":"task","d":{"` + field + `":"` + secret + `"}}`))
	}
}

func TestAPIResultJSON(t *testing.T) {
	b, err := json.Marshal(APIResult{HTTP: HTTPResult{URL: "https://example.com/", Status: 200}, Sent: true, Excerpt: "x",
		Checks: []APICheckResult{{OK: true, Actual: "200"}, {Reason: APIReasonTruncated, Cut: true}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{`"checks":[{"ok":true,"actual":"200"},{"ok":false,"cut":true,"reason":"truncated"}]`, `"sent":true`, `"excerpt":"x"`, `"http":{"url":`} {
		if !strings.Contains(string(b), s) {
			t.Errorf("no %s in %s", s, b)
		}
	}
}

// FuzzAPIParams: whatever the parameters, what passes keeps every rule and
// means the same when it is sent on, and what does not pass is not repeated in
// the error.
func FuzzAPIParams(f *testing.F) {
	f.Add("https://api.example.com/v1?x=1", "POST", "auto", "", "Authorization", "Bearer x", `{"a":1}`, "json", "a.b[0]", "eq", "1", 0, 10000, true, int64(1))
	f.Add("http://192.0.2.1:8080/", "GET", "1.1", "192.0.2.1", "Accept", "*/*", "", "status", "", "in", "200,300-399", 5, 1000, false, int64(0))
	f.Add("https://a:b@[::1]/#x", "delete", "3", "::ffff:1.2.3.4", "Host", "a\r\nb", "x", "header", "X", "contains", "", -1, 0, true, int64(-1))
	f.Add("https://api.example.com/", "GET", "2", "", "", "", "", "time", "", "lte", "500", 0, 0, false, int64(0))
	f.Add("https://api.example.com/", "HEAD", "", "", "", "", "", "json", `["a\"b"].c`, "gt", "-1e9", 0, 30000, false, int64(0))
	f.Fuzz(func(t *testing.T, url, method, version, ip, hname, hvalue, body, ctype, cname, cop, cwant string, redirects, timeout int, once bool, issued int64) {
		p := APIParams{URL: url, Method: method, HTTPVersion: version, ResolveIP: ip, Body: body, MaxRedirects: redirects,
			TimeoutMs: timeout, Once: once, IssuedAtMs: issued}
		if redirects > 0 {
			p.RedirectWithin = "api.example.com"
		}
		if hname != "" || hvalue != "" {
			p.Headers = []Header{{hname, hvalue}}
		}
		if ctype != "" {
			p.Checks = []APICheck{{ctype, cname, cop, cwant}}
		}
		raw, err := json.Marshal(p)
		if err != nil {
			t.Skip()
		}
		got, err := ParamsFor(KindAPI, "", raw)
		if err != nil {
			marked := APIParams{URL: url + secret, Method: method + secret, HTTPVersion: version, ResolveIP: ip + secret, Body: body + secret,
				Headers: []Header{{hname + secret, hvalue + secret}}, Checks: []APICheck{{ctype, cname + secret, cop, cwant + secret}},
				MaxRedirects: redirects, TimeoutMs: timeout, Once: once, IssuedAtMs: issued}
			if err := marked.Validate(); err != nil && strings.Contains(err.Error(), secret) {
				t.Fatalf("the error repeats the request: %v", err)
			}
			return
		}
		v := got.(*APIParams)
		if len(v.URL) > 2048 || len(v.Headers) > 20 || len(v.Body) > 16384 || len(v.Checks) == 0 || len(v.Checks) > 10 ||
			v.TimeoutMs < 1000 || v.TimeoutMs > 30000 || v.MaxRedirects < 0 || v.MaxRedirects > 5 {
			t.Fatalf("over a limit: %+v", v)
		}
		if APIWriteMethod(v.Method) {
			if !strings.HasPrefix(strings.ToLower(v.URL), "https:") || v.ResolveIP != "" || v.MaxRedirects != 0 || !v.Once || v.IssuedAtMs <= 0 {
				t.Fatalf("a write that breaks a rule passed: %+v", v)
			}
		} else if v.Body != "" || !slices.Contains([]string{"GET", "HEAD", "OPTIONS"}, v.Method) || strings.Contains(strings.ToLower(v.URL), "?_method=") {
			t.Fatalf("a read with a body, or another method, passed: %+v", v)
		}
		again, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		w, err := ParamsFor(KindAPI, "", again)
		if err != nil || !reflect.DeepEqual(w, got) {
			t.Fatalf("sent on: %+v, %v, want %+v", w, err, v)
		}
	})
}

// FuzzParseJSONPath: a path that parses, written in quotes throughout, parses
// to the same steps.
func FuzzParseJSONPath(f *testing.F) {
	for _, s := range []string{"a.b[0].c", `["a.b"].c`, `["a\"]"][1]`, "a[", "a..b", "[*]", "$.a", "名.x", `["\ud800"]`} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		steps, err := ParseJSONPath(s)
		if err != nil {
			return
		}
		var b strings.Builder
		for _, st := range steps {
			if st.IsIndex {
				j, _ := json.Marshal(st.Index)
				b.WriteString("[" + string(j) + "]")
				continue
			}
			j, _ := json.Marshal(st.Key)
			b.WriteString("[" + string(j) + "]")
		}
		if b.Len() > MaxAPICheckNameBytes {
			return // the quotes and escapes made it too long
		}
		again, err := ParseJSONPath(b.String())
		if err != nil || !reflect.DeepEqual(again, steps) {
			t.Fatalf("%q: %v; as %s: %v, %v", s, steps, b.String(), again, err)
		}
	})
}

// FuzzRedirectAllowed: a host is allowed exactly when, label by label from the
// end, it lies in the domain and in none of the excepted names.
func FuzzRedirectAllowed(f *testing.F) {
	f.Add("api.example.com", ".example.com", "shop.example.com")
	f.Add("X.Shop.Example.com.", ".example.com", "shop.example.com")
	f.Add("example.com", "example.com", "example.com")
	f.Add("203.0.113.9", "203.0.113.9", "a.b")
	f.Add("2001:db8::7", "2001:db8::7", "2001:db8::7")
	f.Add("\u212a.example.com", ".example.com", "k.example.com")
	below := func(host, name string) bool { // or the name itself
		h, n := strings.Split(host, "."), strings.Split(name, ".")
		return len(h) >= len(n) && slices.Equal(h[len(h)-len(n):], n)
	}
	f.Fuzz(func(t *testing.T, host, within, name string) {
		if !validWithin(within) || !validWithin(name) || name[0] == '.' {
			return
		}
		got := RedirectAllowed(host, within, []string{name})
		want := false
		if h := strings.TrimSuffix(host, "."); validHost(h) {
			if a, ok := parseIP(h); ok {
				want = a.String() == within && a.String() != name
			} else {
				h = strings.ToLower(h)
				domain, whole := strings.CutPrefix(within, ".")
				want = (h == domain || whole && below(h, domain)) && !below(h, name)
			}
		}
		if got != want {
			t.Fatalf("%q within %q except %q: %v, want %v", host, within, name, got, want)
		}
	})
}
