package caps

import (
	"context"
	"net"
	"net/netip"
	"slices"
	"testing"
	"time"

	"go.cloud.me/test-agent/proto"
)

// TestDetectInContainer: the CI container has IPv4, NET_RAW and ping sockets.
// The DNS-over-TCP probe is pointed at a local listener so no packet leaves.
func TestDetectInContainer(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	got := Detect(context.Background(), Options{
		DNSTCPProbe:   []netip.AddrPort{netip.MustParseAddrPort(ln.Addr().String())},
		DNSTCPTimeout: time.Second,
	})
	for _, want := range []proto.Capability{proto.CapIPv4, proto.CapICMP4, proto.CapRawSocket, proto.CapDNSTCP, proto.CapDoH, proto.CapDoT, proto.CapDNSSynthetic} {
		if !slices.Contains(got, want) {
			t.Errorf("Detect = %v, missing %s", got, want)
		}
	}
	if slices.Contains(got, proto.CapHTTP3) != HTTP3 {
		t.Errorf("http3 capability must follow the build tag (HTTP3=%v), got %v", HTTP3, got)
	}
	// The DoQ probe is in the builds with the http3 tag only (it needs quic-go).
	if slices.Contains(got, proto.CapDoQ) != HTTP3 {
		t.Errorf("doq capability must follow the build tag (HTTP3=%v), got %v", HTTP3, got)
	}
	if !slices.IsSorted(got) {
		t.Errorf("not sorted: %v", got)
	}
	none := Detect(context.Background(), Options{
		DNSTCPProbe:   []netip.AddrPort{netip.MustParseAddrPort("127.0.0.1:1")},
		DNSTCPTimeout: time.Second,
	})
	if slices.Contains(none, proto.CapDNSTCP) {
		t.Errorf("closed port must not give dns_tcp: %v", none)
	}
	// doh and dot say that this agent has the encrypted DNS probes, tls that
	// it has the TLS inspection: always.
	if !slices.Contains(none, proto.CapDoH) || !slices.Contains(none, proto.CapDoT) || !slices.Contains(none, proto.CapTLS) || slices.Contains(none, proto.CapAPI) != HTTP3 || !slices.IsSorted(none) {
		t.Errorf("doh, dot and tls must always be reported, sorted: %v", none)
	}
	// dns_synthetic: how this agent reports a synthetic system resolver answer; always.
	if !slices.Contains(none, proto.CapDNSSynthetic) {
		t.Errorf("dns_synthetic must always be reported: %v", none)
	}
}
