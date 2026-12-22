package proto

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestKindClasses: DefaultKinds, OptInKinds and OfficialOnlyKinds split
// AllKinds without overlap, and the encrypted DNS kinds are default kinds.
func TestKindClasses(t *testing.T) {
	seen := map[Kind]string{}
	for class, list := range map[string][]Kind{"default": DefaultKinds(), "opt-in": OptInKinds(), "official-only": OfficialOnlyKinds()} {
		if list == nil {
			t.Errorf("%s kinds: nil, want a list", class)
		}
		for _, k := range list {
			if prev, dup := seen[k]; dup {
				t.Errorf("%s is both %s and %s", k, prev, class)
			}
			seen[k] = class
		}
	}
	if len(seen) != len(AllKinds()) {
		t.Errorf("the classes hold %d kinds, AllKinds %d", len(seen), len(AllKinds()))
	}
	for _, k := range AllKinds() {
		if seen[k] == "" {
			t.Errorf("%s is in no class", k)
		}
	}
	for _, k := range []Kind{KindDoH, KindDoT} {
		if seen[k] != "default" || !k.Valid() {
			t.Errorf("%s: class %q valid %v, want a valid default kind", k, seen[k], k.Valid())
		}
	}
}

func TestEncDNSParamsDefaults(t *testing.T) {
	h := mustParams(t, KindDoH, "dns.example.com", `{"name":"example.com"}`).(*DoHParams)
	if h.URL != "https://dns.example.com/dns-query" || h.Method != "post" || h.HTTPVersion != "auto" || h.ResolveIP != "" ||
		h.Type != "A" || h.Count != DefaultEncCount || h.TimeoutMs != EncTimeoutMs || h.DO || h.CD || h.NSID || h.Padding {
		t.Errorf("doh defaults = %+v", h)
	}
	for target, want := range map[string]string{
		"https://dns.example.com":                    "https://dns.example.com/dns-query",
		"https://dns.example.com/":                   "https://dns.example.com/dns-query",
		"https://dns.example.com/dns-query{?dns}":    "https://dns.example.com/dns-query",
		"https://dns.example.com{?dns}":              "https://dns.example.com/dns-query",
		"https://dns.example.com:8443/q?x=1&dns=old": "https://dns.example.com:8443/q?x=1&dns=old",
		"https://1.1.1.1/dns-query":                  "https://1.1.1.1/dns-query",
		"https://[2606:4700:4700::1111]/":            "https://[2606:4700:4700::1111]/dns-query",
		" https://dns.example.com/resolve ":          "https://dns.example.com/resolve",
	} {
		if h := mustParams(t, KindDoH, target, `{"name":"example.com"}`).(*DoHParams); h.URL != want {
			t.Errorf("doh %q: url %q, want %q", target, h.URL, want)
		}
	}
	h = mustParams(t, KindDoH, "https://dns.example.com/dns-query", `{"name":"example.com","method":"GET","type":"https","count":5,"timeout_ms":15000,"do":true,"cd":true,"nsid":true,"padding":true,"http_version":"3","resolve_ip":"2606:4700::1"}`).(*DoHParams)
	if h.Method != "get" || h.Type != "HTTPS" || h.Count != 5 || h.TimeoutMs != 15000 || !h.DO || !h.CD || !h.NSID || !h.Padding ||
		h.HTTPVersion != "3" || h.ResolveIP != "2606:4700::1" {
		t.Errorf("doh explicit = %+v", h)
	}

	d := mustParams(t, KindDoT, "dns.example.com", `{"name":"example.com"}`).(*DoTParams)
	if d.Host != "dns.example.com" || d.Port != DefaultDoTPort || d.TLSName != "" || d.Type != "A" || d.Count != DefaultEncCount || d.TimeoutMs != EncTimeoutMs {
		t.Errorf("dot defaults = %+v", d)
	}
	if d := mustParams(t, KindDoT, "[2606:4700:4700::1111]:8853", `{"name":"example.com","tls_name":" one.one.one.one "}`).(*DoTParams); d.Host != "2606:4700:4700::1111" || d.Port != 8853 || d.TLSName != "one.one.one.one" {
		t.Errorf("dot ipv6:port = %+v", d)
	}
	if d := mustParams(t, KindDoT, "1.1.1.1:8853", `{"name":"example.com","port":853}`).(*DoTParams); d.Port != 853 {
		t.Errorf("explicit port must win, got %d", d.Port)
	}
}

func TestEncDNSParamsRejects(t *testing.T) {
	cases := []struct {
		name, kind, target, raw, field string
	}{
		{"http scheme", "doh", "http://dns.example.com/dns-query", `{"name":"example.com"}`, "url"},
		{"other scheme", "doh", "ftp://dns.example.com/", `{"name":"example.com"}`, "url"},
		{"userinfo", "doh", "https://user:pw@dns.example.com/dns-query", `{"name":"example.com"}`, "url"},
		{"user only", "doh", "https://user@dns.example.com/dns-query", `{"name":"example.com"}`, "url"},
		{"fragment", "doh", "https://dns.example.com/dns-query#x", `{"name":"example.com"}`, "url"},
		{"empty fragment", "doh", "https://dns.example.com/dns-query#", `{"name":"example.com"}`, "url"},
		{"port 0", "doh", "https://dns.example.com:0/dns-query", `{"name":"example.com"}`, "url"},
		{"port 65536", "doh", "https://dns.example.com:65536/dns-query", `{"name":"example.com"}`, "url"},
		{"bad host", "doh", "https://dns_example!.com/dns-query", `{"name":"example.com"}`, "url"},
		{"numeric host", "doh", "https://2130706433/dns-query", `{"name":"example.com"}`, "url"},
		{"mapped host", "doh", "https://[::ffff:1.1.1.1]/dns-query", `{"name":"example.com"}`, "url"},
		{"long url", "doh", "https://dns.example.com/" + strings.Repeat("a", 2100), `{"name":"example.com"}`, "url"},
		{"method", "doh", "dns.example.com", `{"name":"example.com","method":"put"}`, "method"},
		{"http version", "doh", "dns.example.com", `{"name":"example.com","http_version":"1.0"}`, "http_version"},
		{"resolve_ip name", "doh", "dns.example.com", `{"name":"example.com","resolve_ip":"one.example"}`, "resolve_ip"},
		{"resolve_ip mapped", "doh", "dns.example.com", `{"name":"example.com","resolve_ip":"::ffff:1.1.1.1"}`, "resolve_ip"},
		{"type", "doh", "dns.example.com", `{"name":"example.com","type":"ANY"}`, "type"},
		{"type AXFR", "dot", "dns.example.com", `{"name":"example.com","type":"AXFR"}`, "type"},
		{"no name", "doh", "dns.example.com", `{}`, "name"},
		{"single label", "dot", "dns.example.com", `{"name":"intranet"}`, "name"},
		{"local name", "dot", "dns.example.com", `{"name":"router.lan"}`, "name"},
		{"PTR name", "doh", "dns.example.com", `{"name":"example.com","type":"PTR"}`, "name"},
		{"PTR private", "dot", "dns.example.com", `{"name":"10.0.0.1","type":"PTR"}`, "name"},
		{"PTR loopback v6", "dot", "dns.example.com", `{"name":"::1","type":"PTR"}`, "name"},
		{"count 0 explicit negative", "doh", "dns.example.com", `{"name":"example.com","count":-1}`, "count"},
		{"count 6", "dot", "dns.example.com", `{"name":"example.com","count":6}`, "count"},
		{"timeout low", "doh", "dns.example.com", `{"name":"example.com","timeout_ms":999}`, "timeout_ms"},
		{"timeout high", "dot", "dns.example.com", `{"name":"example.com","timeout_ms":15001}`, "timeout_ms"},
		{"unknown field", "dot", "dns.example.com", `{"name":"example.com","x":1}`, ""},
		{"dot bad host", "dot", "dns_example!.com", `{"name":"example.com"}`, "host"},
		{"dot no host", "dot", "", `{"name":"example.com"}`, "host"},
		{"dot port", "dot", "dns.example.com", `{"name":"example.com","port":70000}`, "port"},
		{"dot tls_name single", "dot", "1.1.1.1", `{"name":"example.com","tls_name":"resolver"}`, "tls_name"},
		{"dot tls_name local", "dot", "1.1.1.1", `{"name":"example.com","tls_name":"dns.home.arpa"}`, "tls_name"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := ParamsFor(Kind(c.kind), c.target, []byte(c.raw))
			if err == nil {
				t.Fatal("accepted, want error")
			}
			if c.field == "" {
				return
			}
			var pe *ParamError
			if !errors.As(err, &pe) || pe.Field != c.field {
				t.Fatalf("err = %v, want a *ParamError for %q", err, c.field)
			}
		})
	}
}

func TestEncDNSParamsAccept(t *testing.T) {
	for _, typ := range []string{"A", "AAAA", "CNAME", "MX", "NS", "TXT", "SRV", "CAA", "SOA", "HTTPS", "SVCB", "DS", "DNSKEY", "https", " svcb "} {
		mustParams(t, KindDoH, "dns.example.com", `{"name":"example.com","type":"`+typ+`"}`)
		mustParams(t, KindDoT, "dns.example.com", `{"name":"example.com","type":"`+typ+`"}`)
	}
	for _, ip := range []string{"8.8.8.8", "2606:4700:4700::1111"} {
		if p := mustParams(t, KindDoT, "dns.example.com", `{"name":"`+ip+`","type":"PTR"}`).(*DoTParams); p.Name != ip {
			t.Errorf("PTR %s: name %q", ip, p.Name)
		}
	}
	for _, n := range []int{1, MaxEncCount} {
		mustParams(t, KindDoT, "1.1.1.1", `{"name":"example.com","count":`+strconv.Itoa(n)+`}`)
	}
	for _, ms := range []int{MinEncTimeoutMs, MaxEncTimeoutMs} {
		mustParams(t, KindDoH, "dns.example.com", `{"name":"example.com","timeout_ms":`+strconv.Itoa(ms)+`}`)
	}
	for _, port := range []string{"1", "65535"} {
		mustParams(t, KindDoH, "https://dns.example.com:"+port+"/q", `{"name":"example.com"}`)
	}
	// The resolver's own host may be any valid host; private addresses are the
	// node's (netguard) and the center's target policy to refuse.
	mustParams(t, KindDoT, "10.0.0.1", `{"name":"example.com"}`)
	mustParams(t, KindDoH, "dns.example.com", `{"name":"example.com","resolve_ip":"10.0.0.1"}`)
}

func TestEncDNSCapabilitiesAndTimeout(t *testing.T) {
	cases := []struct {
		name, tgt, raw string
		kind           Kind
		ipv            int
		want           []Capability
	}{
		{"doh name", "dns.example.com", `{"name":"example.com"}`, KindDoH, 0, capsOf(CapDoH)},
		{"doh v6 task", "dns.example.com", `{"name":"example.com"}`, KindDoH, 6, capsOf(CapDoH, CapIPv6)},
		{"doh v4 literal", "https://1.1.1.1/dns-query", `{"name":"example.com"}`, KindDoH, 0, capsOf(CapDoH, CapIPv4)},
		{"doh v6 literal", "https://[2606:4700:4700::1111]/dns-query", `{"name":"example.com"}`, KindDoH, 0, capsOf(CapDoH, CapIPv6)},
		{"doh resolve_ip wins", "https://1.1.1.1/dns-query", `{"name":"example.com","resolve_ip":"2606:4700::1"}`, KindDoH, 0, capsOf(CapDoH, CapIPv6)},
		{"doh h3", "dns.example.com", `{"name":"example.com","http_version":"3"}`, KindDoH, 0, capsOf(CapDoH, CapHTTP3)},
		{"doh h2", "dns.example.com", `{"name":"example.com","http_version":"2"}`, KindDoH, 0, capsOf(CapDoH)},
		{"dot name", "dns.example.com", `{"name":"example.com"}`, KindDoT, 0, capsOf(CapDoT)},
		{"dot v4 task", "dns.example.com", `{"name":"example.com"}`, KindDoT, 4, capsOf(CapDoT, CapIPv4)},
		{"dot v6 literal", "[2606:4700:4700::1111]:853", `{"name":"example.com"}`, KindDoT, 0, capsOf(CapDoT, CapIPv6)},
	}
	for _, c := range cases {
		p := mustParams(t, c.kind, c.tgt, c.raw)
		if got := RequiredCapabilities(c.kind, c.ipv, p); !slices.Equal(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
	for _, k := range []Kind{KindDoH, KindDoT} {
		if got := RequiredCapabilities(k, 0, nil); !slices.Equal(got, capsOf(Capability(k))) {
			t.Errorf("%s without params: %v", k, got)
		}
	}
	for _, c := range []struct {
		kind Kind
		raw  string
		want time.Duration
	}{
		{KindDoH, `{"name":"example.com"}`, 10 * time.Second},
		{KindDoH, `{"name":"example.com","timeout_ms":15000}`, 15 * time.Second},
		{KindDoT, `{"name":"example.com","timeout_ms":1500}`, 1500 * time.Millisecond},
	} {
		if got := TaskTimeout(mustParams(t, c.kind, "dns.example.com", c.raw)); got != c.want {
			t.Errorf("%s %s: %v, want %v", c.kind, c.raw, got, c.want)
		}
	}
}

func TestEncDNSReasons(t *testing.T) {
	for _, r := range []FailReason{ReasonDNSMalformed, ReasonDoHStatus, ReasonDoHNotDNS} {
		if !slices.Contains(FailReasons(), r) || !r.Known() {
			t.Errorf("%s is not a known reason", r)
		}
	}
}
