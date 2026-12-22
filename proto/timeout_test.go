package proto

import (
	"testing"
	"time"
)

func TestTaskTimeout(t *testing.T) {
	for _, c := range []struct {
		kind Kind
		tgt  string
		raw  string
		want time.Duration
	}{
		{KindHTTP, "example.com", "", 30 * time.Second},
		{KindHTTP, "example.com", `{"timeout_ms":5000}`, 5 * time.Second},
		{KindPing, "example.com", `{"count":10}`, 15 * time.Second},
		{KindTCPing, "example.com:443", `{"count":20}`, 25 * time.Second},
		{KindPingStream, "example.com", `{"duration_sec":600}`, 605 * time.Second},
		{KindTCPingStream, "example.com:443", "", 65 * time.Second},
		{KindDNS, "example.com", "", 10 * time.Second},
		{KindPollution, "example.com", `{"probe_ip":"198.51.100.7"}`, 10 * time.Second},
		{KindTrace, "example.com", "", 60 * time.Second},
		{KindMTR, "example.com", `{"rounds":60}`, 90 * time.Second},
	} {
		var raw []byte
		if c.raw != "" {
			raw = []byte(c.raw)
		}
		p, err := ParamsFor(c.kind, c.tgt, raw)
		if err != nil {
			t.Fatalf("%s: %v", c.kind, err)
		}
		if got := TaskTimeout(p); got != c.want {
			t.Errorf("%s %s: %v, want %v", c.kind, c.raw, got, c.want)
		}
	}
}
