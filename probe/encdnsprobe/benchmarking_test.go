package encdnsprobe

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/netip"
	"testing"
	"time"

	"github.com/miekg/dns"

	"go.cloud.me/test-agent/internal/testcert"
	"go.cloud.me/test-agent/netguard"
)

// benchAnswer is an address of the benchmarking range 198.18.0.0/15, where
// the center's full recursion mode may have its one-time names resolve and
// where fake-ip DNS answers from too (netguard.FakeIP).
const benchAnswer = "198.19.7.9"

// benchReply is q's reply with benchAnswer as its only A record.
func benchReply(t *testing.T, q *dns.Msg) []byte {
	t.Helper()
	m := new(dns.Msg)
	m.SetReply(q)
	m.RecursionAvailable = true
	rr, _ := dns.NewRR(q.Question[0].Name + " 60 IN A " + benchAnswer) // as reply(): runs in the server's goroutine
	m.Answer = append(m.Answer, rr)
	return pack(t, m)
}

// An encrypted resolver's answer is reported as it came: an address in the
// benchmarking range is neither dropped nor turned into a failure the way
// the plain dns kind treats a fake-ip answer of the node's system resolver
// (dnsprobe's localAnswer, netguard.FakeIP). The center compares it with
// the full recursion mode's expected address; the guard only ever sees the
// resolver's own address.
func TestBenchmarkingRangeAnswerUnchanged(t *testing.T) {
	if !netguard.FakeIP(netip.MustParseAddr(benchAnswer)) {
		t.Fatalf("%s should be a fake-ip address for netguard (the case this test is about)", benchAnswer)
	}
	ca := testcert.NewCA(t)

	dot := startDoT(t, ca.Leaf(t, time.Time{}, time.Time{}, "dot.test", "127.0.0.1"), func(_ int, q *dns.Msg) []byte { return benchReply(t, q) })
	res, err := DoT(context.Background(), testEnv(t, newResolver(map[string][]string{"dot.test": {"127.0.0.1"}}), ca.Pool), dotParams("dot.test", dot.port, 2))
	if err != nil {
		t.Fatalf("dot: %v", err)
	}
	if d := res.DNS; d == nil || d.Rcode != "NOERROR" || len(d.Answers) != 1 || d.Answers[0].Type != "A" || d.Answers[0].Data != benchAnswer {
		t.Fatalf("dot: dns = %+v", d)
	}
	for i, q := range res.Queries {
		if q.Rcode != "NOERROR" {
			t.Errorf("dot: query %d = %+v", i, q)
		}
	}

	doh := startDoH(t, dohCert(t, ca), bothProtos, func(_ int, w http.ResponseWriter, r *http.Request, body []byte) {
		if r.Header.Get("Accept") == "application/dns-json" {
			name := r.URL.Query().Get("name")
			w.Header().Set("Content-Type", "application/dns-json")
			fmt.Fprintf(w, `{"Status":0,"RD":true,"RA":true,"Question":[{"name":%q,"type":1}],"Answer":[{"name":%q,"type":1,"TTL":60,"data":%q}]}`,
				name, name+".", benchAnswer)
			return
		}
		wire := body
		if r.Method == http.MethodGet {
			wire, _ = base64.RawURLEncoding.DecodeString(r.URL.Query().Get("dns"))
		}
		q := new(dns.Msg)
		if q.Unpack(wire) != nil {
			http.Error(w, "bad query", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/dns-message")
		w.Write(benchReply(t, q))
	})
	for _, method := range []string{"post", "get", "json"} {
		r := newResolver(map[string][]string{"doh.test": {"127.0.0.1"}})
		res, err := DoH(context.Background(), testEnv(t, r, ca.Pool), dohParams(fmt.Sprintf("https://doh.test:%d/dns-query", doh.port), method, "auto", 1))
		if err != nil {
			t.Fatalf("doh %s: %v", method, err)
		}
		if d := res.DNS; d == nil || d.Rcode != "NOERROR" || len(d.Answers) != 1 || d.Answers[0].Data != benchAnswer {
			t.Fatalf("doh %s: dns = %+v", method, d)
		}
	}
}
