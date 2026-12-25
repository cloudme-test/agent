package apiprobe

import (
	"context"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"go.cloud.me/test-agent/proto"
)

// answer is a complete response with a JSON body.
func answer(status int, body string) response {
	return response{got: true, complete: true, status: status, totalMs: 123.456, body: []byte(body), header: http.Header{
		"Content-Type": {"application/json; charset=utf-8"}, "Vary": {"Origin", "Accept"}, "X-Empty": {""}}}
}

func check(t *testing.T, c proto.APICheck, r response) proto.APICheckResult {
	t.Helper()
	p := proto.APIParams{URL: "https://example.com/", Checks: []proto.APICheck{c}}
	p.Normalize()
	if err := p.Validate(); err != nil {
		t.Fatalf("%+v: %v", c, err)
	}
	out := evaluate(context.Background(), p.Checks, r)
	if len(out) != 1 {
		t.Fatalf("%d results for one check", len(out))
	}
	return out[0]
}

const doc = ` { "a": {"b": [ {"c": "x"}, {"c": null, "d.e": false} ], "n": 10000000000000001, "z": 0, "f": 1.50, "e": 1e2,
	"s": "10", "t": "h\u00e9 \"q\"", "list": [ 1, "two", {"k": true} ], "": "empty"}, "a.b": {"c": 7}, "dup": 1, "dup": 2, "\u006bey": "esc"} `

func TestEvaluate(t *testing.T) {
	ok := func(actual string) proto.APICheckResult { return proto.APICheckResult{OK: true, Actual: actual} }
	no := func(actual, reason string) proto.APICheckResult {
		return proto.APICheckResult{Actual: actual, Reason: reason}
	}
	for _, c := range []struct {
		typ, name, op, want string
		res                 proto.APICheckResult
	}{
		{"status", "", "in", "200", ok("200")},
		{"status", "", "in", "200,201,300-399", ok("200")},
		{"status", "", "in", "201, 300-399", no("200", "")},
		{"status", "", "in", "100-199,200-299", ok("200")},
		{"time", "", "lte", "124", ok("123.456")},
		{"time", "", "lte", "123", no("123.456", "")},

		{"header", "content-TYPE", "exists", "", ok("application/json; charset=utf-8")},
		{"header", "Content-Type", "eq", "application/json", no("application/json; charset=utf-8", "")},
		{"header", "Content-Type", "contains", "json", ok("application/json; charset=utf-8")},
		{"header", "Vary", "eq", "Accept", ok("Origin, Accept")},
		{"header", "Vary", "eq", "accept", no("Origin, Accept", "")},
		{"header", "Vary", "contains", "cep", ok("Origin, Accept")},
		{"header", "Vary", "contains", "Origin, Accept", no("Origin, Accept", "")},
		{"header", "X-Empty", "exists", "", ok("")},
		{"header", "X-Empty", "eq", "", ok("")},
		{"header", "X-None", "exists", "", no("", "missing")},
		{"header", "X-None", "eq", "", no("", "missing")},

		{"body", "", "contains", `"two"`, ok("")},
		{"body", "", "contains", "three", no("", "")},
		{"body", "", "not_contains", "three", ok("")},
		{"body", "", "not_contains", `"two"`, no("", "")},

		{"json", "a.b[0].c", "eq", "x", ok("x")},
		{"json", "a.b[0].c", "ne", "x", no("x", "")},
		{"json", "a.b[0].c", "ne", "y", ok("x")},
		{"json", "a.b[1].c", "exists", "", ok("null")},
		{"json", "a.b[1].c", "eq", "null", ok("null")},
		{"json", `a.b[1]["d.e"]`, "eq", "false", ok("false")},
		{"json", `["a.b"].c`, "eq", "7", ok("7")},
		{"json", "a.z", "exists", "", ok("0")},
		{"json", "a.z", "eq", "0", ok("0")},
		{"json", "a.n", "exists", "", ok("10000000000000001")},
		{"json", "a.n", "eq", "10000000000000001", ok("10000000000000001")},
		{"json", "a.n", "eq", "10000000000000000", no("10000000000000001", "")},
		{"json", "a.n", "gt", "10000000000000000", ok("10000000000000001")},
		{"json", "a.n", "lt", "10000000000000001", no("10000000000000001", "")},
		{"json", "a.f", "eq", "1.5", ok("1.50")},
		{"json", "a.f", "ne", "1.5", no("1.50", "")},
		{"json", "a.e", "eq", "100", ok("1e2")},
		{"json", "a.e", "gt", "99.9", ok("1e2")},
		{"json", "a.e", "lt", "-1", no("1e2", "")},
		{"json", "a.s", "eq", "10", ok("10")},
		{"json", "a.s", "eq", "10.0", no("10", "")}, // a string is no number
		{"json", "a.s", "gt", "1", no("10", "not_number")},
		{"json", "a.b[1].c", "lt", "1", no("null", "not_number")},
		{"json", "a.t", "eq", `hé "q"`, ok(`hé "q"`)},
		{"json", "a.t", "contains", `"q`, ok(`hé "q"`)},
		{"json", `a[""]`, "eq", "empty", ok("empty")},
		{"json", "a.list", "eq", `[1,"two",{"k":true}]`, ok(`[1,"two",{"k":true}]`)},
		{"json", "a.list", "contains", "two", ok(`[1,"two",{"k":true}]`)},
		{"json", "a.list", "contains", "three", no(`[1,"two",{"k":true}]`, "")},
		{"json", "a.list[2].k", "eq", "true", ok("true")},
		{"json", "a.list[3]", "exists", "", no("", "missing")},
		{"json", "a.list.two", "exists", "", no("", "missing")},
		{"json", "a.b[0].c.d", "exists", "", no("", "missing")},
		{"json", "a[0]", "exists", "", no("", "missing")},
		{"json", "a.nope", "ne", "x", no("", "missing")},
		{"json", "a.nope", "gt", "1", no("", "missing")},
		{"json", "A", "exists", "", no("", "missing")},
		{"json", "dup", "eq", "2", ok("2")},
		{"json", "key", "eq", "esc", ok("esc")},
	} {
		got := check(t, proto.APICheck{Type: c.typ, Name: c.name, Op: c.op, Want: c.want}, answer(200, doc))
		if got != c.res {
			t.Errorf("%s %s %s %q: %+v, want %+v", c.typ, c.name, c.op, c.want, got, c.res)
		}
	}
}

// What cannot be judged fails with its reason, never by a guess.
func TestEvaluateWithoutAWholeBody(t *testing.T) {
	status := proto.APICheck{Type: "status", Op: "in", Want: "200"}
	timed := proto.APICheck{Type: "time", Op: "lte", Want: "1000"}
	header := proto.APICheck{Type: "header", Name: "Vary", Op: "exists"}
	has := proto.APICheck{Type: "body", Op: "contains", Want: "abc"}
	hasnt := proto.APICheck{Type: "body", Op: "not_contains", Want: "abc"}
	js := proto.APICheck{Type: "json", Name: "a", Op: "exists"}
	with := func(body string, edit func(r *response)) response {
		r := answer(200, body)
		edit(&r)
		return r
	}
	none := func(*response) {}
	truncated := func(r *response) { r.truncated = true }
	encoded := func(r *response) { r.encoded = true }
	broken := func(r *response) { r.complete = false }
	for _, c := range []struct {
		name   string
		r      response
		c      proto.APICheck
		ok     bool
		reason string
	}{
		{"text", with("abc", none), js, false, "not_json"},
		{"empty", with("", none), js, false, "not_json"},
		{"two values", with(`{"a":1} {"a":2}`, none), js, false, "not_json"},
		{"cut JSON", with(`{"a":1`, none), js, false, "not_json"},
		{"NaN", with(`{"a":NaN}`, none), js, false, "not_json"},
		{"a mark in front", with("\ufeff{\"a\":1}", none), js, true, ""},
		{"truncated", with(`{"a":1}`, truncated), js, false, "truncated"},
		{"truncated, found", with("xabcx", truncated), has, true, ""},
		{"truncated, not found", with("x", truncated), has, false, "truncated"},
		{"truncated, none so far", with("x", truncated), hasnt, false, "truncated"},
		{"truncated, found one", with("abc", truncated), hasnt, false, ""},
		{"truncated status", with("x", truncated), status, true, ""},
		{"encoded", with(`{"a":1}`, encoded), js, false, "encoded"},
		{"encoded text", with("abc", encoded), has, false, "encoded"},
		{"encoded, not", with("x", encoded), hasnt, false, "encoded"},
		{"encoded status", with("x", encoded), status, true, ""},
		{"broken off", with(`{"a":1}`, broken), js, false, "no_response"},
		{"broken off text", with("abc", broken), has, false, "no_response"},
		{"broken off, not", with("x", broken), hasnt, false, "no_response"},
		{"broken off status", with("x", broken), status, true, ""},
		{"broken off header", with("x", broken), header, true, ""},
		{"broken off time", with("x", broken), timed, false, "no_response"},
		{"no response", response{}, status, false, "no_response"},
		{"no response time", response{}, timed, false, "no_response"},
		{"no response header", response{}, header, false, "no_response"},
		{"no response text", response{}, hasnt, false, "no_response"},
		{"no response json", response{}, js, false, "no_response"},
	} {
		got := check(t, c.c, c.r)
		if got.OK != c.ok || got.Reason != c.reason {
			t.Errorf("%s: %+v, want ok %v reason %q", c.name, got, c.ok, c.reason)
		}
		if c.reason != "" && got.Actual != "" {
			t.Errorf("%s: a value %q next to the reason", c.name, got.Actual)
		}
	}
}

func TestActualIsCut(t *testing.T) {
	js := proto.APICheck{Type: "json", Name: "a", Op: "exists"}
	for _, c := range []struct {
		value string
		want  string
		cut   bool
	}{
		{strings.Repeat("x", 256), strings.Repeat("x", 256), false},
		{strings.Repeat("x", 257), strings.Repeat("x", 256), true},
		{strings.Repeat("名", 86), strings.Repeat("名", 85), true}, // 258 bytes: the 86th does not fit
		{"a" + strings.Repeat("é", 128), "a" + strings.Repeat("é", 127), true},
		{"\xff" + strings.Repeat("x", 255), "\ufffd" + strings.Repeat("x", 253), true}, // no UTF-8: the mark takes 3 bytes
	} {
		got := check(t, js, answer(200, `{"a":"`+c.value+`"}`))
		if got.Actual != c.want || got.Cut != c.cut || !got.OK {
			t.Errorf("%d bytes: %d bytes, cut %v, %+v", len(c.value), len(got.Actual), got.Cut, got)
		}
		if len(got.Actual) > proto.MaxAPIActualBytes || !utf8.ValidString(got.Actual) {
			t.Errorf("actual of %d bytes, valid %v", len(got.Actual), utf8.ValidString(got.Actual))
		}
	}
	r := answer(200, "")
	r.header["X-Long"] = []string{strings.Repeat("y", 300)}
	if got := check(t, proto.APICheck{Type: "header", Name: "x-long", Op: "exists"}, r); len(got.Actual) != 256 || !got.Cut {
		t.Errorf("header: %d bytes, cut %v", len(got.Actual), got.Cut)
	}
}

func TestEvaluateKeepsTheOrder(t *testing.T) {
	got := evaluate(context.Background(), []proto.APICheck{{Type: "status", Op: "in", Want: "404"}, {Type: "body", Op: "contains", Want: "a"}}, answer(200, "a"))
	if !reflect.DeepEqual(got, []proto.APICheckResult{{Actual: "200"}, {OK: true}}) {
		t.Errorf("%+v", got)
	}
	if got := evaluate(context.Background(), nil, response{}); got == nil || len(got) != 0 {
		t.Errorf("no checks: %#v, want an empty list", got)
	}
}

func TestCompareNumbers(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{
		{"0", "-0", 0}, {"0", "0.000e9", 0}, {"1", "1.0", 0}, {"1e2", "100", 0}, {"100e-2", "1", 0}, {"0.001", "1E-3", 0},
		{"1", "2", -1}, {"9", "10", -1}, {"-9", "-10", 1}, {"-1", "1", -1}, {"0", "0.1", -1}, {"-0.1", "0", -1},
		{"1.1", "1.10000000000000000000000001", -1}, {"12345678901234567890", "12345678901234567891", -1},
		{"1e400", "1e399", 1}, {"1e-400", "0", 1}, {"1e999999999999999999999", "2", 1}, {"1e-999999999999999999999", "2", -1},
		{"-1e999999999999999999999", "2", -1}, {"0e999999999999999999999", "0", 0},
	} {
		if got := compareNumbers(c.a, c.b); got != c.want {
			t.Errorf("%s against %s: %d, want %d", c.a, c.b, got, c.want)
		}
		if got := compareNumbers(c.b, c.a); got != -c.want {
			t.Errorf("%s against %s: %d, want %d", c.b, c.a, got, -c.want)
		}
	}
}
