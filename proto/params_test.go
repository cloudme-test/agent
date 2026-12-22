package proto

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func mustParams(t *testing.T, k Kind, target, raw string) Params {
	t.Helper()
	var r json.RawMessage
	if raw != "" {
		r = json.RawMessage(raw)
	}
	p, err := ParamsFor(k, target, r)
	if err != nil {
		t.Fatalf("ParamsFor(%s, %q, %s): %v", k, target, raw, err)
	}
	return p
}

func TestParamsForDefaults(t *testing.T) {
	h := mustParams(t, KindHTTP, "example.com", "").(*HTTPParams)
	if h.URL != "https://example.com" || h.Method != "GET" || h.HTTPVersion != "auto" ||
		h.TimeoutMs != HTTPTimeoutMs || h.MaxRedirects != 0 {
		t.Errorf("http defaults = %+v", h)
	}
	if h := mustParams(t, KindHTTP, "http://example.com/a?b=1", "").(*HTTPParams); h.URL != "http://example.com/a?b=1" {
		t.Errorf("http keeps explicit URL, got %q", h.URL)
	}
	p := mustParams(t, KindPing, "https://example.com/x", "").(*PingParams)
	if p.Host != "example.com" || p.Count != 4 || p.IntervalMs != 1000 || p.SizeBytes != 56 {
		t.Errorf("ping defaults = %+v", p)
	}
	if p := mustParams(t, KindPing, "[2001:db8::1]:80", "").(*PingParams); p.Host != "2001:db8::1" {
		t.Errorf("ping ipv6 host = %q", p.Host)
	}
	tc := mustParams(t, KindTCPing, "example.com:8443", "").(*TCPingParams)
	if tc.Host != "example.com" || tc.Port != 8443 || tc.Count != 4 || tc.TimeoutMs != 3000 {
		t.Errorf("tcping defaults = %+v", tc)
	}
	if tc := mustParams(t, KindTCPing, "example.com:8443", `{"port":443}`).(*TCPingParams); tc.Port != 443 {
		t.Errorf("explicit port must win, got %d", tc.Port)
	}
	d := mustParams(t, KindDNS, "example.com", "").(*DNSParams)
	if d.Name != "example.com" || d.Type != "A" || d.Transport != "udp" {
		t.Errorf("dns defaults = %+v", d)
	}
	tr := mustParams(t, KindTrace, "example.com", "").(*TraceParams)
	if tr.Protocol != "icmp" || tr.MaxHops != 30 || tr.Queries != 3 || tr.Port != 0 {
		t.Errorf("trace defaults = %+v", tr)
	}
	if tr := mustParams(t, KindTrace, "example.com", `{"protocol":"udp"}`).(*TraceParams); tr.Port != 33434 {
		t.Errorf("udp trace port = %d", tr.Port)
	}
	if tr := mustParams(t, KindTrace, "example.com", `{"protocol":"tcp"}`).(*TraceParams); tr.Port != 80 {
		t.Errorf("tcp trace port = %d", tr.Port)
	}
	if m := mustParams(t, KindMTR, "example.com", "").(*MTRParams); m.Rounds != 10 || m.MaxHops != 30 {
		t.Errorf("mtr defaults = %+v", m)
	}
	if s := mustParams(t, KindPingStream, "example.com", "").(*PingStreamParams); s.DurationSec != 60 || s.SizeBytes != 56 {
		t.Errorf("ping_stream defaults = %+v", s)
	}
	if s := mustParams(t, KindTCPingStream, "example.com:22", "").(*TCPingStreamParams); s.Port != 22 || s.DurationSec != 60 || s.TimeoutMs != 1000 {
		t.Errorf("tcping_stream defaults = %+v", s)
	}
	if pp := mustParams(t, KindPollution, "example.com", `{"probe_ip":"198.51.100.7"}`).(*PollutionParams); pp.Type != "A" || pp.Name != "example.com" {
		t.Errorf("pollution defaults = %+v", pp)
	}
}

func TestParamsForRejects(t *testing.T) {
	longVal := strings.Repeat("v", MaxHeaderValueBytes+1)
	var many []string
	for i := 0; i <= MaxHeaders; i++ {
		many = append(many, `{"name":"X-H`+string(rune('a'+i))+`","value":"1"}`)
	}
	cases := []struct {
		name, kind, target, raw, field string
	}{
		{"ftp scheme", "http", "ftp://example.com", "", "url"},
		{"userinfo", "http", "https://u:p@example.com", "", "url"},
		{"post", "http", "example.com", `{"method":"POST"}`, "method"},
		{"redirects", "http", "example.com", `{"max_redirects":6}`, "max_redirects"},
		{"neg redirects", "http", "example.com", `{"max_redirects":-1}`, "max_redirects"},
		{"timeout", "http", "example.com", `{"timeout_ms":30001}`, "timeout_ms"},
		{"too many headers", "http", "example.com", `{"headers":[` + strings.Join(many, ",") + `]}`, "headers"},
		{"host header", "http", "example.com", `{"headers":[{"name":"Host","value":"x"}]}`, "headers"},
		{"newline value", "http", "example.com", `{"headers":[{"name":"X-A","value":"a\nb"}]}`, "headers"},
		{"long value", "http", "example.com", `{"headers":[{"name":"X-A","value":"` + longVal + `"}]}`, "headers"},
		{"bad header name", "http", "example.com", `{"headers":[{"name":"X A","value":"1"}]}`, "headers"},
		{"resolve ip", "http", "example.com", `{"resolve_ip":"nope"}`, "resolve_ip"},
		{"keywords", "http", "example.com", `{"keywords":["1","2","3","4","5","6","7","8","9","10","11"]}`, "keywords"},
		{"http version", "http", "example.com", `{"http_version":"4"}`, "http_version"},
		{"ping count", "ping", "example.com", `{"count":21}`, "count"},
		{"ping neg count", "ping", "example.com", `{"count":-1}`, "count"},
		{"ping interval", "ping", "example.com", `{"interval_ms":100}`, "interval_ms"},
		{"ping size", "ping", "example.com", `{"size_bytes":1401}`, "size_bytes"},
		{"ping host", "ping", "bad host", "", "host"},
		{"tcping no port", "tcping", "example.com", "", "port"},
		{"tcping big port", "tcping", "example.com", `{"port":70000}`, "port"},
		{"dns type", "dns", "example.com", `{"type":"ANY"}`, "type"},
		{"dns resolver", "dns", "example.com", `{"resolver":"x"}`, "resolver"},
		{"dns trace+resolver", "dns", "example.com", `{"trace":true,"resolver":"8.8.8.8"}`, "trace"},
		{"dns name", "dns", "exa mple.com", "", "name"},
		{"trace hops", "trace", "example.com", `{"max_hops":31}`, "max_hops"},
		{"trace queries", "trace", "example.com", `{"queries":4}`, "queries"},
		{"trace protocol", "trace", "example.com", `{"protocol":"sctp"}`, "protocol"},
		{"mtr rounds", "mtr", "example.com", `{"rounds":61}`, "rounds"},
		{"stream short", "ping_stream", "example.com", `{"duration_sec":59}`, "duration_sec"},
		{"stream long", "ping_stream", "example.com", `{"duration_sec":1801}`, "duration_sec"},
		{"pollution ip", "pollution_probe", "example.com", `{"probe_ip":"x"}`, "probe_ip"},
		{"pollution type", "pollution_probe", "example.com", `{"probe_ip":"198.51.100.7","type":"MX"}`, "type"},
		{"unknown field", "ping", "example.com", `{"foo":1}`, ""},
		{"unknown kind", "cdn", "example.com", "", ""},
		{"trailing object", "ping", "example.com", `{"count":1}{"count":2}`, "params"},
		{"trailing garbage", "ping", "example.com", `{"count":1} x`, "params"},
		{"zone host", "ping", "fe80::1%eth0", "", "host"},
		{"zone url", "http", "https://[fe80::1%25eth0]/", "", "url"},
		{"zone resolve ip", "http", "example.com", `{"resolve_ip":"fe80::1%eth0"}`, "resolve_ip"},
		{"zone resolver", "dns", "example.com", `{"resolver":"fe80::1%eth0"}`, "resolver"},
		{"zone resolver port", "dns", "example.com", `{"resolver":"[fe80::1%eth0]:53"}`, "resolver"},
		{"resolver port 0", "dns", "example.com", `{"resolver":"1.1.1.1:0"}`, "resolver"},
		{"resolver port 0 v6", "dns", "example.com", `{"resolver":"[2606:4700::1]:0"}`, "resolver"},
		{"zone probe ip", "pollution_probe", "example.com", `{"probe_ip":"fe80::1%eth0"}`, "probe_ip"},
		{"zone ptr name", "dns", "fe80::1%eth0", `{"type":"PTR"}`, "name"},
		{"short ipv4 host", "ping", "127.1", "", "host"},
		{"decimal ipv4 host", "ping", "2130706433", "", "host"},
		{"hex ipv4 host", "ping", "0x7f.0.0.1", "", "host"},
		{"octal ipv4 host", "ping", "0177.0.0.1", "", "host"},

		// I5: DNS tests must not reach into the node's private network.
		{"ptr private v4 192.168", "dns", "192.168.1.1", `{"type":"PTR"}`, "name"},
		{"ptr private v4 10", "dns", "10.0.0.1", `{"type":"PTR"}`, "name"},
		{"ptr private v4 172.16", "dns", "172.16.0.1", `{"type":"PTR"}`, "name"},
		{"ptr ula", "dns", "fd00::1", `{"type":"PTR"}`, "name"},
		{"ptr loopback v4", "dns", "127.0.0.1", `{"type":"PTR"}`, "name"},
		{"ptr loopback v6", "dns", "::1", `{"type":"PTR"}`, "name"},
		{"ptr link-local v4", "dns", "169.254.169.254", `{"type":"PTR"}`, "name"},
		{"ptr link-local v6", "dns", "fe80::1", `{"type":"PTR"}`, "name"},
		{"ptr multicast v4", "dns", "224.0.0.251", `{"type":"PTR"}`, "name"},
		{"ptr multicast v6", "dns", "ff02::fb", `{"type":"PTR"}`, "name"},
		{"ptr unspecified v4", "dns", "0.0.0.0", `{"type":"PTR"}`, "name"},
		{"ptr unspecified v6", "dns", "::", `{"type":"PTR"}`, "name"},
		{"ptr cgnat low", "dns", "100.64.0.0", `{"type":"PTR"}`, "name"},
		{"ptr cgnat high", "dns", "100.127.255.255", `{"type":"PTR"}`, "name"},
		{"ptr mapped private", "dns", "::ffff:10.0.0.1", `{"type":"PTR"}`, "name"},
		{"ptr mapped loopback", "dns", "::ffff:127.0.0.1", `{"type":"PTR"}`, "name"},
		{"ptr mapped cgnat", "dns", "::ffff:100.64.0.1", `{"type":"PTR"}`, "name"},
		// Every IPv4-mapped IPv6 literal is rejected, public ones too
		// (TestMappedLiteralsRejected covers all the fields).
		{"ptr mapped public", "dns", "::ffff:8.8.8.8", `{"type":"PTR"}`, "name"},
		{"ptr in-addr.arpa name", "dns", "1.1.168.192.in-addr.arpa", `{"type":"PTR"}`, "name"},
		{"ptr public in-addr.arpa name", "dns", "8.8.8.8.in-addr.arpa", `{"type":"PTR"}`, "name"},
		{"ptr ip6.arpa name", "dns", "1.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.d.f.ip6.arpa", `{"type":"PTR"}`, "name"},
		{"ptr plain domain", "dns", "example.com", `{"type":"PTR"}`, "name"},
		{"dns single label", "dns", "router", "", "name"},
		{"dns single label trailing dot", "dns", "router.", "", "name"},
		{"dns lan", "dns", "nas.lan", "", "name"},
		{"dns local", "dns", "printer.local", "", "name"},
		{"dns home.arpa", "dns", "x.home.arpa", "", "name"},
		{"dns fritz.box", "dns", "fritz.box", "", "name"},
		{"dns corp", "dns", "dc1.corp", "", "name"},
		{"dns home", "dns", "nas.home", "", "name"},
		{"dns localdomain", "dns", "host.localdomain", "", "name"},
		{"dns home.arpa itself", "dns", "home.arpa", "", "name"},
		{"dns internal", "dns", "db.internal", "", "name"},
		{"dns localhost", "dns", "localhost", "", "name"},
		{"dns localhost trailing dot", "dns", "localhost.", "", "name"},
		{"dns sub localhost", "dns", "foo.localhost", "", "name"},
		{"dns upper case local", "dns", "NAS.LAN", `{"type":"TXT"}`, "name"},
		{"dns mixed case local trailing dot", "dns", "Printer.Local.", `{"type":"MX"}`, "name"},
		{"dns deep internal", "dns", "a.b.svc.cluster.internal", `{"type":"NS"}`, "name"},
		{"dns ip as A name", "dns", "192.168.1.1", "", "name"},
		{"pollution probe private 10", "pollution_probe", "example.com", `{"probe_ip":"10.0.0.1"}`, "probe_ip"},
		{"pollution probe private 192.168", "pollution_probe", "example.com", `{"probe_ip":"192.168.0.1"}`, "probe_ip"},
		{"pollution probe loopback", "pollution_probe", "example.com", `{"probe_ip":"127.0.0.1"}`, "probe_ip"},
		{"pollution probe ula", "pollution_probe", "example.com", `{"probe_ip":"fd00::1"}`, "probe_ip"},
		{"pollution probe link-local", "pollution_probe", "example.com", `{"probe_ip":"169.254.0.1"}`, "probe_ip"},
		{"pollution probe multicast", "pollution_probe", "example.com", `{"probe_ip":"224.0.0.1"}`, "probe_ip"},
		{"pollution probe unspecified", "pollution_probe", "example.com", `{"probe_ip":"0.0.0.0"}`, "probe_ip"},
		{"pollution probe cgnat", "pollution_probe", "example.com", `{"probe_ip":"100.64.0.1"}`, "probe_ip"},
		{"pollution probe mapped private", "pollution_probe", "example.com", `{"probe_ip":"::ffff:10.0.0.1"}`, "probe_ip"},
		{"pollution probe mapped public", "pollution_probe", "example.com", `{"probe_ip":"::ffff:8.8.8.8"}`, "probe_ip"},
		{"pollution single label", "pollution_probe", "router", `{"probe_ip":"198.51.100.7"}`, "name"},
		{"pollution lan", "pollution_probe", "nas.lan", `{"probe_ip":"198.51.100.7"}`, "name"},
		{"pollution local", "pollution_probe", "printer.local", `{"probe_ip":"198.51.100.7"}`, "name"},
		{"pollution home.arpa", "pollution_probe", "x.home.arpa", `{"probe_ip":"198.51.100.7"}`, "name"},
		{"pollution internal", "pollution_probe", "db.internal", `{"probe_ip":"198.51.100.7"}`, "name"},
		{"pollution localhost", "pollution_probe", "localhost", `{"probe_ip":"198.51.100.7"}`, "name"},
		{"pollution sub localhost", "pollution_probe", "foo.localhost.", `{"probe_ip":"198.51.100.7"}`, "name"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var r json.RawMessage
			if c.raw != "" {
				r = json.RawMessage(c.raw)
			}
			_, err := ParamsFor(Kind(c.kind), c.target, r)
			if err == nil {
				t.Fatal("accepted, want error")
			}
			if c.field == "" {
				return
			}
			var pe *ParamError
			if !errors.As(err, &pe) {
				t.Fatalf("err = %v (%T), want *ParamError", err, err)
			}
			if pe.Field != c.field {
				t.Fatalf("field = %q, want %q (err: %v)", pe.Field, c.field, err)
			}
		})
	}
}

func TestParamsForAccepts(t *testing.T) {
	if p := mustParams(t, KindPing, "example.com", "{\"count\":2} \n").(*PingParams); p.Count != 2 {
		t.Errorf("trailing whitespace: count = %d, want 2", p.Count)
	}
	for _, host := range []string{"127.0.0.1", "123.example.com", "example.123abc", "2001:db8::1", "example.com."} {
		if p := mustParams(t, KindPing, host, "").(*PingParams); p.Host == "" {
			t.Errorf("ping host %q: empty host", host)
		}
	}
	if p := mustParams(t, KindDNS, "2001:db8::1", `{"type":"PTR"}`).(*DNSParams); p.Name != "2001:db8::1" {
		t.Errorf("PTR ip name = %q", p.Name)
	}
	// I5: public PTR targets and fully qualified public names stay valid.
	if p := mustParams(t, KindDNS, "8.8.8.8", `{"type":"PTR"}`).(*DNSParams); p.Name != "8.8.8.8" {
		t.Errorf("PTR 8.8.8.8 name = %q", p.Name)
	}
	if p := mustParams(t, KindDNS, "2606:4700:4700::1111", `{"type":"PTR"}`).(*DNSParams); p.Name != "2606:4700:4700::1111" {
		t.Errorf("PTR v6 name = %q", p.Name)
	}
	if p := mustParams(t, KindDNS, "example.com.", "").(*DNSParams); p.Name != "example.com." {
		t.Errorf("trailing-dot name = %q", p.Name)
	}
	for _, name := range []string{"example.com", "Example.COM.", "localhost.example.com", "mylocal.example", "lan.example.com", "internal.example.org", "home.arpa.example.com", "xlocalhost.com"} {
		mustParams(t, KindDNS, name, `{"type":"TXT"}`)
		mustParams(t, KindPollution, name, `{"probe_ip":"198.51.100.7"}`)
	}
	// Documentation ranges are not private; the boundaries of 100.64.0.0/10 are exact.
	for _, ip := range []string{"198.51.100.7", "203.0.113.9", "2001:db8::1", "8.8.8.8", "100.63.255.255", "100.128.0.0", "172.15.255.255", "172.32.0.0"} {
		if p := mustParams(t, KindPollution, "example.com", `{"probe_ip":"`+ip+`"}`).(*PollutionParams); p.ProbeIP != ip {
			t.Errorf("probe_ip %q not kept: %q", ip, p.ProbeIP)
		}
	}
	if p := mustParams(t, KindDNS, "example.com", `{"resolver":"[2001:db8::53]:5353"}`).(*DNSParams); p.Resolver != "[2001:db8::53]:5353" {
		t.Errorf("resolver ip:port = %q", p.Resolver)
	}
	if p := mustParams(t, KindDNS, "example.com", `{"resolver":"8.8.8.8:53"}`).(*DNSParams); p.Resolver != "8.8.8.8:53" {
		t.Errorf("resolver ip:port = %q", p.Resolver)
	}
	// Port 0 is refused (above); the ends of the valid range are not.
	for _, r := range []string{"8.8.8.8:1", "[2001:db8::53]:65535", "8.8.8.8"} {
		if p := mustParams(t, KindDNS, "example.com", `{"resolver":"`+r+`"}`).(*DNSParams); p.Resolver != r {
			t.Errorf("resolver %q = %q", r, p.Resolver)
		}
	}
}

func TestAgentRevalidatesTaskParams(t *testing.T) {
	p := mustParams(t, KindHTTP, "example.com", `{"max_redirects":3}`)
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	again, err := ParamsFor(KindHTTP, "", raw)
	if err != nil {
		t.Fatalf("agent-side revalidation failed: %v", err)
	}
	if again.(*HTTPParams).URL != "https://example.com" || again.(*HTTPParams).MaxRedirects != 3 {
		t.Fatalf("round trip = %+v", again)
	}
}

func TestNewResultCoversAllKinds(t *testing.T) {
	for _, k := range AllKinds() {
		r, err := NewResult(k)
		if err != nil || r == nil {
			t.Errorf("NewResult(%s) = %v, %v", k, r, err)
		}
		p, err := NewParams(k)
		if err != nil || p == nil {
			t.Errorf("NewParams(%s) = %v, %v", k, p, err)
		}
	}
}
