package schemacheck

import (
	"testing"

	"go.cloud.me/test-agent/proto"
)

// Agents 1.3: the JSON Schemas carry the new optional fields, and the
// documents of older agents (without them) stay valid.
func TestV13ResultSchemas(t *testing.T) {
	stats := `"stats":{"sent":2,"received":1,"loss_pct":50,"min_ms":1,"avg_ms":1,"max_ms":1,"jitter_ms":0}`
	timing := `"timing":{"dns_ms":1,"connect_ms":2,"tls_ms":3,"ttfb_ms":4,"download_ms":1,"total_ms":11`
	httpRes := func(timingTail, tls string) string {
		return `{"url":"https://example.com/","status":200,"proto":"HTTP/2.0","remote_ip":"192.0.2.1",` + timing + timingTail +
			`},"body_bytes":1,"truncated":false,"speed_bps":1` + tls + `}`
	}
	tlsWith := func(extra string) string {
		return `,"tls":{"version":"TLS 1.3","cipher":"TLS_AES_128_GCM_SHA256","certs":[]` + extra + `}`
	}
	server := func(extra string) string {
		return `{"server":{"host":"dns.example.com","port":853},"timing":{"dns_ms":1,"connect_ms":0,"tls_ms":0,` +
			`"first_query_ms":0,"cold_ms":0,"total_ms":1},"queries":[]` + extra + `}`
	}
	for _, c := range []struct {
		name, file, doc string
	}{
		{"tcping rx_clock and tcp_rtt_us", "result-tcping.json", `{"resolved_ip":"192.0.2.1",` + stats + `,"rx_clock":"user","tcp_rtt_us":[812,-1]}`},
		{"trace rx_clock", "result-trace.json", `{"resolved_ip":"192.0.2.1","protocol":"udp","reached":false,"hops":[],"rx_clock":"kernel"}`},
		{"mtr rx_clock", "result-mtr.json", `{"resolved_ip":"192.0.2.1","protocol":"tcp","rounds":1,"hops":[],"rx_clock":"mixed"}`},
		{"http tcp_rtt_us", "result-http.json", httpRes(`,"tcp_rtt_us":1830`, "")},
		{"http tls verified and leaf_spki", "result-http.json", httpRes("", tlsWith(`,"verified":true,"leaf_spki":"47DEQpj8HBSa-_TImW-5JCeuQeRkm5NMpJWZG3hSuFU"`))},
		{"http tls not verified", "result-http.json", httpRes("", tlsWith(`,"verified":false`))},
		{"doh bootstrap", "result-doh.json", server(`,"bootstrap_class":"unexpected_public","bootstrap_ips":["203.0.113.7","2001:db8::7"]`)},
		{"dot bootstrap refused", "result-dot.json", server(`,"bootstrap_class":"refused_private"`)},
		{"doq", "result-doq.json", server(``)},
	} {
		if err := ValidateFile(c.file, []byte(c.doc)); err != nil {
			t.Errorf("%s: %v\n%s", c.name, err, c.doc)
		}
	}
	// Older agents: the same documents without the new fields.
	for _, c := range []struct{ file, doc string }{
		{"result-tcping.json", `{"resolved_ip":"192.0.2.1",` + stats + `}`},
		{"result-http.json", httpRes("", tlsWith(""))},
		{"result-doh.json", server("")},
	} {
		if err := ValidateFile(c.file, []byte(c.doc)); err != nil {
			t.Errorf("%s of an older agent: %v", c.file, err)
		}
	}
	// The encrypted DNS session still requires verified.
	enc := server(`,"tls":{"version":"TLS 1.3","cipher":"x","certs":[]}`)
	if err := ValidateFile("result-dot.json", []byte(enc)); err == nil {
		t.Error("an encrypted DNS session without verified is accepted")
	}
	if err := ValidateFile("result-tcping.json", []byte(`{"resolved_ip":"192.0.2.1",`+stats+`,"tcp_rtt_us":[1.5]}`)); err == nil {
		t.Error("tcp_rtt_us must be whole microseconds")
	}
}

func TestV13DoQSchemas(t *testing.T) {
	doq := proto.Kind("doq")
	if got := ResultSchemaFile(doq); got != "result-doq.json" {
		t.Errorf("ResultSchemaFile(doq) = %q", got)
	}
	if ProgressSchemaFile(doq) != "" {
		t.Error("doq sends no progress")
	}
	if err := ValidateFile("params-doq.json", []byte(`{"host":"dns.example.com","port":853,"name":"example.com","type":"A","count":2,"timeout_ms":10000}`)); err != nil {
		t.Errorf("params-doq.json: %v", err)
	}
}

// The heartbeat's self-measurement takes the v2 fields.
func TestV13HeartbeatPerfV2(t *testing.T) {
	hb := `{"load1":0.5,"mem_used_mb":20,"running_tasks":0,"buffered_bytes":0,"uptime_sec":9,"perf":{"v":2,"cpus":2,"tls_us":9000,` +
		`"parse_us":150,"wake_us":200,"wake_p90_us":600,"sleep_p90_us":400,"load1":0.3,"wake_p99_us":4000,"wake_over_1ms_share":0.012}}`
	if err := ValidateFile("heartbeat.json", []byte(hb)); err != nil {
		t.Errorf("heartbeat with perf v2: %v", err)
	}
}
