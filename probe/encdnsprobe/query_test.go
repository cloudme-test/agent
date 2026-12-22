package encdnsprobe

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/miekg/dns"

	"go.cloud.me/test-agent/proto"
)

func TestNewQuery(t *testing.T) {
	for _, c := range []struct {
		name, typ, wantName string
		qtype               uint16
	}{
		{"example.com", "A", "example.com.", dns.TypeA},
		{"example.com.", "HTTPS", "example.com.", dns.TypeHTTPS},
		{"8.8.4.4", "PTR", "4.4.8.8.in-addr.arpa.", dns.TypePTR},
		{"2001:4860:4860::8888", "PTR", "8.8.8.8.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.6.8.4.0.6.8.4.1.0.0.2.ip6.arpa.", dns.TypePTR},
	} {
		for _, pad := range []bool{false, true} {
			q := proto.EncQuery{Name: c.name, Type: c.typ, Padding: pad}
			m, wire, err := newQuery(q, 0)
			if err != nil {
				t.Fatalf("%s %s: %v", c.name, c.typ, err)
			}
			got := new(dns.Msg)
			if err := got.Unpack(wire); err != nil {
				t.Fatal(err)
			}
			if got.Id != 0 || !got.RecursionDesired || got.CheckingDisabled || got.Question[0].Name != c.wantName || got.Question[0].Qtype != c.qtype || m.Id != 0 {
				t.Errorf("%s %s: %+v %v", c.name, c.typ, got.MsgHdr, got.Question)
			}
			opt := got.IsEdns0()
			if opt == nil || opt.UDPSize() != ednsSize || opt.Do() || len(opt.Option) != map[bool]int{false: 0, true: 1}[pad] {
				t.Errorf("%s %s pad %v: opt %v", c.name, c.typ, pad, opt)
			}
			if pad && len(wire)%padBlock != 0 {
				t.Errorf("%s %s: padded query of %d bytes", c.name, c.typ, len(wire))
			}
		}
	}
	_, wire, err := newQuery(proto.EncQuery{Name: "example.com", Type: "A", DO: true, CD: true, NSID: true}, 4242)
	got := new(dns.Msg)
	if err != nil || got.Unpack(wire) != nil || got.Id != 4242 || !got.CheckingDisabled || !got.IsEdns0().Do() {
		t.Fatalf("do/cd/id: %+v, %v", got.MsgHdr, err)
	}
	if o := got.IsEdns0().Option; len(o) != 1 || o[0].Option() != dns.EDNS0NSID {
		t.Errorf("nsid option = %v", o)
	}
	if _, _, err := newQuery(proto.EncQuery{Name: "example.com", Type: "BOGUS"}, 0); err == nil {
		t.Error("unknown type accepted")
	}
}

func TestWithParams(t *testing.T) {
	for _, c := range []struct {
		raw  string
		drop []string
		kv   []string
		want string
	}{
		{"", []string{"dns"}, []string{"dns", "AAAB"}, "dns=AAAB"},
		{"a=1&dns=old&b=2", []string{"dns"}, []string{"dns", "x-y_z"}, "a=1&b=2&dns=x-y_z"},
		{"d%6Es=old&&a=%20", []string{"dns"}, []string{"dns", "n"}, "a=%20&dns=n"},
		{"name=old&type=MX&do=1&cd=1&ct=x", []string{"name", "type", "do", "cd"}, []string{"name", "a b.example", "type", "A"}, "ct=x&name=a+b.example&type=A"},
		{"flag", []string{"dns"}, nil, "flag"},
	} {
		if got := withParams(c.raw, c.drop, c.kv...); got != c.want {
			t.Errorf("withParams(%q) = %q, want %q", c.raw, got, c.want)
		}
	}
}

func TestHeaderHelpers(t *testing.T) {
	for v, want := range map[string]string{
		"application/dns-message":                "application/dns-message",
		" Application/DNS-Message ; charset=bin": "application/dns-message",
		"":                                       "",
		"text/html;charset=utf-8":                "text/html",
	} {
		if got := mediaType(v); got != want {
			t.Errorf("mediaType(%q) = %q, want %q", v, got, want)
		}
	}
	for _, c := range []struct {
		values []string
		want   bool
	}{
		{[]string{`h3=":443"; ma=86400`}, true},
		{[]string{`h2=":443", h3=":8443"`}, true},
		{[]string{`h3-29=":443"`, `h2=":443"`}, false},
		{[]string{"clear"}, false},
		{nil, false},
	} {
		if got := offersH3(c.values); got != c.want {
			t.Errorf("offersH3(%q) = %v", c.values, got)
		}
	}
	if got := flags(true, false, true, true, false, true); !slices.Equal(got, []string{"aa", "rd", "ra", "cd"}) {
		t.Errorf("flags = %v", got)
	}
	if got := flags(false, false, false, false, false, false); got == nil || len(got) != 0 {
		t.Errorf("no flags = %#v, want an empty list", got)
	}
	if got := printable("a\x00b\tc\u200bd\xffé", 256); got != "abcdé" {
		t.Errorf("printable = %q", got)
	}
	if got := printable(strings.Repeat("é", 10), 5); got != "éé" {
		t.Errorf("printable cut = %q", got)
	}
	if got := nsid("zz"); got != "" {
		t.Errorf("nsid of bad hex = %q", got)
	}
}

// TestLaterDeadline: the later queries end min(250 ms, a tenth of the time
// left) before the task's deadline; without a deadline there is none.
func TestLaterDeadline(t *testing.T) {
	start := time.Now()
	for _, c := range []struct{ timeout, margin time.Duration }{
		{10 * time.Second, 250 * time.Millisecond}, {2 * time.Second, 200 * time.Millisecond}, {time.Second, 100 * time.Millisecond},
	} {
		ctx, cancel := context.WithDeadline(context.Background(), start.Add(c.timeout))
		if got := laterDeadline(ctx, start); !got.Equal(start.Add(c.timeout - c.margin)) {
			t.Errorf("%v: later deadline %v before the deadline, want %v", c.timeout, start.Add(c.timeout).Sub(got), c.margin)
		}
		cancel()
	}
	if got := laterDeadline(context.Background(), start); !got.IsZero() {
		t.Errorf("no deadline: %v", got)
	}
}

// TestEscaped: what is not printable becomes \DDD per byte, the rest stays.
func TestEscaped(t *testing.T) {
	for in, want := range map[string]string{
		"example.com.":   "example.com.",
		"a\x00b":         `a\000b`,
		"tab\there":      `tab\009here`,
		"evil\u202ecom.": `evil\226\128\174com.`,
		"zw\u200bj":      `zw\226\128\139j`,
		"bad\xffbyte":    `bad\255byte`,
		"é \\\"q\\\"":    `é \"q\"`,
	} {
		if got := escaped(in); got != want {
			t.Errorf("escaped(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestAnswerJSONEscapes: names and data of a JSON API answer are escaped.
func TestAnswerJSONEscapes(t *testing.T) {
	a, err := answerJSON([]byte(`{"Status":0,"Answer":[{"name":"evil\u202ecom.","type":16,"TTL":1,"data":"\"a\u0000b\u0007\" é"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if r := a.Answers[0]; r.Name != `evil\226\128\174com.` || r.Data != `"a\000b\007" é` || r.Type != "TXT" {
		t.Errorf("record = %+v", r)
	}
}

func TestAnswerJSONTypes(t *testing.T) {
	a, err := answerJSON([]byte(`{"Status":2,"AD":true,"Answer":[{"name":"e.","type":65,"TTL":1,"data":"1 . alpn=h2"},{"name":"e.","type":65280,"TTL":1,"data":"x"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if a.Rcode != "SERVFAIL" || !slices.Equal(a.Flags, []string{"ad"}) || a.Answers[0].Type != "HTTPS" || a.Answers[1].Type != "TYPE65280" {
		t.Errorf("answer = %+v", a)
	}
	if _, err := answerJSON([]byte(`[1,2]`)); !isFailure(err, proto.CodeDNSFailed, proto.ReasonDNSMalformed) {
		t.Errorf("array: %v", err)
	}
	a, _ = answerJSON([]byte(`{"Status":0}`))
	if a == nil || a.Answers == nil || len(a.Answers) != 0 || a.Rcode != "NOERROR" {
		t.Errorf("empty answer = %+v", a)
	}
}

// TestTimeLeft: another query may start only before the later deadline (and
// always without one).
func TestTimeLeft(t *testing.T) {
	if !timeLeft(time.Time{}) || !timeLeft(time.Now().Add(time.Hour)) || timeLeft(time.Now().Add(-time.Millisecond)) {
		t.Fatal("timeLeft")
	}
}
