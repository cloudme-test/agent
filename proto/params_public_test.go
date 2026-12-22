package proto

import (
	"encoding/json"
	"errors"
	"testing"
)

// TestNonPublicIPv4Ranges: 0.0.0.0/8, 240.0.0.0/4 and the limited broadcast
// address are not public.
func TestNonPublicIPv4Ranges(t *testing.T) {
	for _, ip := range []string{"255.255.255.255", "240.0.0.1", "250.1.2.3", "0.0.0.5", "0.255.255.255", "::ffff:255.255.255.255"} {
		for _, c := range []struct {
			kind   Kind
			target string
			raw    string
			field  string
		}{
			{KindDNS, ip, `{"type":"PTR"}`, "name"},
			{KindPollution, "example.com", `{"probe_ip":"` + ip + `"}`, "probe_ip"},
		} {
			_, err := ParamsFor(c.kind, c.target, json.RawMessage(c.raw))
			var pe *ParamError
			if !errors.As(err, &pe) || pe.Field != c.field {
				t.Errorf("%s %s: err = %v, want ParamError on %s", c.kind, ip, err, c.field)
			}
		}
	}
	for _, ip := range []string{"1.0.0.1", "223.255.255.254", "8.8.8.8"} {
		if _, err := ParamsFor(KindPollution, "example.com", json.RawMessage(`{"probe_ip":"`+ip+`"}`)); err != nil {
			t.Errorf("public %s rejected: %v", ip, err)
		}
	}
}

// TestMappedLiteralsRejected: an IPv4-mapped IPv6 literal (::ffff:a.b.c.d) is
// rejected wherever a param takes an IP literal. The address used is a mapped
// PUBLIC one, so the rejection is due to the mapping and not to isPublicIP. The
// same address in plain IPv4 and IPv6 form stays valid.
func TestMappedLiteralsRejected(t *testing.T) {
	const (
		mapped    = "::ffff:8.8.8.8"
		mappedHex = "::ffff:808:808" // the same address in hex notation
	)
	for _, c := range []struct {
		name   string
		kind   Kind
		target string
		raw    string
		field  string
	}{
		{"ping", KindPing, mapped, "", "host"},
		{"ping hex", KindPing, mappedHex, "", "host"},
		{"ping bracketed", KindPing, "[" + mapped + "]", "", "host"},
		{"tcping", KindTCPing, "[" + mapped + "]:443", "", "host"},
		{"ping stream", KindPingStream, mapped, "", "host"},
		{"tcping stream", KindTCPingStream, "[" + mapped + "]:443", "", "host"},
		{"trace", KindTrace, mapped, "", "host"},
		{"mtr", KindMTR, mapped, "", "host"},
		{"http url", KindHTTP, "https://[" + mapped + "]/", "", "url"},
		{"http url hex", KindHTTP, "https://[" + mappedHex + "]/", "", "url"},
		{"http resolve_ip", KindHTTP, "example.com", `{"resolve_ip":"` + mapped + `"}`, "resolve_ip"},
		{"dns resolver bare", KindDNS, "example.com", `{"resolver":"` + mapped + `"}`, "resolver"},
		{"dns resolver with port", KindDNS, "example.com", `{"resolver":"[` + mapped + `]:53"}`, "resolver"},
		{"dns resolver hex with port", KindDNS, "example.com", `{"resolver":"[` + mappedHex + `]:53"}`, "resolver"},
		{"dns ptr name", KindDNS, mapped, `{"type":"PTR"}`, "name"},
		{"pollution probe_ip", KindPollution, "example.com", `{"probe_ip":"` + mapped + `"}`, "probe_ip"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := ParamsFor(c.kind, c.target, json.RawMessage(c.raw))
			var pe *ParamError
			if !errors.As(err, &pe) || pe.Field != c.field {
				t.Errorf("err = %v, want ParamError on %s", err, c.field)
			}
		})
	}

	// The non-mapped forms of the same address are still accepted.
	for _, host := range []string{"8.8.8.8", "2001:4860:4860::8888"} {
		if _, err := ParamsFor(KindPing, host, nil); err != nil {
			t.Errorf("ping %s rejected: %v", host, err)
		}
	}
	for _, resolver := range []string{"8.8.8.8", "8.8.8.8:53", "2001:4860:4860::8888", "[2001:4860:4860::8888]:53"} {
		if _, err := ParamsFor(KindDNS, "example.com", json.RawMessage(`{"resolver":"`+resolver+`"}`)); err != nil {
			t.Errorf("resolver %s rejected: %v", resolver, err)
		}
	}
}
