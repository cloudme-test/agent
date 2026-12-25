package apiprobe

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"math"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.cloud.me/test-agent/proto"
)

// response is what the checks look at.
type response struct {
	got       bool // a response came
	complete  bool // its body came to an end, or to proto.MaxBodyBytes
	status    int
	header    http.Header
	totalMs   float64
	body      []byte // at most proto.MaxBodyBytes
	truncated bool   // there was more
	encoded   bool   // Content-Encoding: body is not its text
}

// evaluate makes the checks, which are valid, and returns one result for each
// in their order. A check that cannot be judged fails and says why. The checks
// of the body take their time; those that ctx leaves no time for find no
// response, as when the body itself did not come in time.
func evaluate(ctx context.Context, checks []proto.APICheck, r response) []proto.APICheckResult {
	out := make([]proto.APICheckResult, len(checks))
	doc := document{body: r.body}
	for i, c := range checks {
		switch {
		case !r.got:
			out[i].Reason = proto.APIReasonNoResponse
		case c.Type == proto.APICheckStatus:
			out[i] = checkStatus(c, r.status)
		case c.Type == proto.APICheckHeader:
			out[i] = checkHeader(c, r.header)
		case !r.complete || ctx.Err() != nil:
			out[i].Reason = proto.APIReasonNoResponse
		case c.Type == proto.APICheckTime:
			out[i] = checkTime(c, r.totalMs)
		case r.encoded:
			out[i].Reason = proto.APIReasonEncoded
		case c.Type == proto.APICheckBody:
			out[i] = checkBody(c, r)
		case r.truncated:
			out[i].Reason = proto.APIReasonTruncated
		case !doc.valid():
			out[i].Reason = proto.APIReasonNotJSON
		default:
			out[i] = checkJSON(ctx, c, doc.body)
		}
	}
	return out
}

// result is a check that was judged, with the value it found.
func result(ok bool, actual string) proto.APICheckResult {
	s, more := cut(actual, proto.MaxAPIActualBytes)
	return proto.APICheckResult{OK: ok, Actual: s, Cut: more}
}

// cut returns s as valid UTF-8 of at most n bytes, and whether it left anything
// out.
func cut(s string, n int) (string, bool) {
	s = strings.ToValidUTF8(s, "\ufffd")
	if len(s) <= n {
		return s, false
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n], true
}

func checkStatus(c proto.APICheck, status int) proto.APICheckResult {
	set, _ := proto.ParseStatusSet(c.Want)
	ok := false
	for _, r := range set {
		ok = ok || status >= r.From && status <= r.To
	}
	return result(ok, strconv.Itoa(status))
}

func checkTime(c proto.APICheck, totalMs float64) proto.APICheckResult {
	want, _ := strconv.Atoi(c.Want)
	return result(totalMs <= float64(want), strconv.FormatFloat(math.Round(totalMs*1000)/1000, 'f', -1, 64))
}

func checkHeader(c proto.APICheck, h http.Header) proto.APICheckResult {
	values := h.Values(c.Name)
	if len(values) == 0 {
		return proto.APICheckResult{Reason: proto.APIReasonMissing}
	}
	ok := c.Op == proto.APIOpExists
	for _, v := range values {
		switch c.Op {
		case proto.APIOpEq:
			ok = ok || v == c.Want
		case proto.APIOpContains:
			ok = ok || strings.Contains(v, c.Want)
		}
	}
	return result(ok, strings.Join(values, ", "))
}

func checkBody(c proto.APICheck, r response) proto.APICheckResult {
	found := bytes.Contains(r.body, []byte(c.Want))
	if !found && r.truncated {
		return proto.APICheckResult{Reason: proto.APIReasonTruncated} // it may be in the rest
	}
	return proto.APICheckResult{OK: found == (c.Op == proto.APIOpContains)}
}

// document is a body that is looked at as JSON, checked once however many
// checks there are.
type document struct {
	body    []byte
	checked bool
	ok      bool
}

func (d *document) valid() bool {
	if !d.checked {
		d.body = bytes.TrimPrefix(d.body, []byte("\ufeff")) // a byte order mark: browsers skip it too
		d.checked, d.ok = true, json.Valid(d.body)
	}
	return d.ok
}

func checkJSON(ctx context.Context, c proto.APICheck, doc []byte) proto.APICheckResult {
	steps, _ := proto.ParseJSONPath(c.Name)
	raw, ok := find(ctx, doc, steps)
	if ctx.Err() != nil {
		return proto.APICheckResult{Reason: proto.APIReasonNoResponse}
	}
	if !ok {
		return proto.APICheckResult{Reason: proto.APIReasonMissing}
	}
	number := raw[0] == '-' || raw[0] >= '0' && raw[0] <= '9'
	var v string
	switch raw[0] {
	case '"':
		v = unquote(raw)
	case '{', '[':
		var b bytes.Buffer
		_ = json.Compact(&b, raw)
		v = b.String()
	default:
		v = string(raw)
	}
	equal := func() bool {
		return v == c.Want || number && proto.JSONNumber(c.Want) && compareNumbers(v, c.Want) == 0
	}
	switch c.Op {
	case proto.APIOpExists:
		return result(true, v)
	case proto.APIOpEq:
		return result(equal(), v)
	case proto.APIOpNe:
		return result(!equal(), v)
	case proto.APIOpContains:
		return result(strings.Contains(v, c.Want), v)
	}
	if !number {
		r := result(false, v)
		r.Reason = proto.APIReasonNotNumber
		return r
	}
	order := compareNumbers(v, c.Want)
	return result(c.Op == proto.APIOpGt && order > 0 || c.Op == proto.APIOpLt && order < 0, v)
}

// compareNumbers compares two JSON numbers exactly, digit by digit: an ID above
// 2^53 is not rounded to its neighbour, and an exponent of any size costs
// nothing.
func compareNumbers(a, b string) int {
	x, y := readNumber(a), readNumber(b)
	if x.sign != y.sign || x.sign == 0 {
		return cmp.Compare(x.sign, y.sign)
	}
	c := cmp.Compare(x.point, y.point)
	if c == 0 {
		c = strings.Compare(x.digits, y.digits)
	}
	return c * x.sign
}

// number is sign * 0.digits * 10^point, digits without zeros at either end.
type number struct {
	sign   int
	digits string
	point  int64
}

func readNumber(s string) number {
	n := number{sign: 1}
	if s[0] == '-' {
		n.sign, s = -1, s[1:]
	}
	if i := strings.IndexAny(s, "eE"); i >= 0 {
		n.point = readExponent(s[i+1:])
		s = s[:i]
	}
	whole, fraction, _ := strings.Cut(s, ".")
	n.point += int64(len(whole))
	digits := strings.TrimLeft(whole+fraction, "0")
	n.point -= int64(len(whole) + len(fraction) - len(digits))
	n.digits = strings.TrimRight(digits, "0")
	if n.digits == "" {
		return number{}
	}
	return n
}

// readExponent reads an exponent and stops counting far beyond what the digits
// of a body can make up for.
func readExponent(s string) int64 {
	const far = 1 << 40
	negative := s[0] == '-'
	var n int64
	for _, c := range strings.TrimLeft(s, "+-") {
		n = min(n*10+int64(c-'0'), far)
	}
	if negative {
		return -n
	}
	return n
}
