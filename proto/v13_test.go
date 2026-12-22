package proto

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// doq is an agent kind with the parameters of dot and the result of the
// encrypted DNS kinds, and needs the doq capability. It is a default kind
// (community nodes get new kinds on upgrade; the capability keeps router
// builds and older agents out).
func TestDoQKindContract(t *testing.T) {
	doq := Kind("doq")
	if !doq.Valid() || !slices.Contains(AllKinds(), doq) {
		t.Fatalf("doq is not an agent kind: %v", AllKinds())
	}
	if !slices.Contains(DefaultKinds(), doq) || slices.Contains(OptInKinds(), doq) || slices.Contains(OfficialOnlyKinds(), doq) {
		t.Errorf("doq: default %v, opt-in %v, official-only %v; want default", DefaultKinds(), OptInKinds(), OfficialOnlyKinds())
	}
	// The tls kind is tested in tls_test.go.
	p, err := ParamsFor(doq, "dns.example.com", json.RawMessage(`{"name":"example.com"}`))
	if err != nil {
		t.Fatal(err)
	}
	dot, ok := p.(*DoTParams)
	if !ok || dot.Host != "dns.example.com" || dot.Port != 853 || dot.Name != "example.com" {
		t.Fatalf("doq params %T %+v, want the DoT parameters with port 853", p, p)
	}
	if r, err := NewResult(doq); err != nil {
		t.Fatal(err)
	} else if _, ok := r.(*EncDNSResult); !ok {
		t.Fatalf("doq result %T, want *EncDNSResult", r)
	}
	for _, c := range []struct {
		target string
		ipv    int
		want   []Capability
	}{
		{"dns.example.com", 0, []Capability{"doq"}},
		{"9.9.9.9", 0, []Capability{"doq", "ipv4"}},
		{"dns.example.com", 6, []Capability{"doq", "ipv6"}},
	} {
		p, err := ParamsFor(doq, c.target, json.RawMessage(`{"name":"example.com"}`))
		if err != nil {
			t.Fatal(err)
		}
		if got := RequiredCapabilities(doq, c.ipv, p); !slices.Equal(got, c.want) {
			t.Errorf("RequiredCapabilities(doq, %d, %s) = %v, want %v", c.ipv, c.target, got, c.want)
		}
	}
	if got := RequiredCapabilities(doq, 0, nil); !slices.Equal(got, []Capability{"doq"}) {
		t.Errorf("doq without params: %v", got)
	}
}

// Receivers take Perf v1 and v2 (v2 adds the tail of the wake-up delay); a v1
// that carries the v2 fields, and any other version, is not well formed.
func TestPerfV1AndV2(t *testing.T) {
	const v1 = `"cpus":2,"tls_us":9000,"parse_us":150,"wake_us":200,"wake_p90_us":600,"sleep_p90_us":400,"load1":0.3`
	for _, c := range []struct {
		doc  string
		want bool
	}{
		{`{"v":1,` + v1 + `}`, true},
		{`{"v":2,` + v1 + `,"wake_p99_us":4000,"wake_over_1ms_share":0.012}`, true},
		{`{"v":2,"cpus":2,"tls_us":9000,"parse_us":150,"wake_us":0,"wake_p90_us":0,"sleep_p90_us":400,"load1":0.3}`, true}, // a platform without the wake-up delay
		{`{"v":2,` + v1 + `}`, false}, // a wake-up delay without its tail
		{`{"v":2,` + v1 + `,"wake_p99_us":4000,"wake_over_1ms_share":1}`, true},
		{`{"v":2,` + v1 + `,"wake_p99_us":599}`, false}, // p99 below p90
		{`{"v":2,` + v1 + `,"wake_p99_us":10000001}`, false},
		{`{"v":2,` + v1 + `,"wake_p99_us":4000,"wake_over_1ms_share":1.5}`, false},
		{`{"v":2,` + v1 + `,"wake_p99_us":4000,"wake_over_1ms_share":-0.1}`, false},
		{`{"v":1,` + v1 + `,"wake_p99_us":4000}`, false}, // v1 does not have the tail
		{`{"v":1,` + v1 + `,"wake_over_1ms_share":0.5}`, false},
		{`{"v":3,` + v1 + `}`, false},
	} {
		var p Perf
		if err := json.Unmarshal([]byte(c.doc), &p); err != nil {
			t.Fatalf("%s: %v", c.doc, err)
		}
		if p.WellFormed() != c.want {
			t.Errorf("%s: well formed %v, want %v", c.doc, p.WellFormed(), c.want)
		}
	}
	// A v1 measurement encodes as before: the v2 fields are omitted.
	b, err := json.Marshal(validPerf())
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"v":1,` + `"cpus":2,"tls_us":9000,"parse_us":150,"wake_us":200,"wake_p90_us":600,"sleep_p90_us":400,"load1":0.3}`; string(b) != want {
		t.Errorf("v1 encodes as %s, want %s", b, want)
	}
}

// The new result fields are optional, so a result of an older agent decodes as
// before and a new one round-trips; a receiver that does not know them ignores
// them.
func TestV13ResultFields(t *testing.T) {
	var tc struct {
		RxClock string  `json:"rx_clock"`
		TCPRTT  []int64 `json:"tcp_rtt_us"`
	}
	if err := json.Unmarshal([]byte(`{"resolved_ip":"192.0.2.1","stats":{"sent":2},"rx_clock":"user","tcp_rtt_us":[812,-1]}`), &tc); err != nil ||
		tc.RxClock != "user" || !slices.Equal(tc.TCPRTT, []int64{812, -1}) {
		t.Fatalf("tcping: %+v %v", tc, err)
	}
	var got TCPingResult
	in := `{"resolved_ip":"192.0.2.1","stats":{"sent":2,"received":1,"loss_pct":50,"min_ms":1,"avg_ms":1,"max_ms":1,"jitter_ms":0},"rx_clock":"user","tcp_rtt_us":[812,-1]}`
	if err := json.Unmarshal([]byte(in), &got); err != nil {
		t.Fatal(err)
	}
	if out, _ := json.Marshal(got); string(out) != in {
		t.Errorf("tcping round trip:\n got %s\nwant %s", out, in)
	}
	for name, in := range map[string]string{
		"trace":       `{"resolved_ip":"192.0.2.1","protocol":"icmp","reached":true,"hops":[],"rx_clock":"kernel"}`,
		"mtr":         `{"resolved_ip":"192.0.2.1","protocol":"tcp","rounds":1,"hops":[],"rx_clock":"mixed"}`,
		"http timing": `{"dns_ms":1,"connect_ms":2,"tls_ms":3,"ttfb_ms":4,"download_ms":1,"total_ms":11,"tcp_rtt_us":1830}`,
		"http tls":    `{"version":"TLS 1.3","cipher":"TLS_AES_128_GCM_SHA256","certs":[],"verified":false,"leaf_spki":"47DEQpj8HBSa-_TImW-5JCeuQeRkm5NMpJWZG3hSuFU"}`,
		"enc result":  `{"server":{"host":"dns.example.com","port":853},"timing":{"dns_ms":1,"connect_ms":0,"tls_ms":0,"first_query_ms":0,"cold_ms":0,"total_ms":1},"queries":[],"bootstrap_class":"unexpected_public","bootstrap_ips":["203.0.113.7"]}`,
	} {
		var v any
		switch name {
		case "trace":
			v = &TraceResult{}
		case "mtr":
			v = &MTRResult{}
		case "http timing":
			v = &HTTPTiming{}
		case "http tls":
			v = &TLSInfo{}
		case "enc result":
			v = &EncDNSResult{}
		}
		if err := json.Unmarshal([]byte(in), v); err != nil {
			t.Fatal(err)
		}
		if out, _ := json.Marshal(v); string(out) != in {
			t.Errorf("%s round trip:\n got %s\nwant %s", name, out, in)
		}
	}
	// An older agent's results encode as before: nothing new appears.
	for name, v := range map[string]any{
		"tcping": TCPingResult{}, "trace": TraceResult{}, "mtr": MTRResult{}, "timing": HTTPTiming{},
		"tls": TLSInfo{}, "encdns": EncDNSResult{},
	} {
		b, _ := json.Marshal(v)
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatal(err)
		}
		for _, k := range []string{"rx_clock", "tcp_rtt_us", "verified", "leaf_spki", "bootstrap_class", "bootstrap_ips"} {
			if _, ok := m[k]; ok {
				t.Errorf("%s: an empty result sends %s: %s", name, k, b)
			}
		}
	}
}

// The encrypted DNS TLS session keeps its JSON: verified always sent (its own
// field, not the optional one of TLSInfo), leaf_spki when known.
func TestEncDNSTLSJSONUnchanged(t *testing.T) {
	var s EncDNSTLS
	in := `{"version":"TLS 1.3","cipher":"x","certs":[],"verified":false,"verify_error":"expired","leaf_spki":"k"}`
	if err := json.Unmarshal([]byte(in), &s); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(s)
	var got, want map[string]any
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	_ = json.Unmarshal([]byte(in), &want)
	if len(got) != len(want) {
		t.Fatalf("got %s, want the keys of %s", b, in)
	}
	for k, v := range want {
		if got[k] == nil && v != nil || (k != "certs" && got[k] != v) {
			t.Errorf("%s = %v, want %v (%s)", k, got[k], v, b)
		}
	}
	if b, _ := json.Marshal(EncDNSTLS{}); !strings.Contains(string(b), `"verified":false`) {
		t.Errorf("an empty session must still send verified: %s", b)
	}
}
