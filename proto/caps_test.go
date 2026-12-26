package proto

import (
	"errors"
	"slices"
	"testing"
)

func capsOf(cs ...Capability) []Capability {
	out := append([]Capability{}, cs...)
	slices.Sort(out)
	return out
}

func TestRequiredCapabilities(t *testing.T) {
	cases := []struct {
		name string
		kind Kind
		tgt  string
		raw  string
		ipv  int
		want []Capability
	}{
		{"ping domain any", KindPing, "example.com", "", 0, capsOf()},
		{"ping v4", KindPing, "example.com", "", 4, capsOf(CapIPv4, CapICMP4)},
		{"ping v4 literal", KindPing, "1.1.1.1", "", 0, capsOf(CapIPv4, CapICMP4)},
		{"ping v6 literal", KindPing, "2606:4700::1", "", 0, capsOf(CapIPv6, CapICMP6)},
		{"ping stream v6", KindPingStream, "example.com", "", 6, capsOf(CapIPv6, CapICMP6)},
		{"tcping domain", KindTCPing, "example.com:443", "", 0, capsOf()},
		{"tcping v4 literal", KindTCPing, "1.1.1.1:443", "", 0, capsOf(CapIPv4)},
		{"tcping stream v6", KindTCPingStream, "example.com:22", "", 6, capsOf(CapIPv6)},
		{"http auto", KindHTTP, "https://example.com/", "", 0, capsOf()},
		{"http3", KindHTTP, "https://example.com/", `{"http_version":"3"}`, 0, capsOf(CapHTTP3)},
		{"http literal v4", KindHTTP, "http://1.1.1.1/", "", 0, capsOf(CapIPv4)},
		{"http resolve_ip v6", KindHTTP, "https://example.com/", `{"resolve_ip":"2606:4700::1"}`, 0, capsOf(CapIPv6)},
		{"dns tcp resolver v4", KindDNS, "example.com", `{"resolver":"8.8.8.8:53","transport":"tcp"}`, 0, capsOf(CapIPv4, CapDNSTCP)},
		{"dns resolver v6 no port", KindDNS, "example.com", `{"resolver":"2001:4860:4860::8888"}`, 0, capsOf(CapIPv6)},
		{"dns system", KindDNS, "example.com", "", 0, capsOf()},
		{"trace icmp any", KindTrace, "example.com", "", 0, capsOf(CapRawSocket)},
		{"trace udp v6", KindTrace, "example.com", `{"protocol":"udp"}`, 6, capsOf(CapRawSocket, CapIPv6, CapICMP6)},
		{"trace tcp v4 literal", KindTrace, "1.1.1.1", `{"protocol":"tcp","port":443}`, 0, capsOf(CapRawSocket, CapIPv4, CapICMP4)},
		{"mtr tcp v4", KindMTR, "1.1.1.1", `{"protocol":"tcp","port":443}`, 0, capsOf(CapRawSocket, CapIPv4, CapICMP4)},
		{"mtr udp any", KindMTR, "example.com", `{"protocol":"udp"}`, 0, capsOf(CapRawSocket)},
		{"pollution v4", KindPollution, "example.com", `{"probe_ip":"198.51.100.7"}`, 0, capsOf(CapIPv4)},
		{"pollution v6", KindPollution, "example.com", `{"probe_ip":"2001:4860::1"}`, 0, capsOf(CapIPv6)},
	}
	for _, c := range cases {
		var raw []byte
		if c.raw != "" {
			raw = []byte(c.raw)
		}
		p, err := ParamsFor(c.kind, c.tgt, raw)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		got := RequiredCapabilities(c.kind, c.ipv, p)
		if got == nil || !slices.Equal(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

// A resolve_ip of the other family than ip_version is refused, in each kind that has one; without an ip_version, without a
// resolve_ip and in the other kinds there is nothing to compare.
func TestCheckResolveIP(t *testing.T) {
	const v4, v6 = "1.1.1.1", "2606:4700:4700::1111"
	for _, c := range []struct {
		p    Params
		ipv  int
		fits bool
	}{
		{&HTTPParams{ResolveIP: v4}, 6, false},
		{&HTTPParams{ResolveIP: v6}, 4, false},
		{&DoHParams{ResolveIP: v4}, 6, false},
		{&DoHParams{ResolveIP: v6}, 4, false},
		{&APIParams{ResolveIP: v4}, 6, false},
		{&APIParams{ResolveIP: v6}, 4, false},
		{&HTTPParams{ResolveIP: v4}, 4, true},
		{&DoHParams{ResolveIP: v6}, 6, true},
		{&APIParams{ResolveIP: v6}, 0, true},
		{&HTTPParams{}, 6, true},
		{&PingParams{Host: v4}, 6, true},
		{nil, 6, true},
	} {
		err := CheckResolveIP(c.p, c.ipv)
		var pe *ParamError
		if (err == nil) != c.fits || err != nil && (!errors.As(err, &pe) || pe.Field != "resolve_ip") {
			t.Errorf("%+v, ip_version %d: %v", c.p, c.ipv, err)
		}
	}
}

func TestRequiredCapabilitiesWithoutParams(t *testing.T) {
	for _, c := range []struct {
		kind Kind
		ipv  int
		want []Capability
	}{
		{KindTrace, 0, capsOf(CapRawSocket)},
		{KindMTR, 4, capsOf(CapRawSocket, CapIPv4, CapICMP4)},
		{KindPing, 6, capsOf(CapIPv6, CapICMP6)},
		{KindHTTP, 0, capsOf()},
		{Kind("bogus"), 0, capsOf()},
	} {
		got := RequiredCapabilities(c.kind, c.ipv, nil)
		if got == nil || !slices.Equal(got, c.want) {
			t.Errorf("%s/%d: got %v, want %v", c.kind, c.ipv, got, c.want)
		}
	}
}
