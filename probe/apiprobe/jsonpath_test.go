package apiprobe

import (
	"bytes"
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"go.cloud.me/test-agent/proto"
)

// lookUp is what find must agree with: the whole document decoded by
// encoding/json, numbers as they are written.
func lookUp(t *testing.T, body []byte, steps []proto.JSONStep) (any, bool) {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		t.Skip() // valid, but more than encoding/json takes apart
	}
	for _, s := range steps {
		if s.IsIndex {
			a, ok := v.([]any)
			if !ok || s.Index >= len(a) {
				return nil, false
			}
			v = a[s.Index]
			continue
		}
		o, ok := v.(map[string]any)
		if !ok {
			return nil, false
		}
		if v, ok = o[s.Key]; !ok {
			return nil, false
		}
	}
	return v, true
}

// FuzzFind: in every valid document find returns what decoding all of it would.
func FuzzFind(f *testing.F) {
	f.Add(doc, "a.b[1]")
	f.Add(doc, `["a.b"].c`)
	f.Add(`{"a":1,"a":{"b":[]},"\u0061":[1,2]}`, "a[1]")
	f.Add(`[[],{},"]",{"}":"\\\""}]`, `[3]["}"]`)
	f.Add("[1,2 , 3\n]", "[2]")
	f.Add(`{"\u00e9\ud83d\ude00":1,"\ud83dx":2,"\ud83d\u0061":3,"a\/\"\\\b\f\n\r\t":4}`, `["\u00e9\ud83d\ude00"]`)
	f.Add(`{"\ud83d\u0061":3,"\uD83D\uDE00":4}`, "[\"\ufffda\"]")
	f.Add(`{"a\/\"\\\b\f\n\r\t":4}`, `["a/\"\\\b\f\n\r\t"]`)
	f.Add(`{"a":{"b":1},"a":{"c":2}}`, "a.b")
	f.Add(`"text"`, "a")
	f.Add(`{"a\\b":1,"a\b":2}`, `["a\\b"]`)
	f.Add("{\"\xff\":1}", `["`+"\ufffd"+`"]`)
	f.Fuzz(func(t *testing.T, body, path string) {
		steps, err := proto.ParseJSONPath(path)
		if err != nil || !json.Valid([]byte(body)) {
			return
		}
		want, there := lookUp(t, []byte(body), steps)
		raw, ok := find(context.Background(), []byte(body), steps)
		if ok != there {
			t.Fatalf("%q in %q: found %v, want %v", path, body, ok, there)
		}
		if !ok {
			return
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		var got any
		if err := dec.Decode(&got); err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("%q in %q: %q = %v, %v, want %v", path, body, raw, got, err, want)
		}
	})
}

// A deep or a long document takes one pass and no memory of its own.
func TestFindInLargeDocuments(t *testing.T) {
	wide := []byte(`{"x":[` + strings.Repeat("0,", 1<<19) + `7],"y":"end"}`)
	steps, _ := proto.ParseJSONPath("x[524288]")
	if raw, ok := find(context.Background(), wide, steps); !ok || string(raw) != "7" {
		t.Errorf("wide: %.20q %v", raw, ok)
	}
	if n := testing.AllocsPerRun(1, func() { find(context.Background(), wide, steps) }); n > 1 {
		t.Errorf("%v allocations", n)
	}
	deep := []byte(strings.Repeat("[", 9000) + strings.Repeat("]", 9000))
	steps, _ = proto.ParseJSONPath("[0][0][0]")
	if raw, ok := find(context.Background(), deep, steps); !ok || len(raw) != 2*(9000-3) {
		t.Errorf("deep: %d bytes, %v", len(raw), ok)
	}
}

// worstAnswers are the largest bodies a check looks at, each made to cost one
// part of the work the most, with a path into it.
func worstAnswers() map[string]struct{ body, path string } {
	const size = proto.MaxBodyBytes
	fill := func(head, unit, tail string) string {
		return head + strings.Repeat(unit, (size-len(head)-len(tail))/len(unit)) + tail
	}
	deep := strings.Repeat(`{"a":`, proto.MaxAPIPathSteps)
	path := strings.Repeat("a.", proto.MaxAPIPathSteps-1) + "a"
	return map[string]struct{ body, path string }{
		"nested, with much in the innermost": {fill(deep+"[", "0,", "0]"+strings.Repeat("}", proto.MaxAPIPathSteps)), path},
		"one name many times, in escapes":    {fill("{", `"\u0061":0,`, `"a":1}`), "a"},
		"names that differ at their end":     {fill("{", `"`+strings.Repeat("a", 40)+`":0,`, `"a":1}`), strings.Repeat("a", 39) + "b"},
		"an array to its last element":       {fill("[", "0,", "1]"), "[1048574]"},
		"empty objects":                      {fill("[", "{},", "{}]"), "[699049]"},
		"one string of escapes":              {fill(`{"a":"`, `\u00e9`, `"}`), "a"},
		"one value with much white space":    {fill(`{"a":[`, "0 , ", "0]}"), "a"},
		"one number":                         {fill(`{"a":`, "1", "}"), "a"},
	}
}

// The largest answer with the most checks is judged in a moment. The slowest of
// these takes a quarter of a second on a server, and about two seconds built for
// ARMv6 or for the smallest routers (MIPS) and run under QEMU. The bound leaves
// room for a busy machine and for the race detector.
func TestTheWorstAnswerIsJudgedInAMoment(t *testing.T) {
	const bound = 10 * time.Second
	for name, c := range worstAnswers() {
		if len(c.body) > proto.MaxBodyBytes || len(c.body) < proto.MaxBodyBytes-64 || !json.Valid([]byte(c.body)) {
			t.Fatalf("%s: %d bytes, valid %v", name, len(c.body), json.Valid([]byte(c.body)))
		}
		p := proto.APIParams{URL: "https://example.com/"}
		for range proto.MaxAPIChecks {
			p.Checks = append(p.Checks, proto.APICheck{Type: "json", Name: c.path, Op: "contains", Want: strings.Repeat("0", proto.MaxAPICheckWantBytes-1) + "x"})
		}
		p.Normalize()
		if err := p.Validate(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		begin := time.Now()
		out := evaluate(t.Context(), p.Checks, answer(200, c.body))
		took := time.Since(begin)
		t.Logf("%-36s %d checks of %d bytes: %v", name, len(out), len(c.body), took.Round(time.Millisecond))
		if took > bound {
			t.Errorf("%s: %v", name, took)
		}
	}
}

// endsAfter is a context that ends after it was looked at n times.
type endsAfter struct {
	context.Context
	n int
}

func (c *endsAfter) Err() error {
	if c.n--; c.n < 0 {
		return context.DeadlineExceeded
	}
	return nil
}

// When the time is up in the middle of a document the check is not judged, and
// the ones after it are not begun.
func TestFindGivesUpWithItsContext(t *testing.T) {
	for name, c := range worstAnswers() {
		steps, err := proto.ParseJSONPath(c.path)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if strings.HasPrefix(name, "one string") || strings.HasPrefix(name, "one number") {
			continue // one word is read to its end
		}
		ctx := &endsAfter{Context: t.Context(), n: 3}
		if raw, ok := find(ctx, []byte(c.body), steps); ok || ctx.n != -1 {
			t.Errorf("%s: %.20q %v, looked at %d times too often", name, raw, ok, -ctx.n-1)
		}
		check := proto.APICheck{Type: "json", Name: c.path, Op: "exists"}
		for _, n := range []int{0, 1, 5} {
			status := proto.APICheck{Type: "status", Op: "in", Want: "200"}
			got := evaluate(&endsAfter{Context: t.Context(), n: n}, []proto.APICheck{check, check, status}, answer(200, c.body))
			if want := (proto.APICheckResult{Reason: "no_response"}); got[1] != want || !got[2].OK || n < 5 && got[0] != want {
				t.Errorf("%s, %d looks: %+v", name, n, got)
			}
		}
	}
}

// FuzzFindGivesUp: wherever it gives up, it does so without reading beyond the
// document.
func FuzzFindGivesUp(f *testing.F) {
	f.Add(doc, "a.b[1]", 1)
	f.Add(`[[],{},"]",{"}":"\\\""}]`, `[3]["}"]`, 0)
	f.Fuzz(func(t *testing.T, body, path string, n int) {
		steps, err := proto.ParseJSONPath(path)
		if err != nil || !json.Valid([]byte(body)) {
			return
		}
		f := finder{ctx: &endsAfter{Context: t.Context(), n: n & 31}, doc: []byte(body), every: 1} // looks as often as it can
		end := f.walk(space(f.doc, 0), steps)
		if f.gone && end != len(f.doc) || space(f.doc, end) != len(f.doc) {
			t.Fatalf("ended at %d of %d, gave up %v", end, len(f.doc), f.gone)
		}
	})
}
