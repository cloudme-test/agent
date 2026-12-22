package proto

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"
)

// The TLS inspection contract.
func TestTLSKindContract(t *testing.T) {
	if KindTLS != "tls" || CapTLS != "tls" || !KindTLS.Valid() {
		t.Fatalf("names %q %q valid %v", KindTLS, CapTLS, KindTLS.Valid())
	}
	// A default kind: community nodes run it once their agent has the probe;
	// STARTTLS is routed to official nodes per task by the center.
	if !slices.Contains(DefaultKinds(), KindTLS) || slices.Contains(OfficialOnlyKinds(), KindTLS) || slices.Contains(OptInKinds(), KindTLS) {
		t.Errorf("tls class: default %v", DefaultKinds())
	}
	for _, r := range []FailReason{ReasonStartTLSRefused, ReasonStartTLSFailed} {
		if !r.Known() || !r.WellFormed() {
			t.Errorf("reason %q not listed", r)
		}
	}
	if !slices.Equal(TLSVersions(), []string{"TLS 1.3", "TLS 1.2", "TLS 1.1", "TLS 1.0"}) {
		t.Errorf("versions %v", TLSVersions())
	}
	if !slices.Equal(StartTLSProtocols(), []string{"smtp", "imap", "pop3"}) {
		t.Errorf("protocols %v", StartTLSProtocols())
	}
	r, err := NewResult(KindTLS)
	if _, ok := r.(*TLSCheckResult); err != nil || !ok {
		t.Errorf("NewResult(tls) = %T, %v", r, err)
	}
}

func TestTLSParamsDefaults(t *testing.T) {
	p := mustParams(t, KindTLS, "example.com", "").(*TLSParams)
	if p.Host != "example.com" || p.Port != DefaultTLSPort || p.TLSName != "" || p.StartTLS != "" || p.TimeoutMs != DefaultTLSTimeout {
		t.Errorf("defaults %+v", p)
	}
	for target, want := range map[string]int{
		"example.com:8443": 8443, "[2001:db8::1]:993": 993, "192.0.2.1": 443, "[2001:db8::1]": 443,
	} {
		if p := mustParams(t, KindTLS, target, "").(*TLSParams); p.Port != want {
			t.Errorf("%s: port %d, want %d", target, p.Port, want)
		}
	}
	for _, c := range []struct {
		in, want string
		port     int
	}{{"smtp", "smtp", 587}, {"imap", "imap", 143}, {"pop3", "pop3", 110}, {" SMTP ", "smtp", 587}} {
		p := mustParams(t, KindTLS, "mail.example.com", `{"starttls":"`+c.in+`"}`).(*TLSParams)
		if p.Port != c.port || p.StartTLS != c.want || StartTLSPort(c.want) != c.port {
			t.Errorf("starttls %q: %+v", c.in, p)
		}
	}
	// The target's own port wins over the protocol's default.
	if p := mustParams(t, KindTLS, "mail.example.com:2525", `{"starttls":"smtp"}`).(*TLSParams); p.Port != 2525 {
		t.Errorf("port %d", p.Port)
	}
}

func TestTLSParamsValidate(t *testing.T) {
	for _, c := range []struct {
		target, raw, field string
	}{
		{"", "", "host"},
		{"bad_host!", "", "host"},
		{"example.com", `{"starttls":"ftp"}`, "starttls"},
		{"example.com", `{"timeout_ms":500}`, "timeout_ms"},
		{"example.com", `{"timeout_ms":30001}`, "timeout_ms"},
		{"example.com", `{"tls_name":"localhost"}`, "tls_name"},
		{"example.com", `{"tls_name":"printer.local"}`, "tls_name"},
		{"example.com", `{"port":70000}`, "port"},
	} {
		_, err := ParamsFor(KindTLS, c.target, json.RawMessage(c.raw))
		var pe *ParamError
		if !errors.As(err, &pe) || pe.Field != c.field {
			t.Errorf("%q %s: %v, want an error on %s", c.target, c.raw, err, c.field)
		}
	}
	if _, err := ParamsFor(KindTLS, "example.com", json.RawMessage(`{"sni":"x.example.com"}`)); err == nil {
		t.Error("an unknown field passed")
	}
	if p := mustParams(t, KindTLS, "192.0.2.1", `{"tls_name":"www.example.com","timeout_ms":30000}`).(*TLSParams); p.TLSName != "www.example.com" || p.TimeoutMs != MaxTLSTimeoutMs {
		t.Errorf("%+v", p)
	}
}

func TestTLSCapabilitiesAndTimeout(t *testing.T) {
	for _, c := range []struct {
		target string
		ipv    int
		want   []Capability
	}{
		{"example.com", 0, []Capability{CapTLS}},
		{"example.com", 6, []Capability{CapIPv6, CapTLS}},
		{"192.0.2.1", 0, []Capability{CapIPv4, CapTLS}},
		{"[2001:db8::1]:443", 0, []Capability{CapIPv6, CapTLS}},
	} {
		p := mustParams(t, KindTLS, c.target, "")
		if got := RequiredCapabilities(KindTLS, c.ipv, p); !slices.Equal(got, c.want) {
			t.Errorf("%s ipv%d: %v, want %v", c.target, c.ipv, got, c.want)
		}
	}
	if got := RequiredCapabilities(KindTLS, 0, nil); !slices.Equal(got, []Capability{CapTLS}) {
		t.Errorf("nil params: %v", got)
	}
	p := mustParams(t, KindTLS, "example.com", `{"timeout_ms":12000}`)
	if TaskTimeout(p) != 12*time.Second {
		t.Errorf("timeout %v", TaskTimeout(p))
	}
}

// The result's JSON names, which the center and the schema read.
func TestTLSCheckResultJSON(t *testing.T) {
	v := true
	r := TLSCheckResult{Server: TLSCheckServer{Host: "example.com", IP: "192.0.2.1", Port: 443, SNI: "example.com"},
		Timing:   TLSCheckTiming{DNSMs: 1, ConnectMs: 2, TLSMs: 3, TotalMs: 9},
		TLS:      &TLSInfo{Version: "TLS 1.3", Cipher: "TLS_AES_128_GCM_SHA256", ALPN: "h2", Certs: []CertInfo{}, Verified: &v, LeafSPKI: "k"},
		Group:    "X25519MLKEM768",
		Versions: []TLSVersionCheck{{Version: "TLS 1.3", Support: TLSSupportYes, Cipher: "TLS_AES_128_GCM_SHA256"}, {Version: "TLS 1.0", Support: TLSSupportUnknown, Reason: ReasonTLSReset}},
		Chain:    []string{"MIIB"}, OCSP: "MIIC", SCTs: []string{"AA=="}}
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	for _, k := range []string{"server", "timing", "tls", "group", "versions", "chain", "ocsp", "scts"} {
		if _, ok := m[k]; !ok {
			t.Errorf("no %s in %s", k, b)
		}
	}
	if _, ok := m["starttls"]; ok {
		t.Errorf("empty starttls sent: %s", b)
	}
	tm := m["timing"].(map[string]any)
	for _, k := range []string{"dns_ms", "connect_ms", "starttls_ms", "tls_ms", "total_ms"} {
		if _, ok := tm[k]; !ok {
			t.Errorf("timing has no %s", k)
		}
	}
	tl := m["tls"].(map[string]any)
	if tl["verified"] != true || tl["leaf_spki"] != "k" {
		t.Errorf("tls %v", tl)
	}
}
